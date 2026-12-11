package decider

import (
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/board"
)

// The role has to be in every round prompt, not only in the first turn: a long
// session can be compacted or resumed without the skill turn still in context.
func TestCommanderRoundPromptStatesTheRoleFirst(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "笔记", "10.0.0.0/24", ContextStatus{}, RoundContext{})
	role := strings.Index(p, "你是4zrcin项目的指挥官")
	if role < 0 {
		t.Fatalf("round prompt does not name the role:\n%s", p)
	}
	if role > strings.Index(p, "## 本轮") {
		t.Fatalf("role must lead the prompt, before the situation section:\n%s", p)
	}
	// A handoff round swaps the decision contract for the handoff one, but it is
	// still the commander reading it.
	h := CommanderRoundPrompt(board.View{}, "笔记", "", ContextStatus{Used: 110000, Window: 128000}, RoundContext{Resume: true})
	if !strings.Contains(h, "你是4zrcin项目的指挥官") {
		t.Fatalf("handoff round lost the role:\n%s", h)
	}
	// The intent definition must survive a compacted or resumed session in
	// either review mode, even when the earlier skill turn is gone.
	for name, prompt := range map[string]string{
		"round":   p,
		"handoff": h,
	} {
		// 图谱直接展示已保存的意图，续轮也要明确正文语言。
		if !strings.Contains(prompt, "意图标题、说明和验收标准用简体中文撰写，通过接口保存时同样适用") {
			t.Errorf("%s prompt is missing the Simplified Chinese requirement for intent fields", name)
		}
		if !strings.Contains(prompt, "意图是交给执行者的下一步") {
			t.Fatalf("%s prompt lost the intent handoff definition:\n%s", name, prompt)
		}
	}
}

// Asking for a result state in the title made pending intents read as already
// completed. Keep the next action in the title and the completion check in eval.
func TestCommanderDispatchFieldsDescribeNextActionAndAcceptance(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "笔记", "", ContextStatus{}, RoundContext{})
	for _, want := range []string{
		"意图标题写这一步的动作",
		"`eval`（验收标准）可选",
		"填了启用评估器，空则不评估、执行者自判收手",
		"具体打法留给执行者",
		"只有操作员明确要求某种做法时，才把它写进细节与约束",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("commander prompt missing the dispatch-field guidance %q:\n%s", want, p)
		}
	}
}

// An operator may decide a goal change and ask the commander to record it.
// The role anchor used to rule this out even with the operator's explicit request.
func TestCommanderPromptPreservesOperatorAuthorityOverGoalChanges(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{}, RoundContext{})
	if !strings.Contains(p, "项目的终点目标由操作员定义") ||
		!strings.Contains(p, "按操作员明确要求代办目标变更时，保留该条消息的出处") {
		t.Fatal("commander prompt must preserve the operator decision and its provenance")
	}
}

// The board in the prompt is the summary layer: long summaries are clipped and
// the full text is read by id — the title → summary → doc split of docs/17 §3.1.
// Ids, titles and counts must survive the projection.
func TestCommanderRoundPromptBoardIsTheSummaryLayer(t *testing.T) {
	long := strings.Repeat("细节", 300) // 600 runes, over the prompt budget
	b := board.View{
		Intents: board.Counts{Total: 1, Running: 1},
		Running: []board.Item{{
			ID: "in_x", Title: "在跑的意图", Status: "running", Summary: long,
		}},
		RecentFacts: []board.Item{{
			ID: "f_x", Title: "一条事实", Summary: long,
		}},
	}

	p := CommanderRoundPrompt(b, "笔记", "", ContextStatus{}, RoundContext{})

	if strings.Contains(p, long) {
		t.Fatal("the round prompt still carries the full summary")
	}
	for _, want := range []string{`"id":"in_x"`, `"title":"在跑的意图"`, `"id":"f_x"`, "…"} {
		if !strings.Contains(p, want) {
			t.Fatalf("prompt missing %q:\n%s", want, p)
		}
	}
	if b.Running[0].Summary != long {
		t.Fatal("round prompt mutated the board it was given")
	}
}

// "只更新笔记" used to be one of the round's named decisions, and a real round
// did exactly that — 82 note rewrites in 129 rounds, 20 of them with no other
// action. The note has two readers (the next session after a handoff, the first
// round after a compaction); the prompt must say that instead of offering note
// maintenance as a decision, and a decision-free round must be a normal
// outcome. The handoff round's rewrite-everything contract is unchanged.
func TestNonHandoffRoundDropsNoteOnlyDecision(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{}, RoundContext{})
	if strings.Contains(p, "只更新笔记") {
		t.Fatalf("non-handoff round still offers note-only as a decision:\n%s", p)
	}
	for _, want := range []string{
		"没有需要做的决定时，本轮可以不做动作",
		"笔记是写给交接后的新会话和压缩后的第一轮的。",
		"会话记忆还在时，账本和 board 已经承载事实与状态",
		"每次重写的全文会留在本会话之后每一轮的上下文里",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("non-handoff round missing the note's purpose (%q):\n%s", want, p)
		}
	}
	// The purpose paragraph states facts and costs; it does not prescribe when
	// to write.
	if strings.Contains(p, "才更新笔记") {
		t.Fatalf("note purpose paragraph is prescriptive:\n%s", p)
	}
	// Near the handoff line the guidance is about the judgement, not about
	// jotting facts down as they arrive. Between the warn line (80%) and the
	// handoff line (85%) is the only window this branch renders in.
	near := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{Used: 104860, Window: 128000}, RoundContext{Resume: true})
	if strings.Contains(near, "随手写进笔记") {
		t.Fatalf("pre-handoff guidance still says to jot facts into the note:\n%s", near)
	}
	if !strings.Contains(near, "交接前只需保证笔记里有当前的判断") {
		t.Fatalf("pre-handoff guidance lost the judgement-only wording:\n%s", near)
	}
}

// The prompt must speak the recorded vocabulary only: a fact has no verification
// state, so the identity paragraph must not offer unverified/verified/rejected as
// something the commander should track or wait on. Visibility stays honest: the
// board shows active fact titles and summaries, and readiness carries the current
// recorded state (withdrawn / missing) when the commander needs it.
func TestCommanderIdentityUsesRecordedVocabulary(t *testing.T) {
	id := commanderIdentityBase
	if strings.Contains(id, "等复核结果再派下游") || strings.Contains(id, "不会进入你的决策上下文") {
		t.Fatalf("commander identity still tells the commander to wait: %q", id)
	}
	for _, want := range []string{
		"board 的 recent_facts 展示事实的标题与摘要",
		"现状见 `GET /api/intents/{id}/readiness`",
		"已撤回的事实不能挂载",
	} {
		if !strings.Contains(id, want) {
			t.Errorf("commander identity missing %q", want)
		}
	}
	// The deleted status vocabulary must not leak back into the prompt: the
	// ledger has no such state to read.
	for _, banned := range []string{"unverified", "verified", "rejected", "未核验", "已核验", "已否定"} {
		if strings.Contains(id, banned) {
			t.Errorf("commander identity still names the removed review state %q: %q", banned, id)
		}
	}
	if !strings.Contains(id, "按操作员明确要求代办目标变更时，保留该条消息的出处") {
		t.Error("commander identity omits the operator's role in goal changes")
	}
}

// continue rebuilds the task book from the intent body, so its goal and eval
// stay the original ones; a new scope needs a new intent. The identity is the
// one input that always arrives, including after compaction and handoff, so the
// anchor lives there as well as in the skill.
func TestCommanderRoundPinsContinueToTheSameIntent(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{}, RoundContext{})
	for _, want := range []string{"continue 只续原意图", "新范围另立意图"} {
		if !strings.Contains(p, want) {
			t.Fatalf("commander prompt lost continue scope anchor %q:\n%s", want, p)
		}
	}
}

// The round prompt carries live concurrency headroom when the round context
// knows it, writes "不限" for an uncapped project, and omits the line entirely
// when it does not. The runner that fills the context is covered by
// TestRunnerFeedsRoundCapacityFromTheCallback.
func TestCommanderPromptReportsCapacity(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{}, RoundContext{
		Capacity: Capacity{Known: true, Running: 2, Limit: 3},
	})
	if !strings.Contains(p, "并发：上限 3，在跑 2，空闲 1。") {
		t.Fatalf("capped capacity line missing:\n%s", p)
	}

	p = CommanderRoundPrompt(board.View{}, "", "", ContextStatus{}, RoundContext{
		Capacity: Capacity{Known: true, Running: 4, Limit: 0},
	})
	if !strings.Contains(p, "并发：上限不限，在跑 4，空闲不限。") {
		t.Fatalf("uncapped capacity line missing:\n%s", p)
	}

	p = CommanderRoundPrompt(board.View{}, "", "", ContextStatus{}, RoundContext{})
	if strings.Contains(p, "并发：上限") {
		t.Fatalf("unknown capacity must omit the line:\n%s", p)
	}

	// With a known context budget the line must close the round section, not
	// trail the context section it used to be written after.
	p = CommanderRoundPrompt(board.View{}, "", "", ContextStatus{Used: 50, Window: 128}, RoundContext{
		Capacity: Capacity{Known: true, Running: 2, Limit: 3},
	})
	line, context := strings.Index(p, "并发：上限 3"), strings.Index(p, "## 上下文")
	if line < 0 || context < 0 || line > context {
		t.Fatalf("capacity line must precede the context section (line=%d, context=%d):\n%s", line, context, p)
	}
}
