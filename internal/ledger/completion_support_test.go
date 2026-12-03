package ledger

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// Withdrawal is the fact's only state since 4.1, and it is the one that must not
// close a goal: an author who said "this record should not stand" cannot have the
// same row counted as the goal's basis. The retired test used Status="rejected"
// for this; rejection no longer exists, so withdrawing the cited row is the
// reproduction.
func TestWithdrawnFactCannotCloseGoal(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	e, err := st.AddEvidence(model.Evidence{URI: "in_1/proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{Kind: "vuln", Title: "withdrawn", EvidenceIDs: []string{e.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.WithdrawFact(f.ID, "operator", "", "不是真实观察"); err != nil {
		t.Fatal(err)
	}
	g, err := st.AddGoal(model.Goal{Statement: "goal"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := CompleteGoal(st, g.ID, []string{f.ID}, "claim is enough")
	if err == nil && got.Met {
		t.Fatal("withdrawn fact was accepted as the basis for a completed goal")
	}
	if err != nil && !strings.Contains(err.Error(), "已撤回") {
		t.Fatalf("refusal does not explain the withdrawal: %v", err)
	}
}
