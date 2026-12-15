package kalman

// 4z: 工单 02 的读时分类测试。「新格、一致、翻转」的口径在这里固定下来，
// 第 04 张工单会把它写进注意力原因。归属沿用 coverage 包的规则，不另写一套。

import (
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// runFact 是一条落在覆盖格上的观察：host:10.0.0.5 的 /admin 端点，anonymous
// 条件，恰好一份原件。
func runFact(id, runID, result string, at time.Time) model.Fact {
	f := model.Fact{
		ID:           id,
		Kind:         "note",
		EntityRef:    "host:10.0.0.5",
		AppliesTo:    &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
		Tags:         []string{model.TagAttempt, model.ResultPrefix + result},
		EvidenceIDs:  []string{"e1"},
		SourceRunID:  runID,
		CreatedAt:    at,
		ClaimVersion: 1,
	}
	if !at.IsZero() {
		f.ObservedAt = &at
	}
	return f
}

func runDB(facts ...model.Fact) store.DB {
	return store.DB{
		Evidence: []model.Evidence{
			{ID: "e1", Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous}},
		},
		Facts: facts,
	}
}

// 同一条观察相对同格更早的观察：没有更早观察是新格，结果相同是一致，结果
// 不同是翻转。纯函数口径，任何调用方（含第 04 张工单的注意力原因）都按这一份。
func TestClassifyCellObservation(t *testing.T) {
	at := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	cell := "10.0.0.5|endpoint|/admin|auth=anonymous"
	obs := CellObservation{Cell: cell, Result: "success", Fact: "f2", ClaimVersion: 1, At: at}
	if got := ClassifyCellObservation(nil, obs); got != ClassNewCell {
		t.Fatalf("no earlier observation classed %q, want %q", got, ClassNewCell)
	}
	earlier := []CellObservation{
		{Cell: cell, Result: "success", Fact: "f1", ClaimVersion: 1, At: at.Add(-time.Hour)},
		{Cell: "10.0.0.5|endpoint|/other|auth=anonymous", Result: "denied", Fact: "f0", ClaimVersion: 1, At: at.Add(-2 * time.Hour)},
	}
	if got := ClassifyCellObservation(earlier, obs); got != ClassConsistent {
		t.Fatalf("same-result earlier observations classed %q, want %q", got, ClassConsistent)
	}
	flipped := earlier
	flipped[0].Result = "denied"
	if got := ClassifyCellObservation(flipped, obs); got != ClassFlip {
		t.Fatalf("a differing earlier observation classed %q, want %q", got, ClassFlip)
	}
	// 同一时刻的两条观察靠事实 id 定先后：分类与行序无关。
	sameTime := []CellObservation{{Cell: cell, Result: "denied", Fact: "f1", ClaimVersion: 1, At: at}}
	if got := ClassifyCellObservation(sameTime, obs); got != ClassFlip {
		t.Fatalf("equal-time earlier fact classed %q, want %q", got, ClassFlip)
	}
	if got := ClassifyCellObservation(sameTime, CellObservation{Cell: cell, Result: "denied", Fact: "f0", ClaimVersion: 1, At: at}); got != ClassNewCell {
		t.Fatalf("the smaller fact id must not read as later: %q", got)
	}
}

// 一次运行的落账事实各自分类：新格、一致、翻转。更早的观察按观察时间取，
// 缺观察时间的事实按写入时间；不可归属的材料（多原件）不产生分类。
func TestClassifyRun(t *testing.T) {
	base := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	first := runFact("f_first", "r1", "denied", base.Add(-3*time.Hour))
	again := runFact("f_again", "r2", "denied", base.Add(-2*time.Hour))
	again.ObservedAt = nil // 缺观察时间：按写入时间
	over := runFact("f_over", "r3", "success", base.Add(-time.Hour))
	multi := runFact("f_multi", "r3", "success", base.Add(-30*time.Minute))
	multi.EvidenceIDs = []string{"e1", "e2"}

	db := runDB(first, again, over, multi)
	db.Evidence = append(db.Evidence, model.Evidence{ID: "e2", Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous}})

	got := map[string]ClassifiedObservation{}
	for _, c := range ClassifyRun(db, "r3") {
		got[c.Fact] = c
	}
	if len(got) != 1 {
		t.Fatalf("run r3 classified %d observations, want the attributable one only: %+v", len(got), got)
	}
	if c := got["f_over"]; c.Class != ClassFlip || c.Result != "success" || c.Cell == "" {
		t.Fatalf("run r3's differing observation = %+v, want %q on a cell", c, ClassFlip)
	}

	got["f_over"] = ClassifiedObservation{}
	for _, c := range ClassifyRun(db, "r1") {
		got[c.Fact] = c
	}
	if c := got["f_first"]; c.Class != ClassNewCell {
		t.Fatalf("the first observation on a cell = %+v, want %q", c, ClassNewCell)
	}

	for _, c := range ClassifyRun(db, "r2") {
		got[c.Fact] = c
	}
	if c := got["f_again"]; c.Class != ClassConsistent {
		t.Fatalf("the repeat observation = %+v, want %q", c, ClassConsistent)
	}
}
