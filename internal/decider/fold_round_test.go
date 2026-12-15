package decider

// 工单 11：续轮只给变化——运行器侧的端到端用例。
//
// 这些测试避免的真实失败：折叠基线归运行器所有，轮次没把输入交到模型手里
// （失败、超时、暂停）时把暂存提交了，下一轮就会按模型没见过的 board 折叠，
// 模型把「没给过」当成「已给过」；换会话与 harness 压缩后不清基线，新会话的
// 第一轮就会收到一堆它从未见过的「unchanged」。边界：折叠只在普通续轮生效，
// 与丢弃 PromptDigest 是同一个条件；压缩是有损的，基线必须整份清空重来。

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/board"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/state"
	"github.com/c1ayooo/4zrcin/internal/store"
)

func seedFoldIntent(t *testing.T, st *store.Store, title, desc string) {
	t.Helper()
	if _, err := st.CreateIntent(model.Intent{Title: title, Description: desc}); err != nil {
		t.Fatal(err)
	}
}

func runFoldRound(t *testing.T, r *Runner) {
	t.Helper()
	d := r.Run(context.Background(), "manual", true)
	if d == nil {
		t.Fatal("轮次没有运行（Run 返回 nil）")
	}
	if d.Error != "" {
		t.Fatalf("轮次出错：%s", d.Error)
	}
}

// 验收：走运行器连跑两轮，第二轮的输入里未变的行折叠、第一轮见过的行给全文。
// 这是折叠唯一真正生效的路径：单测 Fold 钉不住「基线在运行器手里按轮次结果
// 提交」的那一半。
func TestRunnerFoldsSecondRoundInputOnOrdinaryResume(t *testing.T) {
	st := newStore(t)
	seedFoldIntent(t, st, "方向一", "第一步摘要")
	var prompts []string
	r := NewRunner(st, nil, "")
	r.ModelName = "fixture"
	r.Session = func() RoundContext { return RoundContext{Resume: len(prompts) > 0} }
	r.Commander = func(_ context.Context, p string, _ bool) (RoundResult, error) {
		prompts = append(prompts, p)
		return RoundResult{Tokens: 1}, nil
	}
	runFoldRound(t, r)
	if strings.Contains(prompts[0], `"unchanged"`) {
		t.Fatalf("第一轮没有比较基线，必须给完整 board：\n%s", prompts[0])
	}
	if !strings.Contains(prompts[0], `"summary":"第一步摘要"`) {
		t.Fatalf("夹具坏了：第一轮 board 应带意图摘要全文：\n%s", prompts[0])
	}
	if !strings.Contains(prompts[0], `"prompt_digest"`) {
		t.Fatalf("夹具坏了：非普通轮应带 PromptDigest：\n%s", prompts[0])
	}
	runFoldRound(t, r)
	if !strings.Contains(prompts[1], `"unchanged"`) {
		t.Fatalf("普通续轮应把未变的行折叠进 unchanged：\n%s", prompts[1])
	}
	if strings.Contains(prompts[1], `"summary":"第一步摘要"`) {
		t.Fatalf("第二轮未变行的正文应折叠掉，不再随输入重复：\n%s", prompts[1])
	}
}

// 验收：轮次失败或超时后基线不提交，下一轮的比较基线是上一个正常结束的轮次。
// 失败轮的提示词可能根本没到模型手里，它新增的行第 3 轮必须再给一遍全文；
// 只有第 1 轮确实给过的行才允许折叠。
func TestRunnerFoldBaselineSurvivesFailedRound(t *testing.T) {
	st := newStore(t)
	seedFoldIntent(t, st, "方向一", "第一步摘要")
	var prompts []string
	fail := false
	r := NewRunner(st, nil, "")
	r.ModelName = "fixture"
	r.Session = func() RoundContext { return RoundContext{Resume: len(prompts) > 0} }
	r.Commander = func(_ context.Context, p string, _ bool) (RoundResult, error) {
		prompts = append(prompts, p)
		if fail {
			return RoundResult{}, errors.New("fixture：模型调用失败")
		}
		return RoundResult{Tokens: 1}, nil
	}
	runFoldRound(t, r) // 第 1 轮：完整 board，基线=第 1 轮
	seedFoldIntent(t, st, "方向二", "第二步摘要")
	fail = true
	d := r.Run(context.Background(), "manual", true)
	if d == nil || d.Error == "" {
		t.Fatal("夹具坏了：这一轮应当失败")
	}
	if !strings.Contains(prompts[1], `"unchanged"`) {
		t.Fatalf("失败轮本身仍是普通续轮，提示词照常按第 1 轮折叠：\n%s", prompts[1])
	}
	fail = false
	runFoldRound(t, r) // 第 3 轮
	if !strings.Contains(prompts[2], `"summary":"第二步摘要"`) {
		t.Fatalf("失败轮的暂存不得提交：第 2 轮新增的行第 3 轮要再给全文：\n%s", prompts[2])
	}
	if !strings.Contains(prompts[2], `"unchanged"`) {
		t.Fatalf("第 1 轮确实给过的行照常折叠：\n%s", prompts[2])
	}
}

// 验收：计划内换会话的第一轮给完整 board 并重新建立基线，新会话的第二轮就恢复
// 折叠。新会话没见过旧基线里的行，不清基线就是把没给过当成给过；反过来，换会话
// 轮自己的提交不能被当成空操作吞掉——那会让每个会话周期白白多一轮完整 board。
func TestRunnerGivesFullBoardAfterPlannedRotation(t *testing.T) {
	st := newStore(t)
	seedFoldIntent(t, st, "方向一", "第一步摘要")
	// 笔记要非空：stateSection 在笔记为空时整段缺席，轮换前言也随之消失（夹具
	// 与 rotation_test 同一把钥匙）。
	mem := state.New(filepath.Join(t.TempDir(), "state.md"))
	var prompts []string
	r := NewRunner(st, mem, "")
	r.ModelName, r.ContextWindow = "fixture", 128000
	r.Session = func() RoundContext { return RoundContext{Resume: true} }
	r.Commander = func(ctx context.Context, p string, resume bool) (RoundResult, error) {
		prompts = append(prompts, p)
		switch len(prompts) {
		case 1:
			return RoundResult{ContextTokens: 110000}, nil
		case 2: // 交接轮：写有效回执，武装计划内轮换
			return RoundResult{ContextTokens: 111000, Actions: []Action{{Kind: "state"}},
				RunID: completeNoteRound(t, st, ctx, "交接笔记")}, nil
		default:
			return RoundResult{ContextTokens: 1000}, nil
		}
	}
	for i := 0; i < 3; i++ {
		runFoldRound(t, r)
	}
	if !strings.Contains(prompts[2], "计划内的新会话第一轮") {
		t.Fatalf("夹具坏了：第 3 轮不是轮换轮：\n%s", prompts[2])
	}
	if strings.Contains(prompts[2], `"unchanged"`) {
		t.Fatalf("计划内换会话的第一轮给完整 board：\n%s", prompts[2])
	}
	runFoldRound(t, r) // 第 4 轮：新会话的普通续轮，按换会话轮的全文折叠
	if !strings.Contains(prompts[3], `"unchanged"`) {
		t.Fatalf("换会话轮的全文提交后，新会话的第二轮应恢复折叠：\n%s", prompts[3])
	}
}

// 验收：harness 压缩后的第一轮给完整 board 并重新建立基线，下一轮（普通续轮）
// 恢复折叠。压缩是有损的：基线里「已给过」的行可能已经不在模型的上下文里，
// 硬折叠就是把没给过当成给过；压缩轮自己那份暂存提交之后要被同轮的 Reset 清掉。
func TestRunnerGivesFullBoardAfterHarnessCompaction(t *testing.T) {
	st := newStore(t)
	seedFoldIntent(t, st, "方向一", "第一步摘要")
	var prompts []string
	compactNext := false
	r := NewRunner(st, nil, "")
	r.ModelName = "fixture"
	r.Session = func() RoundContext { return RoundContext{Resume: len(prompts) > 0} }
	r.Commander = func(_ context.Context, p string, _ bool) (RoundResult, error) {
		prompts = append(prompts, p)
		res := RoundResult{Tokens: 1}
		if compactNext {
			res.Compacted = true
			compactNext = false
		}
		return res, nil
	}
	runFoldRound(t, r) // 第 1 轮：完整 board
	compactNext = true
	runFoldRound(t, r) // 第 2 轮：普通续轮折叠；本轮 harness 压缩了会话
	if !strings.Contains(prompts[1], `"unchanged"`) {
		t.Fatalf("夹具坏了：第 2 轮应按第 1 轮折叠：\n%s", prompts[1])
	}
	runFoldRound(t, r) // 第 3 轮：压缩后的第一轮
	if strings.Contains(prompts[2], `"unchanged"`) {
		t.Fatalf("压缩后的第一轮给完整 board：\n%s", prompts[2])
	}
	if !strings.Contains(prompts[2], `"prompt_digest"`) {
		t.Fatalf("压缩后不是普通续轮，应带 PromptDigest：\n%s", prompts[2])
	}
	runFoldRound(t, r) // 第 4 轮：普通续轮，按压缩后那一轮的全文折叠
	if !strings.Contains(prompts[3], `"unchanged"`) {
		t.Fatalf("压缩后第一轮的全文提交后，下一轮应恢复折叠：\n%s", prompts[3])
	}
}

// 折叠与丢弃 PromptDigest 是同一个条件：新会话、计划内换会话、压缩、重启的
// 轮次即使带着基线也必须给完整 board；普通续轮才折叠。重启后基线为空是运行器
// 的事，这条钉住「条件对齐」本身。
func TestPromptFoldRidesTheSameConditionAsDigestDrop(t *testing.T) {
	v := board.View{Open: []board.Item{{ID: "in_1", Title: "方向一", Summary: "摘要", CreatedAt: time.Unix(0, 0).UTC()}}}
	s := &board.Shown{}
	board.Fold(v, s, false)
	s.Commit()
	for name, rc := range map[string]RoundContext{
		"fresh":     {},
		"rotated":   {Resume: true, Rotated: true},
		"compacted": {Resume: true, Compacted: true},
		"restarted": {Resume: true, Restarted: true},
	} {
		rc.Shown = s
		p := CommanderRoundPrompt(v, "", "", ContextStatus{}, rc)
		if strings.Contains(p, `"unchanged"`) {
			t.Fatalf("%s：可能丢记忆的轮次必须给完整 board：\n%s", name, p)
		}
	}
	p := CommanderRoundPrompt(v, "", "", ContextStatus{}, RoundContext{Resume: true, Shown: s})
	if !strings.Contains(p, `"unchanged"`) {
		t.Fatalf("普通续轮应折叠：\n%s", p)
	}
}
