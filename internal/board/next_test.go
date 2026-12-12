package board

import (
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// nextFixture builds one hot direction, one cold direction, one stopped
// direction and one direction whose premise is still being produced.
func nextFixture(now time.Time) store.DB {
	return store.DB{
		Facts: []model.Fact{
			{ID: "f_hot", Kind: "vuln", ClaimForm: model.ClaimObservation, CreatedAt: now.Add(-time.Minute)},
			{ID: "f_cold", Kind: "host", CreatedAt: now.Add(-72 * time.Hour)},
			{ID: "f_live", Kind: "service", IntentID: "in_live", CreatedAt: now.Add(-time.Minute)},
		},
		Intents: []model.Intent{
			{ID: "in_live", Title: "live producer", Status: model.StatusRunning, CreatedAt: now.Add(-2 * time.Hour)},
			{ID: "in_cold", Title: "cold lead", Status: model.StatusPending, FromFactIDs: []string{"f_cold"}, CreatedAt: now.Add(-time.Hour)},
			{ID: "in_hot", Title: "hot lead", Status: model.StatusPending, FromFactIDs: []string{"f_hot"}, CreatedAt: now.Add(-time.Hour)},
			{ID: "in_stopped", Title: "stopped", Status: model.StatusPending, FromFactIDs: []string{"f_cold"}, StoppedReason: "运行失败：fixture", CreatedAt: now.Add(-time.Hour)},
			{ID: "in_child", Title: "depends on live", Status: model.StatusPending, FromFactIDs: []string{"f_live"}, CreatedAt: now.Add(-time.Hour)},
		},
	}
}

// Next returns what an executor may claim: independent pending directions in
// heat order. Stopped and live-dependent rows never appear.
func TestNextReturnsIndependentDirectionsHottestFirst(t *testing.T) {
	db := nextFixture(time.Now())
	got := Next(db, NextFilter{})
	var ids []string
	for _, fi := range got {
		ids = append(ids, fi.ID)
	}
	if len(ids) != 2 || ids[0] != "in_hot" || ids[1] != "in_cold" {
		t.Fatalf("candidates = %v, want [in_hot in_cold]", ids)
	}
	if got[0].Heat == nil || got[0].Heat.Score <= got[1].Heat.Score {
		t.Fatalf("candidate heat not ordered: %+v", got)
	}

	// Exclude is how a caller skips the direction it just finished.
	rest := Next(db, NextFilter{Exclude: []string{"in_hot"}})
	if len(rest) != 1 || rest[0].ID != "in_cold" {
		t.Fatalf("excluded candidates = %+v", rest)
	}
}

// Skills and node narrow the candidate list without changing its order.
func TestNextFiltersBySkillAndNode(t *testing.T) {
	now := time.Now()
	db := store.DB{
		Facts: []model.Fact{{ID: "f1", Kind: "host", CreatedAt: now.Add(-time.Minute)}},
		Intents: []model.Intent{
			{ID: "in_web", Title: "web", Status: model.StatusPending, FromFactIDs: []string{"f1"}, Skills: []string{"web"}, Node: "node-a", CreatedAt: now.Add(-time.Hour)},
			{ID: "in_ad", Title: "ad", Status: model.StatusPending, FromFactIDs: []string{"f1"}, Skills: []string{"ad"}, Node: "node-b", CreatedAt: now.Add(-time.Hour)},
		},
	}
	ids := func(f NextFilter) []string {
		var out []string
		for _, fi := range Next(db, f) {
			out = append(out, fi.ID)
		}
		return out
	}
	if got := ids(NextFilter{Skills: []string{"web"}}); len(got) != 1 || got[0] != "in_web" {
		t.Fatalf("skill filter = %v", got)
	}
	if got := ids(NextFilter{Node: "node-b"}); len(got) != 1 || got[0] != "in_ad" {
		t.Fatalf("node filter = %v", got)
	}
	if got := ids(NextFilter{Skills: []string{"web", "ad"}}); len(got) != 2 {
		t.Fatalf("any-of skill filter = %v", got)
	}
	if got := ids(NextFilter{Skills: []string{"web"}, Node: "node-b"}); len(got) != 0 {
		t.Fatalf("skill+node mismatch = %v", got)
	}
}
