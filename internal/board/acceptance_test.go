package board

import (
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// A criterion's status is a ledger-derived judgement signal, never a gate and
// never a persisted fact state. It answers "does a backed result exist for this
// member" from the intent's facts and their original evidence:
//   - no tagged fact -> pending;
//   - tagged fact + verifiable evidence -> result;
//   - tagged fact + named but unverifiable evidence -> unattributed;
//   - tagged fact + no evidence -> no_evidence.
//
// A withdrawn fact stops counting. This is why the derivation is read-time and
// the board is rebuilt after every correction.
func TestDeriveAcceptanceStatuses(t *testing.T) {
	verifiable := model.Evidence{ID: "e-ok", Digest: strings.Repeat("a", 64)}
	unverifiable := model.Evidence{ID: "e-bad", Digest: "not-a-digest"}
	ev := map[string]model.Evidence{"e-ok": verifiable, "e-bad": unverifiable}
	facts := []model.Fact{
		{ID: "f1", IntentID: "in", Tags: []string{"accept:c1"}, EvidenceIDs: []string{"e-ok"}},
		{ID: "f2", IntentID: "in", Tags: []string{"accept:c2"}, EvidenceIDs: []string{"e-bad"}},
		{ID: "f3", IntentID: "in", Tags: []string{"accept:c3"}},
		{ID: "f4", IntentID: "in", Tags: []string{"accept:c4"}, EvidenceIDs: []string{"e-ok"}},
		// wrong intent and withdrawn must not count
		{ID: "f5", IntentID: "other", Tags: []string{"accept:c4"}, EvidenceIDs: []string{"e-ok"}},
		{ID: "f6", IntentID: "in", Tags: []string{"accept:c1"}, EvidenceIDs: []string{"e-ok"}, RetractedAt: func() *time.Time { t := time.Now(); return &t }()},
	}
	a := &model.Acceptance{Mode: model.AcceptanceAll, Criteria: []model.AcceptanceCriterion{
		{ID: "c1", Text: "one"}, {ID: "c2", Text: "two"}, {ID: "c3", Text: "three"},
		{ID: "c4", Text: "four"}, {ID: "c5", Text: "five"},
	}}
	out := deriveAcceptance(a, "in", facts, ev)
	if out == nil || len(out.Criteria) != 5 {
		t.Fatalf("deriveAcceptance returned %+v", out)
	}
	want := []string{
		model.AcceptanceResult,       // c1: live f1 still has verifiable evidence despite withdrawn f6
		model.AcceptanceUnattributed, // c2: named but unverifiable
		model.AcceptanceNoEvidence,   // c3: tagged, no evidence
		model.AcceptanceResult,       // c4: live f4; other-intent f5 ignored
		model.AcceptancePending,      // c5: no tagged fact
	}
	for i, status := range want {
		if out.Criteria[i].Status != status {
			t.Errorf("criterion %s status = %s, want %s", out.Criteria[i].ID, out.Criteria[i].Status, status)
		}
		if out.Criteria[i].Text != a.Criteria[i].Text {
			t.Errorf("criterion %s text was rewritten: %q", out.Criteria[i].ID, out.Criteria[i].Text)
		}
	}
	if len(out.Criteria[0].EvidenceRefs) == 0 {
		t.Error("result criterion should carry evidence refs for the decider to open")
	}
}

// A generalization needs enumerated evidence (>=2 verifiable observations) to
// count as a result, and a hypothesis never does — a single witness or a bare
// inference cannot be promoted to a universal conclusion just because it was
// tagged. Both stay visible; only the status is withheld.
func TestDeriveAcceptanceClaimForm(t *testing.T) {
	ok := func(id string) model.Evidence { return model.Evidence{ID: id, Digest: strings.Repeat("b", 64)} }
	ev := map[string]model.Evidence{"e1": ok("e1"), "e2": ok("e2")}
	one := []model.Fact{{ID: "f", IntentID: "in", Tags: []string{"accept:c"}, ClaimForm: model.ClaimGeneralization, EvidenceIDs: []string{"e1"}}}
	two := []model.Fact{{ID: "f", IntentID: "in", Tags: []string{"accept:c"}, ClaimForm: model.ClaimGeneralization, EvidenceIDs: []string{"e1", "e2"}}}
	hyp := []model.Fact{{ID: "f", IntentID: "in", Tags: []string{"accept:c"}, ClaimForm: model.ClaimHypothesis, EvidenceIDs: []string{"e1"}}}
	m := &model.Acceptance{Criteria: []model.AcceptanceCriterion{{ID: "c", Text: "x"}}}
	if got := deriveAcceptance(m, "in", one, ev).Criteria[0].Status; got != model.AcceptanceUnattributed {
		t.Fatalf("single-observation generalization = %s, want unattributed", got)
	}
	if got := deriveAcceptance(m, "in", two, ev).Criteria[0].Status; got != model.AcceptanceResult {
		t.Fatalf("enumerated generalization = %s, want result", got)
	}
	if got := deriveAcceptance(m, "in", hyp, ev).Criteria[0].Status; got != model.AcceptanceUnattributed {
		t.Fatalf("hypothesis = %s, want unattributed", got)
	}
}

// The commander prompt carries a bounded, most-recent slice of observed hosts
// so it can see where work exists but nothing is aimed. The full list stays on
// the console board; only the prompt copy is clipped.
func TestPromptCoverageBoundsToMostRecent(t *testing.T) {
	base := time.Now()
	items := make([]CoverageItem, 0, PromptCoverageCap+5)
	for i := 0; i < PromptCoverageCap+5; i++ {
		items = append(items, CoverageItem{Host: "h" + string(rune('a'+i)), LastSeen: base.Add(time.Duration(i) * time.Minute)})
	}
	out := promptCoverage(items, PromptCoverageCap)
	if len(out) != PromptCoverageCap {
		t.Fatalf("coverage clipped to %d, want %d", len(out), PromptCoverageCap)
	}
	if out[0].Host != "h"+string(rune('a'+PromptCoverageCap+4)) {
		t.Fatalf("most recent host first: got %q", out[0].Host)
	}
	if promptCoverage(nil, PromptCoverageCap) != nil {
		t.Fatal("empty coverage should stay nil")
	}
}

func TestDeriveAcceptanceNilForEmptyManifest(t *testing.T) {
	if got := deriveAcceptance(nil, "in", nil, nil); got != nil {
		t.Fatalf("nil manifest should stay nil, got %+v", got)
	}
	if got := deriveAcceptance(&model.Acceptance{}, "in", nil, nil); got != nil {
		t.Fatalf("empty manifest should stay nil, got %+v", got)
	}
}
