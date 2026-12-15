package board

// 4z: 产品自己的决策轮序列测试（卡尔曼支线期 2；序列的追加与求和在 internal/store/rounds.go）。

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// 在真实账本里造一条已结束、带结算增益的意图运行，走 store 的正常写路径。
func endRunWithGain(t *testing.T, st *store.Store, gain model.SettleGain) {
	t.Helper()
	in, err := st.CreateIntent(model.Intent{Title: "结束的方向"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		r.Status = model.RunDone
		r.EndedAt = &now
		r.Settle = &model.SettleRecord{Gain: gain}
	}); err != nil {
		t.Fatal(err)
	}
}

// board 把决策轮序列带给指挥官与操作员（/api/board 的 JSON 带字段），执行者的
// 会话投影剥掉它：排过序的清单会被执行者读成任务队列（与热事实、翻转清单同一
// 边界）。序列的最后一格还要看得出「这一轮有几条结束的运行没有结算记录」——
// 未测量不能画成零产出。
func TestBoardCarriesDecisionRoundSeriesAndStripsItForSessions(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	endRunWithGain(t, st, model.SettleGain{Facts: 1, Coverage: 2})
	if _, err := st.ObserveDecisionRound(6); err != nil {
		t.Fatal(err)
	}

	v := Build(st, 20)
	if len(v.ProgressSeries) != 1 {
		t.Fatalf("progress series = %d cells, want 1: %+v", len(v.ProgressSeries), v.ProgressSeries)
	}
	cell := v.ProgressSeries[0]
	if cell.Gain != (model.SettleGain{Facts: 1, Coverage: 2}) {
		t.Fatalf("cell gain = %+v, want the settled run's gain", cell.Gain)
	}
	if cell.Knowledge != 0 || cell.Activity != 0 || cell.Acceptance != 0 {
		t.Fatalf("cell counters = %+v, want zeros (no fact or acceptance rows)", cell)
	}
	// The console reads the API board as JSON: the field must be on the wire.
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"progress_series":[`) || !strings.Contains(string(raw), `"gain":{`) {
		t.Fatalf("board JSON lacks progress_series/gain: %s", raw)
	}

	session := ForSession(v)
	if session.ProgressSeries != nil {
		t.Fatalf("session board carries the series: %+v", session.ProgressSeries)
	}
	// The strip must not touch the console's view: Build's copy stays intact.
	if len(v.ProgressSeries) != 1 {
		t.Fatalf("session strip mutated the source view: %+v", v.ProgressSeries)
	}
}

// 序列不能自己叫醒指挥官：指挥官轮次结束时才会计入一轮、序列才追加一格，如果
// 序列进了决策摘要，下一次心跳就会发现「board 变了」而叫醒指挥官，形成自己触
// 发自己的循环。这里钉住：计入一轮前后，除了序列本身，决策摘要与内容摘要都不
// 变（写入走不带版本号的落盘，写入计数不动）。在先做法：TestHeatDoesNotEnterDigest。
func TestDecisionRoundSeriesDoesNotEnterDigest(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	endRunWithGain(t, st, model.SettleGain{Access: 1})

	before := Build(st, 20)
	digestBefore := Digest(before)
	contentBefore := ContentDigest(before)

	if _, err := st.ObserveDecisionRound(6); err != nil {
		t.Fatal(err)
	}
	after := Build(st, 20)
	if len(after.ProgressSeries) != 1 {
		t.Fatalf("the counted round appended no cell: %+v", after.ProgressSeries)
	}
	if got := Digest(after); got != digestBefore {
		t.Fatalf("decision digest moved with the series: %s -> %s", digestBefore, got)
	}
	if got := ContentDigest(after); got != contentBefore {
		t.Fatalf("content digest moved with the series: %s -> %s", contentBefore, got)
	}
}

// 指挥官轮次输入直接放 ForPrompt 的 board JSON（decider.CommanderRoundPrompt），
// 会话投影把序列剥掉之后，提示词投影必须把它拿回来——否则序列只出现在 /api/board，
// 指挥官判断「项目在收敛还是空转」时反而看不到趋势（规格用户故事 21、21 的读面
// 就是这一轮的输入）。同时钉住边界：序列进的是轮次输入，不是决策摘要——提示词
// 视图的决策摘要与内容摘要都和原视图一致（在先做法
// TestDecisionRoundSeriesDoesNotEnterDigest）。
func TestForPromptCarriesDecisionRoundSeries(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	endRunWithGain(t, st, model.SettleGain{Facts: 1, Coverage: 2})
	if _, err := st.ObserveDecisionRound(6); err != nil {
		t.Fatal(err)
	}

	v := Build(st, 20)
	if len(v.ProgressSeries) != 1 {
		t.Fatalf("progress series = %d cells, want 1", len(v.ProgressSeries))
	}
	session := ForSession(v)
	if session.ProgressSeries != nil {
		t.Fatalf("session board carries the series: %+v", session.ProgressSeries)
	}
	prompt := ForPrompt(v)
	if len(prompt.ProgressSeries) != 1 || prompt.ProgressSeries[0] != v.ProgressSeries[0] {
		t.Fatalf("prompt board lost the series: %+v", prompt.ProgressSeries)
	}
	if got := Digest(prompt); got != Digest(v) {
		t.Fatalf("prompt digest moved with the series: %s -> %s", Digest(v), got)
	}
	if got := ContentDigest(prompt); got != ContentDigest(v) {
		t.Fatalf("content digest moved with the series: %s -> %s", ContentDigest(v), got)
	}
}

// BuildFromDB 直接从账本克隆取序列（rounds.go 的 roundSeries 一行调用）：无计入
// 轮的账本没有序列（nil，不是空清单），有计入轮的账本带的是拷贝——视图与克隆
// 不共享一片切片，控制台改视图不会写进冻结的克隆。守住的是取值收成一行调用
// （审查要点 9）之后拷贝与判空的边界不丢。
func TestBuildFromDBCopiesDecisionRoundSeries(t *testing.T) {
	db := store.DB{
		Memory: &store.Memory{RoundSeries: []store.RoundCell{{Knowledge: 1}}},
	}
	v := BuildFromDB(db, 20)
	if len(v.ProgressSeries) != 1 || v.ProgressSeries[0].Knowledge != 1 {
		t.Fatalf("BuildFromDB lost the series: %+v", v.ProgressSeries)
	}
	v.ProgressSeries[0].Knowledge = 9
	if db.Memory.RoundSeries[0].Knowledge != 1 {
		t.Fatalf("the view aliased the clone's series: %+v", db.Memory.RoundSeries)
	}

	empty := BuildFromDB(store.DB{}, 20)
	if empty.ProgressSeries != nil {
		t.Fatalf("a ledger with no counted round carries no series: %+v", empty.ProgressSeries)
	}
}
