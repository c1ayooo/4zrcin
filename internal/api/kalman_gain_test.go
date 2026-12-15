package api

// 卡尔曼支线工单 05：一份增益入结算记录。
//
// 复现的真实失败（docs/01-architecture.md:100 与 :106）：「这一轮有没有新信息」有
// 两套算法——决策轮告警把意图完成算作验收，评估停手线按 作用域×结果×条件 去重算
// 证据，而且算完就丢；面板显示 0 进展、停手线认为有进展（docs/09:61）。
//
// 本测试钉住一致性：同一批事实，评估停手线在判定边界算出的增益（Decision.Gain，
// 经真实的停手线缝 evidence() + Observer.Judge）必须等于结算记录冻结的增益
// （kalman.Record，Finish 持久化的正是它）。一个定义、一次计算：以后改口径只改
// 共用的构造，这里两边一起变；期望值来自手算的实例，不是两边的互抄。

import (
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/evalstop"
	"github.com/c1ayooo/4zrcin/internal/kalman"
	"github.com/c1ayooo/4zrcin/internal/model"
)

func TestSettleRecordGainMatchesEvalStopLineOnTheSameFacts(t *testing.T) {
	s, _ := newBindingServer(t)
	in, err := s.Store.CreateIntent(model.Intent{
		Title: "增益一致性",
		Eval:  "拿到登录态；最多 4 轮",
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := s.Store.AddRun(model.Run{IntentID: in.ID})
	if err != nil {
		t.Fatal(err)
	}

	// 原件带一条已记录的条件（auth=anonymous）：条件进覆盖键，构造读的是证据行上
	// 的 Conditions.Label()，与停手线同一读法。
	ev, err := s.Store.AddEvidence(model.Evidence{
		Digest:     strings.Repeat("a", 64),
		Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous},
	})
	if err != nil {
		t.Fatal(err)
	}
	land := func(f model.Fact) {
		f.SourceRunID = run.ID
		f.IntentID = in.ID
		if _, err := s.Store.AddFact(f); err != nil {
			t.Fatalf("落事实 %s：%v", f.Title, err)
		}
	}
	// 手算的期望：host/service 各进访问，cred 进能力，普通结论进事实，带作用域、
	// 结果标签与原件的否定 note 进覆盖。合计 facts=1 capabilities=1 access=2
	// coverage=1。
	land(model.Fact{Kind: "host", Title: "10.0.0.1", Summary: "主机可达"})
	land(model.Fact{Kind: "service", Title: "10.0.0.1:80", Summary: "HTTP 开放"})
	land(model.Fact{Kind: "cred", Title: "guest:guest", Summary: "弱口令可用"})
	land(model.Fact{Kind: "config", Title: "备份页", Summary: "目录列表开启"})
	land(model.Fact{
		Kind: "note", Title: "被拦", Summary: "匿名访问被拒",
		AppliesTo:   &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
		Tags:        []string{model.ResultDenied},
		EvidenceIDs: []string{ev.ID},
	})

	// 停手线这一侧：真实的缝——evalStopLine 从账本读证据集，观察者在判定边界算
	// 增益。eval_end 没有通过判定（proto3 省略 false），进度在这一边界被评判。
	line := s.newEvalStopLine(in, run.ID, "")
	if line == nil {
		t.Fatal("停手线没有建起来：意图缺 Eval 或运行行缺失")
	}
	evidence, unmeasured := line.evidence()
	if unmeasured {
		t.Fatal("边界被报成未测：账本里的声明已入账")
	}
	observer := evalstop.New(evalstop.Policy{DryRounds: 2}, time.Time{})
	decision := observer.Judge(&evalstop.Boundary{State: evalstop.StateEnd}, evidence, unmeasured)

	// 结算这一侧：Finish 持久化的就是 kalman.Record 的产物（lifecycle 的结算测试
	// 已覆盖该路径），这里对同一批事实取同一函数的返回。
	rec := kalman.Record(s.Store, run.ID)
	if rec == nil {
		t.Fatal("结算记录缺失")
	}
	got := rec.Gain
	if got.Facts != 1 || got.Capabilities != 1 || got.Access != 2 || got.Coverage != 1 {
		t.Fatalf("结算记录增益 = %+v，want facts=1 capabilities=1 access=2 coverage=1", got)
	}
	if decision.Gain != (evalstop.Gain{Facts: 1, Capabilities: 1, Access: 2, Coverage: 1}) {
		t.Fatalf("停手线判定增益 = %+v，与手算实例不符", decision.Gain)
	}
	if decision.Gain.Facts != got.Facts || decision.Gain.Capabilities != got.Capabilities ||
		decision.Gain.Access != got.Access || decision.Gain.Coverage != got.Coverage {
		t.Fatalf("两套口径分叉：停手线 %+v，结算 %+v", decision.Gain, got)
	}
}
