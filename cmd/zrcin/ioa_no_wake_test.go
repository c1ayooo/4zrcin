package main

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/api"
	"github.com/c1ayooo/4zrcin/internal/decider"
	"github.com/c1ayooo/4zrcin/internal/ioa"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/project"
)

// 4z 复现（2026-12-16 裁决①）：发给指挥官的会话消息不再唤醒决策轮。失败场景：
// 操作员在对话页发一条消息，决策轮（50–350s 的账本轮）被排队，回复要
// 131–460 秒。现在这条消息只记为 native_request 关注点（决策轮仍会在下一次
// 因账本变化而起的轮里经收件箱注入看到原文），本身不买一轮。
// 边界：账本变化（这里是一条待推进意图）仍然唤醒决策轮，证明.runner 本身
// 在跑、沉默不是配置错误；「operator」类唤醒（审批等）不在本测试范围。
func TestCommanderMailDoesNotWakeDecisionRound(t *testing.T) {
	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("no-wake fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	k := &kit{proj: p, srv: api.New(p.Store, nil, root, p.CaseDir)}
	// 账本要有需求（Run 的 board 摘要闸门）——生产里发消息时项目总有活跃意图，
	// 这里放一个 pending 意图模拟同一形态。
	if _, err := p.Store.CreateIntent(model.Intent{Title: "待推进", Status: model.StatusPending}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	rounds := 0
	release := make(chan struct{})
	r := decider.NewRunner(p.Store, k.srv.State, filepath.Join(root, "decisions.jsonl"))
	r.ModelName = "test-model" // 生产里由 hub 从模型设置带上；缺了会在轮入口被挡
	r.Debounce = 20 * time.Millisecond
	// 心跳关掉：native_request 关注点本身是真实的待办，心跳买轮是合法行为；
	// 本测试只锁「kind=chat 的消息投递动作自己不 Wake」，所以唯一的唤醒源是显式 Wake。
	r.Heartbeat = time.Hour
	r.RoundTimeout = 2 * time.Second
	r.Commander = func(ctx context.Context, round string, resume bool) (decider.RoundResult, error) {
		mu.Lock()
		rounds++
		mu.Unlock()
		<-release // 决策轮挂住：若消息能唤醒它，它会在这里出现
		return decider.RoundResult{}, nil
	}
	k.dec = r
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := &hub{
		ctx:  ctx,
		cfg:  hubConfig{},
		kits: map[string]*kit{p.ID: k},
	}
	r.Start(ctx)

	// 一条发给指挥官哨兵的会话消息。
	record := ioa.Record{
		IOAMessageID: "chat-mail",
		ObserverID:   "obs",
		Seq:          1,
		Envelope: &ioa.Envelope{
			Version: 1, Event: ioa.EventMessage,
			Target: ioa.Address{SessionID: commanderSentinel(p.ID)},
		},
		Content: map[string]any{"kind": "chat", "text": "对话页的一条消息，不该唤醒决策轮"},
	}
	if err := h.onNativeIOA(record); err != nil {
		t.Fatal(err)
	}
	// 关注点必须已登记（决策轮将来仍会看到它），但不买轮。
	time.Sleep(300 * time.Millisecond)
	mu.Lock()
	bought := rounds
	mu.Unlock()
	if bought != 0 {
		close(release)
		t.Fatalf("commander mail started %d decision rounds; it must not wake the decider", bought)
	}

	// 对照：账本变化（待推进意图没有局部承接者）仍然唤醒决策轮。生产里
	// 控制面对账本写动作显式 Wake（api 的 kickRoute），这里照做。
	if _, err := p.Store.CreateIntent(model.Intent{Title: "待推进", Status: model.StatusPending}); err != nil {
		t.Fatal(err)
	}
	r.Wake("ledger")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		bought = rounds
		mu.Unlock()
		if bought > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	close(release)
	if bought == 0 {
		t.Fatal("ledger change did not wake the decider: the runner is not exercising its loop, the silence proves nothing")
	}
	// 收口顺序：先停循环再关账本——决策轮的收尾写在 TempDir 清理之后落盘，
	// RemoveAll 会撞上「directory not empty」。
	cancel()
	r.Wait()
	_ = p.Store.Close()
}

// 复现（2026-12-16 生产实测）：裁决①一刀切摘掉了所有发指挥官消息的唤醒，
// 下发框的指令（kind=directive）在账本安静时彻底无人回应——操作员 09:06 发的
// 「你是谁」落账后没有任何轮次处理。修正：只有对话车道自己的 kind=chat 不
// 唤醒；directive 保留唤醒，决策轮要在下一轮读到并处理它。
func TestCommanderDirectiveStillWakesDecisionRound(t *testing.T) {
	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("directive-wake fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	k := &kit{proj: p, srv: api.New(p.Store, nil, root, p.CaseDir)}
	if _, err := p.Store.CreateIntent(model.Intent{Title: "待推进", Status: model.StatusPending}); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	rounds := 0
	release := make(chan struct{})
	r := decider.NewRunner(p.Store, k.srv.State, filepath.Join(root, "decisions.jsonl"))
	r.ModelName = "test-model"
	r.Debounce = 20 * time.Millisecond
	r.Heartbeat = time.Hour
	r.RoundTimeout = 2 * time.Second
	r.Commander = func(ctx context.Context, round string, resume bool) (decider.RoundResult, error) {
		mu.Lock()
		rounds++
		mu.Unlock()
		<-release
		return decider.RoundResult{}, nil
	}
	k.dec = r
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := &hub{ctx: ctx, cfg: hubConfig{}, kits: map[string]*kit{p.ID: k}}
	r.Start(ctx)
	t.Cleanup(r.Wait) // 4z: 同上，等轮次循环退出再清理临时目录

	record := ioa.Record{
		IOAMessageID: "directive-mail",
		ObserverID:   "obs",
		Seq:          1,
		Envelope: &ioa.Envelope{
			Version: 1, Event: ioa.EventMessage,
			Target: ioa.Address{SessionID: commanderSentinel(p.ID)},
		},
		Content: map[string]any{"kind": "directive", "text": "下发的一条指令，必须唤醒决策轮"},
	}
	sent := time.Now()
	if err := h.onNativeIOA(record); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		bought := rounds
		mu.Unlock()
		if bought > 0 {
			close(release)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	close(release)
	t.Fatalf("directive did not wake the decision round within %v", time.Since(sent))
}
