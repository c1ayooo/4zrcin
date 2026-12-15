package decider

// 指挥官的交接线按 token 预算（工单 10）。这个文件是自有文件：交接线与告警线的
// 换算、三条交接文案的预算分支都在这里，内核文件 decider.go / runner.go 只留
// 一行调用。

import "fmt"

// CommanderContextBudget caps the commander's handoff line in tokens: the line
// is min(window*85%, budget), so a big window no longer lets one session grow
// until the harness compacts. The number is measured, not guessed (2026-12-14,
// project p-a4o6ds): the commander is one long cross-round session that grew by
// ~19.5k tokens per round, from 80k to 875k over 46 rounds before it handed off
// (round 45 paid 40x the session's first request). Replaying that request
// sequence, handing off at 200k costs ~45% of the tokens the 85%-of-1M line
// cost. The 85% line only guaranteed "one note before compaction"; it does not
// bound the cost.
const CommanderContextBudget = 200_000

// Line is the token count this round hands off at: the smaller of the window's
// own 85% and the budget. The budget is compared as it is, never scaled up to
// a "pressure window" and multiplied back: that path lost a token to integer
// division (199,999 on a million-token window) and put the number in front of
// the model and the operator. 0 when the window is unknown, so "used >= line"
// can never fire on a guess.
func (c ContextStatus) Line() int {
	if c.Window <= 0 {
		return 0
	}
	if line := c.Window * HandoffPercent / 100; line < CommanderContextBudget {
		return line
	}
	return CommanderContextBudget
}

// WarnLine is where the warning band starts: the window's 80%, or — only when
// the budget set the handoff line — the budget's own 80% share. A window that
// sets the line keeps its numbers to the token.
func (c ContextStatus) WarnLine() int {
	if c.Window <= 0 {
		return 0
	}
	warn := c.Window * HandoffWarnPercent / 100
	if c.BudgetGoverned() {
		if budgetWarn := CommanderContextBudget * HandoffWarnPercent / HandoffPercent; budgetWarn < warn {
			return budgetWarn
		}
	}
	return warn
}

// BudgetGoverned reports whether the budget (not the real window) set the line:
// the window's own 85% is then above the budget.
func (c ContextStatus) BudgetGoverned() bool {
	return c.Window > 0 && c.Window*HandoffPercent/100 > CommanderContextBudget
}

// BudgetLine is the transport form of the budget line: the token count when the
// budget governs, 0 when the window governs or is unknown — the field stays
// absent instead of reporting a line that decides nothing.
func (c ContextStatus) BudgetLine() int {
	if !c.BudgetGoverned() {
		return 0
	}
	return c.Line()
}

// HandoffNote is the decision-log note for a handoff round. When the budget
// sets the line it names the line in tokens — a percent of a 1M window reads as
// "plenty left" to both the operator and the next reader of the log; when the
// window sets the line the wording is the historical one.
func (c ContextStatus) HandoffNote() string {
	if line := c.BudgetLine(); line > 0 {
		return fmt.Sprintf("上下文约 %d token，已到交接线 %d：本轮是交接轮，重写 state.md 后收口（D80）", c.Used, line)
	}
	return fmt.Sprintf("上下文 %d%%：本轮是交接轮，重写 state.md 后收口（D80）", c.Percent())
}

// budgetContextLine is the context-section sentence that names the budget line
// while the real ratio above it still reads on the real window. Empty when the
// budget does not govern: a small window needs no second line.
func budgetContextLine(c ContextStatus) string {
	if line := c.BudgetLine(); line > 0 {
		return fmt.Sprintf("\n这个会话的交接线按 token 预算设在 %d token：到线这一轮会交接并换新会话，不等真实窗口见底。", line)
	}
	return ""
}

// warnBandSentence is the context-section warning for the band between the warn
// line and the handoff line. When the budget sets the line it names the line in
// tokens (a percent of a big window looks like plenty of headroom); a window
// that sets the line keeps the historical percent wording. Empty outside the
// band.
func warnBandSentence(c ContextStatus) string {
	if c.Handoff() || c.Used < c.WarnLine() || c.WarnLine() <= 0 {
		return ""
	}
	line := fmt.Sprintf("%d%%", HandoffPercent)
	if budget := c.BudgetLine(); budget > 0 {
		line = fmt.Sprintf("%d token", budget)
	}
	return fmt.Sprintf("\n已接近交接线（%s）：交接前只需保证笔记里有当前的判断；一旦觉得前面的细节开始模糊，"+
		"立即整份重写笔记并收口。", line)
}

// handoffLeadSentence is the one decision sentence a handoff round opens with.
// The repair branch fires when the forced flag alone caused the handoff (the
// current size is still below the line, or the line is unknown). When the
// budget sets the line the sentence names the token count instead of a percent
// that reads as "plenty left" on a big window; the window branch is the
// historical wording.
func handoffLeadSentence(c ContextStatus) string {
	if c.HandoffForced && !(c.Line() > 0 && c.Used >= c.Line()) {
		return "上一轮压缩前没有完成交接：本轮补写笔记；操作员明确请求的动作优先，处理后再交接。\n\n"
	}
	if line := c.BudgetLine(); line > 0 {
		return fmt.Sprintf("上下文约 %d token，已到交接线 %d：本轮交接；操作员明确请求的动作优先，处理后写笔记并收口。\n\n", c.Used, line)
	}
	return fmt.Sprintf("上下文已经到 %d%%：本轮交接；操作员明确请求的动作优先，处理后写笔记并收口。\n\n", c.Percent())
}
