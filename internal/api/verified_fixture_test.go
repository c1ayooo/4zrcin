package api

import (
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// proofFixture creates a fact and records the passing review production would
// record. A fact cannot be born "verified": review is an append-only record, so
// a fixture that needs a current proof has to ask the verifier for it.
func proofFixture(t *testing.T, st *store.Store, f model.Fact) model.Fact {
	t.Helper()
	created, err := st.AddFact(f)
	if err != nil {
		t.Fatal(err)
	}
	// Production always records the run that produced the verdict; a pass with no
	// run is not a current proof, so a fixture that leaves it out would build the
	// legacy shape instead of the normal one.
	if _, err := st.ReviewFact(model.Review{FactID: created.ID, Verdict: "pass", VerifierRun: "run-fixture"}); err != nil {
		t.Fatal(err)
	}
	got, ok := st.FactByID(created.ID)
	if !ok {
		t.Fatalf("fact %s vanished after review", created.ID)
	}
	return got
}
