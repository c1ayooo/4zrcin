package kalman

// 4z: 工单 04 的产出概况测试。失败运行的「白跑还是已有结果」要从结算记录读出来：
// 事实与线索条数、否定观察条数，以及本次运行的覆盖观察相对同格更早观察的三种
// 结果（新格、一致、翻转）的计数。分类口径沿用 ClassifyRun（工单 02 固定的那份），
// 这里只做计数，不另写一套。

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// outFact 与 premise_test.go 的 runFact 同形：一条落在覆盖格上的观察，
// 恰好一份原件。
func outFact(id, runID, result string, at time.Time) model.Fact {
	f := model.Fact{
		ID:          id,
		Kind:        "note",
		EntityRef:   "host:10.0.0.5",
		AppliesTo:   &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
		Tags:        []string{model.TagAttempt, model.ResultPrefix + result},
		EvidenceIDs: []string{"e1"},
		SourceRunID: runID,
		CreatedAt:   at,
		ObservedAt:  &at,
	}
	return f
}

func outDB(facts ...model.Fact) store.DB {
	return store.DB{
		Evidence: []model.Evidence{{ID: "e1", Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous}}},
		Facts:    facts,
	}
}

// 工单 04：一次失败运行的产出概况——结算记录冻结的事实/线索条数、否定观察
// 条数、覆盖观察的新格/一致/翻转计数。复现的真实失败：开发账本 9 个失败运行
// 全部落了事实，到达指挥官的只有同一句失败原因，得手工翻运行才知道是白跑还是
// 已有结果。边界：计数只来自该运行自己的记录与读时分类，不合成分数。
func TestFailedRunOutputProfilesTheLatestFailedAttempt(t *testing.T) {
	base := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	earlier := outFact("f_early", "r0", "denied", base.Add(-3*time.Hour))
	flip := outFact("f_flip", "r1", "success", base.Add(-time.Hour))       // 同格结果不同：翻转
	fresh := outFact("f_fresh", "r1", "denied", base.Add(-30*time.Minute)) // 别的格第一次观察：新格、否定
	fresh.AppliesTo = &model.FactScope{Kind: model.ScopeEndpoint, Value: "/other"}
	plain := model.Fact{ID: "f_plain", Kind: "host", SourceRunID: "r1", CreatedAt: base.Add(-20 * time.Minute)} // 无结果标签：不进分类
	clue := model.Fact{ID: "f_clue", Kind: "note", SourceRunID: "r1", CreatedAt: base.Add(-10 * time.Minute)}   // 线索：不进分类

	db := outDB(earlier, flip, fresh, plain, clue)
	db.Runs = []model.Run{
		{ID: "r1", IntentID: "in_a", Status: model.RunFailed,
			Settle: &model.SettleRecord{Facts: 2, Notes: 1}},
	}

	out := FailedRunOutput(db, "in_a")
	if out == nil {
		t.Fatal("the failed attempt's output profile is missing")
	}
	if out.Facts != 2 || out.Notes != 1 {
		t.Fatalf("facts/notes = %d/%d, want the frozen settlement record's 2/1", out.Facts, out.Notes)
	}
	if out.Negative != 1 {
		t.Fatalf("negative observations = %d, want the one denied observation this run landed", out.Negative)
	}
	if out.NewCell != 1 || out.Consistent != 0 || out.Flip != 1 {
		t.Fatalf("class counts = new %d consistent %d flip %d, want 1/0/1", out.NewCell, out.Consistent, out.Flip)
	}
	summary := out.Summary()
	for _, want := range []string{"事实 2 条", "线索 1 条", "否定观察 1 条", "新格 1", "一致 0", "翻转 1"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("summary %q lacks %q", summary, want)
		}
	}
}

// 工单 04：没有产出概况的情形一个不缺——最新尝试已完成、失败行没有结算记录
// （旧行，缺席不是全零）、失败但什么都没落（失败原因本身就够）、最新尝试已不是
// 失败行（更早的失败是历史）。这些情形注意力原因保持原文，不得拼出「落了 0 条」。
func TestFailedRunOutputStaysAbsentWhenNothingChangesJudgement(t *testing.T) {
	base := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	mk := func(runs []model.Run) store.DB {
		db := outDB(outFact("f_early", "r0", "denied", base.Add(-3*time.Hour)))
		db.Runs = runs
		return db
	}
	done := model.Run{ID: "r_done", IntentID: "in_a", Status: model.RunDone, StartedAt: base, Settle: &model.SettleRecord{Facts: 3}}
	legacy := model.Run{ID: "r_legacy", IntentID: "in_a", Status: model.RunFailed, StartedAt: base}
	silent := model.Run{ID: "r_silent", IntentID: "in_a", Status: model.RunFailed, StartedAt: base, Settle: &model.SettleRecord{}}

	if out := FailedRunOutput(mk([]model.Run{done}), "in_a"); out != nil {
		t.Fatalf("a done latest attempt carries no failure profile: %+v", out)
	}
	if out := FailedRunOutput(mk([]model.Run{legacy}), "in_a"); out != nil {
		t.Fatalf("a legacy failed row (no settlement record) carries no profile: %+v", out)
	}
	if out := FailedRunOutput(mk([]model.Run{silent}), "in_a"); out != nil {
		t.Fatalf("a failed-silent row carries no profile: %+v", out)
	}
	// r_done 更新：更早的失败行是历史，不得拿来拼「上轮失败」。
	older := model.Run{ID: "r_old", IntentID: "in_a", Status: model.RunFailed, StartedAt: base.Add(-time.Hour),
		Settle: &model.SettleRecord{Facts: 5}}
	if out := FailedRunOutput(mk([]model.Run{older, done}), "in_a"); out != nil {
		t.Fatalf("an older failed attempt behind a newer done one is history: %+v", out)
	}
	if out := FailedRunOutput(mk([]model.Run{done}), "in_other"); out != nil {
		t.Fatalf("another direction's runs leaked into the profile: %+v", out)
	}
}

// 同一结束时刻取更新的一行；顺序按开始时间。同刻是夹具边界，靠 id 定序保持
// 确定。
func TestFailedRunOutputBreaksStartedAtTiesByRunID(t *testing.T) {
	at := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	a := model.Run{ID: "r_a", IntentID: "in_a", Status: model.RunFailed, StartedAt: at, Settle: &model.SettleRecord{}}
	b := model.Run{ID: "r_b", IntentID: "in_a", Status: model.RunFailed, StartedAt: at, Settle: &model.SettleRecord{Facts: 4}}
	db := outDB()
	db.Runs = []model.Run{b, a}
	if out := FailedRunOutput(db, "in_a"); out == nil || out.Facts != 4 {
		t.Fatalf("tie did not resolve to the later run id: %+v", out)
	}
}

// 一次读取把索引只建一遍（审查要点 12 的读法）：OutputIndexForDB 的三个读法——
// 历史尝试、失败产出概况、前提索引上的分类——必须与各自的一次性形式（Attempts /
// FailedRunOutput / ClassifyRun）给出相同答案。board 的待派发行与注意力原因走
// 的是索引路径，断言分叉即两套口径。边界：同一 db、同一时刻构造索引。
func TestOutputIndexMatchesOneShotReads(t *testing.T) {
	base := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	earlier := outFact("f_early", "r0", "denied", base.Add(-3*time.Hour))
	flip := outFact("f_flip", "r1", "success", base.Add(-time.Hour))
	fresh := outFact("f_fresh", "r1", "denied", base.Add(-30*time.Minute))
	fresh.AppliesTo = &model.FactScope{Kind: model.ScopeEndpoint, Value: "/other"}

	db := outDB(earlier, flip, fresh)
	db.Runs = []model.Run{
		{ID: "r0", IntentID: "in_a", Status: model.RunDone, StartedAt: base.Add(-2 * time.Hour), Settle: &model.SettleRecord{Facts: 1}},
		{ID: "r1", IntentID: "in_a", Status: model.RunFailed, StartedAt: base.Add(-time.Hour), Settle: &model.SettleRecord{Facts: 2, Notes: 1}},
		{ID: "r_sup", IntentID: "in_a", Purpose: "verifier", Status: model.RunDone, StartedAt: base},
	}

	ix := OutputIndexForDB(db)
	if got, want := ix.Attempts("in_a"), Attempts(db, "in_a"); !reflect.DeepEqual(got, want) || len(got) != 2 {
		t.Fatalf("indexed attempts %+v differ from one-shot %+v", got, want)
	}
	// 支持运行被同一谓词挡在外面：verifier 不进历史尝试。
	for _, a := range ix.Attempts("in_a") {
		if a.Run == "r_sup" {
			t.Fatalf("support run leaked into the indexed attempts: %+v", a)
		}
	}
	gotProfile, wantProfile := ix.FailedRunOutput("in_a"), FailedRunOutput(db, "in_a")
	if !reflect.DeepEqual(gotProfile, wantProfile) || gotProfile == nil || gotProfile.Flip != 1 {
		t.Fatalf("indexed failure profile %+v differs from one-shot %+v", gotProfile, wantProfile)
	}
	gotClass, wantClass := ix.Premises.ClassifyRun("r1"), ClassifyRun(db, "r1")
	if !reflect.DeepEqual(gotClass, wantClass) || len(gotClass) != 2 {
		t.Fatalf("indexed classification differs from one-shot: %+v vs %+v", gotClass, wantClass)
	}
	gotFlips, wantFlips := ix.Premises.Flips(0), PremiseIndexForDB(db, base).Flips(0)
	if !reflect.DeepEqual(gotFlips, wantFlips) || len(gotFlips) != 1 {
		t.Fatalf("indexed flips differ from a direct index: %+v vs %+v", gotFlips, wantFlips)
	}
}
