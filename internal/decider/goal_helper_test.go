package decider

import (
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// completeGoal stamps a goal with one reviewable, evidence-backed fact. The
// fact state no longer needs a review verdict: a review is an append-only record,
// and PinGoal checks the recorded row (exists, not withdrawn, reviewable kind,
// evidence belongs to the fact) instead of a removed "verified" status.
func completeGoal(t *testing.T, st *store.Store, goalID, evidenceID string) model.Fact {
	t.Helper()
	f, err := st.AddFact(model.Fact{Kind: "vuln", Title: "fixture support", EvidenceIDs: []string{evidenceID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.PinGoal(goalID, evidenceID, "fixture complete", []string{f.ID}); err != nil {
		t.Fatal(err)
	}
	return f
}
