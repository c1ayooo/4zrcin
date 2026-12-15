package decider

// 工单 10：交接线按 token 预算。实测（2026-12-14，p-a4o6ds）指挥官是一个跨轮次
// 的长会话，每轮涨约 1.95 万 token，46 轮从 8 万涨到 87.5 万才交接换会话；100 万
// 窗口的 85% 是 85 万，这条百分比线只保证「压缩前写一次笔记」，管不住成本。交接
// 线改为取「窗口的 85%」与 20 万 token 的小值；告警线、周期重置、提示词与决策
// 日志都跟着这条线走，给人和模型看的真实占比仍按窗口算。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/board"
)

// 一百万窗口下预算是起作用的一边：窗口的 85% 是 85 万，交接线取 20 万这个预算值
// 本身，告警线是预算的 80% 份额（200000*80/85 = 188235）。到 20 万即交接（此时真实
// 占比只有 20%，旧逻辑要到 85 万才交接）；到告警线进告警带。它避免的失败：长会话
// 照旧涨到几十万 token 才换会话，一次请求的成本随轮数线性放大（实测第 45 轮的一次
// 请求是会话开头的 40 倍）。边界：交接线必须恰好是预算值——先把预算放大成压力窗口
// 再乘回 85% 的写法因整数除法得到 199999，模型和操作员看到的线与常量对不上；
// HandoffDone/HandoffBypassed 的语义不因预算线改变。
func TestBudgetCapsTheHandoffLineOnAMillionWindow(t *testing.T) {
	c := ContextStatus{Used: 200000, Window: 1000000}
	if got := c.Percent(); got != 20 {
		t.Fatalf("真实占比 = %d%%，夹具应为 20%%", got)
	}
	if !c.Handoff() {
		t.Fatal("100 万窗口下 20 万 token 没有交接：预算线没有生效")
	}
	if got := (ContextStatus{Window: 1000000}).Line(); got != CommanderContextBudget {
		t.Fatalf("Line() = %d，预算起作用时应恰好是预算值 %d", got, CommanderContextBudget)
	}
	if c := (ContextStatus{Used: 199999, Window: 1000000}); c.Handoff() {
		t.Fatal("199999 就交接了：交接线被算低了一档")
	}
	if got := (ContextStatus{Window: 1000000}).WarnLine(); got != 188235 { // 200000 * 80 / 85
		t.Fatalf("WarnLine() = %d，应为预算的 80%% 份额（188235）", got)
	}
	if c := (ContextStatus{Used: 188234, Window: 1000000}); c.Used >= c.WarnLine() {
		t.Fatal("188234 已进告警带：告警线被算低了一档")
	}
	if c := (ContextStatus{Used: 188235, Window: 1000000}); c.Used < c.WarnLine() {
		t.Fatal("到告警线（188235）仍不进告警带")
	}
	// 预算线不改变周期语义：交接仍一个周期一次。
	if c := (ContextStatus{Used: 200000, Window: 1000000, HandoffDone: true}); c.Handoff() {
		t.Fatal("预算线下 HandoffDone 不再抑制交接轮")
	}
	if c := (ContextStatus{Used: 200000, Window: 1000000, HandoffBypassed: true}); c.Handoff() {
		t.Fatal("预算线下 HandoffBypassed 不再抑制交接轮")
	}
	// HandoffForced 仍与预算线独立成立。
	if c := (ContextStatus{Used: 50000, Window: 1000000, HandoffForced: true}); !c.Handoff() {
		t.Fatal("预算线下 HandoffForced 的修复交接丢了")
	}
}

// 12.8 万窗口（今天线上真实的小窗口）下窗口是起作用的一边：压力窗口就是窗口
// 本身，线与今天逐字相同（交接线 10.88 万、告警线 10.24 万），预算句不出现，
// 交接句仍写真实百分比。它避免的失败：小窗口会话按 20 万 token 交接，直接撞上
// harness 在窗口附近自己压缩、笔记来不及写。
func TestSmallWindowKeepsTodaysLinesAndWording(t *testing.T) {
	c := ContextStatus{Window: 128000}
	if got := c.Line(); got != 108800 {
		t.Fatalf("Line() = %d，应为 108800（与今天逐字相同）", got)
	}
	if got := c.WarnLine(); got != 102400 {
		t.Fatalf("WarnLine() = %d，应为 102400（与今天逐字相同）", got)
	}
	if got := c.BudgetLine(); got != 0 {
		t.Fatalf("BudgetLine() = %d，窗口起作用时应为 0（字段缺席）", got)
	}
	if c := (ContextStatus{Used: 108800, Window: 128000}); !c.Handoff() {
		t.Fatal("12.8 万窗口的交接线被移动了")
	}
	if c := (ContextStatus{Used: 108799, Window: 128000}); c.Handoff() {
		t.Fatal("12.8 万窗口的交接线被提前了")
	}
	// 交接句与今天逐字相同（85%）。
	p := CommanderRoundPrompt(board.View{}, "笔记", "", ContextStatus{Used: 110000, Window: 128000}, RoundContext{Resume: true})
	if !strings.Contains(p, "上下文已经到 85%：本轮交接") {
		t.Fatalf("12.8 万窗口的交接句变了：\n%s", p)
	}
	// 告警带文案与今天逐字相同（写窗口的百分比），预算句不出现。
	near := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{Used: 104860, Window: 128000}, RoundContext{Resume: true})
	if strings.Contains(near, "token 预算") {
		t.Fatalf("窗口起作用时不该出现预算句：\n%s", near)
	}
	if !strings.Contains(near, "已接近交接线（85%）：") {
		t.Fatalf("窗口起作用时告警带文案变了：\n%s", near)
	}
}

// 窗口未知（≤0）不产生压力信号：没有交接线、没有告警带、没有交接轮，上下文
// 小节为空。它避免的失败：Used >= Line() 在线未知时恒真，把每一轮都变成交接轮。
// 边界：HandoffForced 的修复交接不依赖窗口，仍要成立。
func TestUnknownWindowProducesNoPressureSignal(t *testing.T) {
	c := ContextStatus{Used: 500000}
	if c.Handoff() {
		t.Fatal("窗口未知却产生了交接信号")
	}
	if c.Line() != 0 || c.WarnLine() != 0 || c.BudgetLine() != 0 {
		t.Fatalf("窗口未知时线应为 0：line=%d warn=%d budget=%d", c.Line(), c.WarnLine(), c.BudgetLine())
	}
	if s := contextSection(c); s != "" {
		t.Fatalf("窗口未知时上下文小节应为空：\n%s", s)
	}
	p := CommanderRoundPrompt(board.View{}, "笔记", "", c, RoundContext{Resume: true})
	if strings.Contains(p, "## 上下文") || strings.Contains(p, "## 交接（本轮必做）") {
		t.Fatalf("窗口未知时轮次输入里出现了压力段：\n%s", p)
	}
}

// 预算起作用时，交接句、上下文小节、决策日志备注三处都写出线的 token 数，
// 不出现「20%」这类看起来很小的百分比；真实占比照旧写。它避免的失败：模型读到
// 「上下文已经到 20%：本轮交接」会把交接当成误触发，操作员在决策日志里也读不懂
// 为什么 20% 就是交接轮。
func TestBudgetGoverningCopyNamesTheTokenLine(t *testing.T) {
	// 交接句：写 token 数与交接线，不写小百分比。
	p := CommanderRoundPrompt(board.View{}, "笔记", "", ContextStatus{Used: 205000, Window: 1000000}, RoundContext{Resume: true})
	if !strings.Contains(p, "已到交接线 200000") {
		t.Fatalf("交接句没有写出交接线的 token 数：\n%s", p)
	}
	if strings.Contains(p, "上下文已经到 20%") {
		t.Fatalf("交接句写出了误导性的小百分比：\n%s", p)
	}
	if !strings.Contains(p, "## 交接（本轮必做）") {
		t.Fatalf("预算触发的交接轮丢了交接契约：\n%s", p)
	}
	// 上下文小节：真实占比照旧，预算句写出线与到线后果。
	s := contextSection(ContextStatus{Used: 190000, Window: 1000000})
	if !strings.Contains(s, "190000/1000000（19%）") {
		t.Fatalf("真实占比没有照旧写出：\n%s", s)
	}
	if !strings.Contains(s, "200000") || !strings.Contains(s, "交接线") || !strings.Contains(s, "换新会话") {
		t.Fatalf("上下文小节没有写出预算交接线：\n%s", s)
	}
	if !strings.Contains(s, "已接近交接线（200000 token）") {
		t.Fatalf("告警带文案没有写出线的 token 数：\n%s", s)
	}
	// 决策日志备注：写线，不带百分比；窗口起作用时与今天逐字相同。
	note := (ContextStatus{Used: 205000, Window: 1000000}).HandoffNote()
	if !strings.Contains(note, "交接线 200000") || strings.Contains(note, "%") {
		t.Fatalf("交接轮备注 = %q，应写 token 线且不带百分比", note)
	}
	if got := (ContextStatus{Used: 110000, Window: 128000}).HandoffNote(); got != "上下文 85%：本轮是交接轮，重写 state.md 后收口（D80）" {
		t.Fatalf("窗口起作用时备注变了：%q", got)
	}
}

// 100 万窗口下 50 万 token（真实占比 50%，低于窗口的 80%）仍高于预算告警线
// 188235：周期状态不能像按百分比比较那样被重置，否则交接一次之后下一轮就把
// 周期清掉、剩下的爬升再也不交接、笔记再也不重写。低于 token 告警线时照常重置
// （验收项：轮次结束后低于告警线周期状态照常重置）。
func TestPressureCycleResetsByTheTokenWarnLine(t *testing.T) {
	run := func(lastContext int) *Runner {
		st := newStore(t)
		r := NewRunner(st, nil, "")
		r.ModelName, r.ContextWindow = "fixture", 1000000
		r.handoffDone = true // 刚交接过、还没压缩
		r.lastContext = lastContext
		r.Session = func() RoundContext { return RoundContext{Resume: true} }
		r.Commander = func(context.Context, string, bool) (RoundResult, error) {
			return RoundResult{ContextTokens: lastContext}, nil
		}
		d := r.Run(context.Background(), "manual", true)
		if d == nil {
			t.Fatal("这一轮没有跑起来")
		}
		return r
	}
	if r := run(500000); !r.handoffDone {
		t.Fatal("50 万 token（预算告警线之上）被按百分比重置了周期状态：剩余爬升不会再交接")
	}
	if r := run(100000); r.handoffDone {
		t.Fatal("低于预算告警线（188235）没有照常重置周期状态")
	}
}

// 决策行与运行器 Status 都要带上起作用的预算线（token），控制台才能解释
// 「20% 为什么是交接轮」；窗口起作用或窗口未知时字段缺席（omitempty）。它避免
// 的失败：前端只能拿百分比与「交接轮」并排，读不出线在哪里。
func TestContextLineRidesDecisionAndStatus(t *testing.T) {
	build := func(window, tokens int) (*Runner, *Decision) {
		st := newStore(t)
		r := NewRunner(st, nil, "")
		r.ModelName, r.ContextWindow = "fixture", window
		r.Session = func() RoundContext { return RoundContext{Resume: true} }
		r.Commander = func(context.Context, string, bool) (RoundResult, error) {
			return RoundResult{ContextTokens: tokens, ContextWindow: window}, nil
		}
		d := r.Run(context.Background(), "manual", true)
		if d == nil {
			t.Fatal("这一轮没有跑起来")
		}
		return r, d
	}
	r, d := build(1000000, 210000)
	if d.ContextLine != 200000 {
		t.Fatalf("决策行交接线 = %d，应为 200000", d.ContextLine)
	}
	if got := r.Status().ContextLine; got != 200000 {
		t.Fatalf("Status 交接线 = %d，应为 200000", got)
	}
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"context_line":200000`) {
		t.Fatalf("决策行 JSON 没有带 context_line：%s", raw)
	}
	// 窗口起作用时字段缺席。
	r, d = build(128000, 110000)
	if d.ContextLine != 0 {
		t.Fatalf("窗口起作用时决策行交接线 = %d，应为 0（缺席）", d.ContextLine)
	}
	raw, err = json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "context_line") {
		t.Fatalf("窗口起作用时决策行 JSON 不该有 context_line：%s", raw)
	}
	if got := r.Status().ContextLine; got != 0 {
		t.Fatalf("窗口起作用时 Status 交接线 = %d，应为 0", got)
	}
	// 窗口未知时同样缺席。
	r, d = build(0, 50000)
	if d.ContextLine != 0 {
		t.Fatalf("窗口未知时决策行交接线 = %d，应为 0（缺席）", d.ContextLine)
	}
	if got := r.Status().ContextLine; got != 0 {
		t.Fatalf("窗口未知时 Status 交接线 = %d，应为 0", got)
	}
}

// 「已跑过交接轮」与「已接近交接线」两句互斥，预算起作用时也一样：交接轮跑过之后
// 会话仍在告警带里，两句同时出现会一句话叫模型别再重写同一份笔记、下一句又叫它
// 立即整份重写。它避免的失败：把告警句从原来的分支里拿出来单独写，丢掉了互斥。
func TestWarnSentenceYieldsToHandoffDone(t *testing.T) {
	for _, c := range []ContextStatus{
		{Used: 190000, Window: 1000000, HandoffDone: true},
		{Used: 104860, Window: 128000, HandoffDone: true},
	} {
		s := contextSection(c)
		if strings.Contains(s, "已接近交接线") {
			t.Fatalf("已跑过交接轮的周期里又出现了告警句：\n%s", s)
		}
		if !strings.Contains(s, "这个压力周期已经跑过交接轮") {
			t.Fatalf("交接轮已跑过的事实丢了：\n%s", s)
		}
	}
}

// 窗口与预算擦边时取小值：窗口的 85% 不高于预算时窗口说了算（线是窗口的、文案
// 写百分比）；窗口的 85% 高过预算那一刻起预算说了算，线恰好是预算值，告警线是
// 预算的 80% 份额。它避免的失败：擦边处两套换算各算各的，交接线与告警线错位。
func TestLinePicksTheSmallerOfWindowAndBudgetAtTheEdge(t *testing.T) {
	byWindow := ContextStatus{Window: 235295} // 85% = 200000，不高于预算
	if byWindow.BudgetGoverned() || byWindow.Line() != 200000 || byWindow.WarnLine() != 188236 {
		t.Fatalf("窗口 235295 应由窗口决定：governed=%v line=%d warn=%d", byWindow.BudgetGoverned(), byWindow.Line(), byWindow.WarnLine())
	}
	byBudget := ContextStatus{Window: 235296} // 85% = 200001，高过预算
	if !byBudget.BudgetGoverned() || byBudget.Line() != 200000 || byBudget.WarnLine() != 188235 {
		t.Fatalf("窗口 235296 应由预算决定：governed=%v line=%d warn=%d", byBudget.BudgetGoverned(), byBudget.Line(), byBudget.WarnLine())
	}
}
