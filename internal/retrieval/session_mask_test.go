package retrieval

import (
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// A session read reflects the live row: a correction that lands between two
// reads is visible at its new assertion version (the fact is not withdrawn, so it
// stays decision material). A frozen page taken before the correction masks the
// row as a placeholder instead — see the cursor test in query_test.go.
func TestSessionReadShowsRevisedFactReadable(t *testing.T) {
	s := ledger(t)
	premise, err := s.AddFact(model.Fact{Kind: "host", Title: "10.0.0.9"})
	if err != nil {
		t.Fatal(err)
	}
	in, err := s.CreateIntent(model.Intent{Title: "意图", FromFactIDs: []string{premise.ID}})
	if err != nil {
		t.Fatal(err)
	}
	ev, err := s.AddEvidence(model.Evidence{IntentID: in.ID, URI: in.ID + "/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.AddFact(model.Fact{
		IntentID: in.ID, Kind: "vuln", Title: "SQLi in /search", Summary: "boolean based",
		EvidenceIDs: []string{ev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	page, err := Facts(s, FactQuery{Session: true, Intent: in.ID, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if got := findFact(page.Facts, out.ID); got == nil || got.Title != "SQLi in /search" {
		t.Fatalf("active fact not readable in session view: %+v", page.Facts)
	}

	// Rewrite the assertion text: the claim version moves, the row is still
	// active, so a fresh session read shows the new text.
	if _, err := s.UpdateFact(out.ID, func(f *model.Fact) { f.Summary = "boolean based, revised" }); err != nil {
		t.Fatal(err)
	}

	page, err = Facts(s, FactQuery{Session: true, Intent: in.ID, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	got := findFact(page.Facts, out.ID)
	if got == nil {
		t.Fatalf("fact vanished: %+v", page.Facts)
	}
	if got.Withdrawn() {
		t.Fatalf("active fact projected as withdrawn: %+v", got)
	}
	if got.Title != "SQLi in /search" || got.Summary != "boolean based, revised" || got.ClaimVersion != 2 {
		t.Fatalf("revised active fact should remain readable at v2: %+v", got)
	}
}

func findFact(facts []model.Fact, id string) *model.Fact {
	for i := range facts {
		if facts[i].ID == id {
			return &facts[i]
		}
	}
	return nil
}
