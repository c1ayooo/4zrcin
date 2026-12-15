package board

// 4z: 工单 04 的待派发行历史尝试测试。一张工单反复失败时，指挥官要看到每次
// 尝试怎么结束、落了什么，而不是只有最后一次（规格用户故事 15）。读法在
// internal/kalman/output.go 的 Attempts；这里经 BuildFromDB 断言 View 与 JSON，
// 在先做法是 premise_test.go。

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/kalman"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

func attemptsDB(runs []model.Run) store.DB {
	return store.DB{
		Intents: []model.Intent{{ID: "in_a", Title: "反复失败的方向", Status: model.StatusPending}},
		Runs:    runs,
	}
}

func settledRun(id, status string, start time.Time, settle *model.SettleRecord) model.Run {
	r := model.Run{ID: id, IntentID: "in_a", Status: status, StartedAt: start, Settle: settle}
	ended := start.Add(time.Hour)
	r.EndedAt = &ended
	return r
}

// 工单 04：待派发意图行带全部历史尝试的结束类别与产出，按时间从早到新；没有
// 结算记录的旧行读作缺类别，不是全零产出。复现的真实失败：一个意图多次失败时
// 每次的产出不可见，指挥官只能对最后一次下判断。
//
// 缺席的两种 JSON 形状也在这里钉住：没有结算记录的运行行（旧数据、重启对账与
// 守卫回收写出的终态）不带 facts/notes 键——「没测过」不得被画成 "facts":0 的
// 零产出；有记录且全零的运行行键在、值为 0，与 decider.ContextPercent 的同一
// 约定（nil 是未上报，出现的 0 是真实观测）。
func TestFrontierCarriesAttemptHistory(t *testing.T) {
	base := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	db := attemptsDB([]model.Run{
		settledRun("r_legacy", model.RunDone, base.Add(-3*time.Hour), nil), // 旧行：没有结算记录
		settledRun("r_out", model.RunFailed, base.Add(-2*time.Hour), &model.SettleRecord{Facts: 2, Notes: 1}),
		settledRun("r_silent", model.RunDone, base.Add(-time.Hour), &model.SettleRecord{}),
	})

	v := BuildFromDB(db, 20)
	if len(v.Frontier) != 1 {
		t.Fatalf("frontier rows = %d, want 1", len(v.Frontier))
	}
	rows := v.Frontier[0].Attempts
	if len(rows) != 3 {
		t.Fatalf("attempts = %+v, want three", rows)
	}
	if rows[0].Run != "r_legacy" || rows[0].Category != "" {
		t.Fatalf("a legacy row must carry no category, not a derived one: %+v", rows[0])
	}
	if rows[0].Facts != nil || rows[0].Notes != nil {
		t.Fatalf("a row without a settlement record must carry neither count: %+v", rows[0])
	}
	if rows[1].Run != "r_out" || rows[1].Category != kalman.CategoryFailedWithOutput ||
		rows[1].Facts == nil || *rows[1].Facts != 2 || rows[1].Notes == nil || *rows[1].Notes != 1 {
		t.Fatalf("failed-with-output row = %+v", rows[1])
	}
	if rows[2].Run != "r_silent" || rows[2].Category != kalman.CategoryCompletedSilent ||
		rows[2].Facts == nil || *rows[2].Facts != 0 || rows[2].Notes == nil || *rows[2].Notes != 0 {
		t.Fatalf("completed-silent row = %+v", rows[2])
	}
	legacyJSON, err := json.Marshal(rows[0])
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(legacyJSON), `"facts"`) || strings.Contains(string(legacyJSON), `"notes"`) {
		t.Fatalf("无记录的尝试行不得带 facts/notes 键：%s", legacyJSON)
	}
	silentJSON, err := json.Marshal(rows[2])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(silentJSON), `"facts":0`) || !strings.Contains(string(silentJSON), `"notes":0`) {
		t.Fatalf("有记录且全零的尝试行要带键、值为 0：%s", silentJSON)
	}
	raw, err := json.Marshal(v.Frontier[0])
	if err != nil {
		t.Fatal(err)
	}
	js := string(raw)
	if !strings.Contains(js, `"attempts"`) || !strings.Contains(js, `"outcome_category":"failed_with_output"`) {
		t.Fatalf("frontier JSON lacks the attempt history: %s", js)
	}
}

// 工单 04：历史尝试有界——超出上限丢最旧的，最新几次留下；支持运行（复核、
// 报告、复测）不是本意图的尝试，不得混进来。
func TestFrontierAttemptsAreBoundedAndSkipSupportRuns(t *testing.T) {
	base := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	var runs []model.Run
	for i := 0; i < kalman.AttemptLimit+1; i++ {
		runs = append(runs, settledRun(fmtRun(i), model.RunFailed, base.Add(-time.Duration(10-i)*time.Hour), &model.SettleRecord{Facts: i + 1}))
	}
	runs = append(runs, model.Run{ID: "r_report", IntentID: "in_a", Status: model.RunDone, Purpose: "report", StartedAt: base})
	db := attemptsDB(runs)

	rows := BuildFromDB(db, 20).Frontier[0].Attempts
	if len(rows) != kalman.AttemptLimit {
		t.Fatalf("attempts = %d rows, want the bound %d", len(rows), kalman.AttemptLimit)
	}
	if rows[0].Run != fmtRun(1) {
		t.Fatalf("oldest kept row = %s, want the second-oldest (r0 dropped)", rows[0].Run)
	}
	for _, r := range rows {
		if r.Run == "r_report" {
			t.Fatalf("a support run rode the attempt history: %+v", r)
		}
	}
}

func fmtRun(i int) string { return "r_try_" + string(rune('a'+i)) }

// 工单 04：可见范围与前提标注一致——执行者的 board 不带按时间排的历史尝试
// （排过序的清单会被读成任务队列，在先做法是热事实与前提标注）；指挥官轮次
// 与控制台的视图都拿到，且会话投影不动控制台的视图。
func TestAttemptHistoryStaysOutOfExecutorSessions(t *testing.T) {
	base := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	db := attemptsDB([]model.Run{
		settledRun("r_out", model.RunFailed, base.Add(-time.Hour), &model.SettleRecord{Facts: 1}),
	})

	v := BuildFromDB(db, 20)
	if len(v.Frontier[0].Attempts) != 1 {
		t.Fatalf("fixture built no attempts: %+v", v.Frontier[0].Attempts)
	}
	session := ForSession(v)
	if len(session.Frontier[0].Attempts) != 0 {
		t.Fatalf("executor session carries the attempt history: %+v", session.Frontier[0].Attempts)
	}
	prompt := ForPrompt(v)
	if len(prompt.Frontier[0].Attempts) != 1 {
		t.Fatal("commander round lost the attempt history")
	}
	if len(v.Frontier[0].Attempts) != 1 {
		t.Fatal("ForSession mutated the console view")
	}
}
