package store

// Fact writes after 4.1 carry no verdict: the writer declares a base
// (DeclaredConfidence) and content; withdrawal is a later state change, never a
// birth state. The retired "writer cannot mint verified" tests are gone with the
// status column; what remains is the normalization and the withdrawal
// bookkeeping rule that replaces it.

import (
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// AddFact normalizes the declared base to observed|inferred and clears any
// retraction fields a caller passed in: a new row is active, and a forgotten
// call site cannot mint an inferred/withdrawn row by accident. Boundary: the
// store never derives a second confidence label, so the returned row carries
// exactly the declared base and nothing else.
func TestAddFactNormalizesBaseAndBirthState(t *testing.T) {
	s := open(t)
	cases := []struct{ in, want string }{
		{"", "observed"},
		{"garbage", "observed"},
		{"observed", "observed"},
		{"inferred", "inferred"},
	}
	for _, tc := range cases {
		f, err := s.AddFact(model.Fact{Kind: "vuln", Title: "row-" + tc.in, DeclaredConfidence: tc.in})
		if err != nil {
			t.Fatal(err)
		}
		if f.DeclaredConfidence != tc.want {
			t.Fatalf("declared %q normalized to %q, want %q", tc.in, f.DeclaredConfidence, tc.want)
		}
		if f.Assumption() != (tc.want == "inferred") {
			t.Fatalf("assumption = %v for base %q", f.Assumption(), f.DeclaredConfidence)
		}
	}
	// A caller-supplied retraction on a brand-new row is dropped: withdrawal is
	// a state change on an existing assertion, not a way to publish one dead.
	f, err := s.AddFact(model.Fact{
		Kind: "vuln", Title: "born dead", ClaimVersion: 9,
		RetractedBy: "forger", RetractionReason: "smuggled", RetractedClaimVersion: 9,
	})
	if err != nil {
		t.Fatal(err)
	}
	if f.Withdrawn() || f.RetractedBy != "" || f.RetractionReason != "" || f.RetractedClaimVersion != 0 {
		t.Fatalf("a new row was born withdrawn: %+v", f)
	}
	if f.ClaimVersion != 1 {
		t.Fatalf("a new row started at v%d, want v1", f.ClaimVersion)
	}
}

// A bookkeeping-only write keeps a withdrawal exactly as recorded: the mark
// belongs to the assertion, and renaming a display label does not resurrect it.
// Only a claim change clears it (TestWithdrawFactKeepsTheRow... covers that).
func TestBookkeepingWriteKeepsWithdrawal(t *testing.T) {
	s := open(t)
	f, err := s.AddFact(model.Fact{Kind: "note", Title: "原始观察", Summary: "s"})
	if err != nil {
		t.Fatal(err)
	}
	withdrawn, err := s.WithdrawFact(f.ID, "operator", "r_1", "判断不成立")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.UpdateFact(f.ID, func(row *model.Fact) { row.Title = "改个显示名" })
	if err != nil {
		t.Fatal(err)
	}
	if !got.Withdrawn() || got.RetractedBy != "operator" || got.RetractionReason != "判断不成立" {
		t.Fatalf("bookkeeping write cleared the withdrawal: %+v", got)
	}
	if got.ClaimVersion != withdrawn.ClaimVersion || got.ClaimHash != withdrawn.ClaimHash {
		t.Fatalf("bookkeeping write moved the claim: v%d -> v%d", withdrawn.ClaimVersion, got.ClaimVersion)
	}
}
