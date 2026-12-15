package store

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// 结束一条意图运行：真实路径里 EndedAt 与结算记录写在同一笔 UpdateRun 里，
// 这里用同一个缝构造，不另走生命周期包。每次用新意图：StartIntentRun 会认领
// 意图，同一条意图同时只能有一个运行。
func endRunWithGain(t *testing.T, st *Store, settle *model.SettleRecord) {
	t.Helper()
	in, err := st.CreateIntent(model.Intent{Title: "运行所属的方向"})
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
		r.Settle = settle
	}); err != nil {
		t.Fatal(err)
	}
}

// 计入轮追加一格，格里的增益之和等于该轮窗口内结束的意图运行的运行增益之和；
// 没有结算记录的结束运行不进增益，也不被画成零产出——unmeasured 把它数出来。
// 复现的真实失败：增益算完即丢，看趋势只能靠分页；未测量的旧运行被读成零产出。
// 边界：窗口按上一计入轮的观察时间到本次观察时间切分（与三个计数同一窗口），
// 第一计入轮之前结束的运行属于第一格（与 Activity 的首个累计读数同一处理）。
func TestDecisionRoundSeriesCarriesCountersGainAndUnmeasured(t *testing.T) {
	st := openProgressStore(t, filepath.Join(t.TempDir(), "ledger.json"))
	defer st.Close()

	if _, err := st.ObserveDecisionRound(6); err != nil {
		t.Fatal(err)
	}
	endRunWithGain(t, st, &model.SettleRecord{
		Facts: 2,
		Gain:  model.SettleGain{Facts: 1, Coverage: 2},
	})
	endRunWithGain(t, st, nil) // 旧结算路径的行：结束了，没有结算记录
	if _, err := st.AddFact(model.Fact{Kind: "note", Title: "卡点线索"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ObserveDecisionRound(6); err != nil {
		t.Fatal(err)
	}

	series := st.RoundSeries()
	if len(series) != 2 {
		t.Fatalf("series = %d cells, want 2: %+v", len(series), series)
	}
	first, second := series[0], series[1]
	if first.Activity != 0 || first.Knowledge != 0 || first.Acceptance != 0 {
		t.Fatalf("first cell = %+v, want three zero counters", first)
	}
	if second.Knowledge != 1 || second.Activity != 0 || second.Acceptance != 0 {
		t.Fatalf("second cell counters = %+v, want knowledge 1 only", second)
	}
	if second.Gain != (model.SettleGain{Facts: 1, Coverage: 2}) {
		t.Fatalf("second cell gain = %+v, want the settled run's gain", second.Gain)
	}
	if second.Unmeasured != 1 {
		t.Fatalf("second cell unmeasured = %d, want the one run without a settlement record", second.Unmeasured)
	}
	if first.Unmeasured != 0 {
		t.Fatalf("first cell unmeasured = %d, want 0", first.Unmeasured)
	}
}

// 第一计入轮之前结束的运行进第一格。首个读数没有更早的水位，与 Activity
// 一样取累计值；把这段窗口画成空会让重启后的第一格谎报「无运行结束」。
func TestDecisionRoundSeriesFirstCellSumsPriorRuns(t *testing.T) {
	st := openProgressStore(t, filepath.Join(t.TempDir(), "ledger.json"))
	defer st.Close()
	endRunWithGain(t, st, &model.SettleRecord{
		Gain: model.SettleGain{Access: 1},
	})
	if _, err := st.ObserveDecisionRound(6); err != nil {
		t.Fatal(err)
	}
	series := st.RoundSeries()
	if len(series) != 1 || series[0].Gain != (model.SettleGain{Access: 1}) {
		t.Fatalf("series = %+v, want one cell carrying the prior run's gain", series)
	}
}

// 超过 8 格只留最近 8 格。每一轮的活动计数用一份新的事件增量区分（知识计数是
// 窗口值，区分不出轮次；活动是事件总量的差值，每轮加 i 个事件得到 i），序列丢
// 的必须是最旧的格子。
func TestDecisionRoundSeriesKeepsLastEight(t *testing.T) {
	st := openProgressStore(t, filepath.Join(t.TempDir(), "ledger.json"))
	defer st.Close()
	for i := 1; i <= 10; i++ {
		in, err := st.CreateIntent(model.Intent{Title: fmt.Sprintf("第 %d 轮的方向", i)})
		if err != nil {
			t.Fatal(err)
		}
		_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpdateRun(run.ID, func(r *model.Run) { r.Events = i }); err != nil {
			t.Fatal(err)
		}
		if _, err := st.ObserveDecisionRound(0); err != nil {
			t.Fatal(err)
		}
	}
	series := st.RoundSeries()
	if len(series) != 8 {
		t.Fatalf("series = %d cells, want the last 8 counted rounds", len(series))
	}
	for i, cell := range series {
		if cell.Activity != i+3 {
			t.Fatalf("cell %d activity = %d, want %d (oldest rounds dropped)", i, cell.Activity, i+3)
		}
	}
}

// 序列随决策轮的持久内存走：重启后保留，接着追加。
func TestDecisionRoundSeriesSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.json")
	st := openProgressStore(t, path)
	endRunWithGain(t, st, &model.SettleRecord{
		Gain: model.SettleGain{Facts: 1, Capabilities: 1},
	})
	if _, err := st.ObserveDecisionRound(6); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	reopened := openProgressStore(t, path)
	defer reopened.Close()
	series := reopened.RoundSeries()
	if len(series) != 1 || series[0].Gain != (model.SettleGain{Facts: 1, Capabilities: 1}) {
		t.Fatalf("series after reopen = %+v, want the cell to survive", series)
	}
	if _, err := reopened.ObserveDecisionRound(6); err != nil {
		t.Fatal(err)
	}
	if got := reopened.RoundSeries(); len(got) != 2 {
		t.Fatalf("series after the next round = %d cells, want 2", len(got))
	}
}
