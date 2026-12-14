package decider

import (
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// A stamped goal whose declared coverage still names untested cells must not be
// treated as finished: the receipt already carries the blind-spot Keys, so the
// loop needs one more decision round to test them or to record the operator's
// waiver. Duplicate blind-spot rows are the same key, so waiving it once is
// enough.
func TestStopLineHoldsWorkOpenForUnwaivedBlindSpots(t *testing.T) {
	st := newStore(t)
	ev, err := st.AddEvidence(model.Evidence{URI: "fixture.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{Kind: "vuln", Title: "support", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	g, err := st.AddGoal(model.Goal{Statement: "cover /web anonymously"})
	if err != nil {
		t.Fatal(err)
	}
	receipt := &model.CoverageReceipt{
		TotalKnown: true,
		Total:      3,
		Covered:    1,
		Untested:   2,
		BlindSpots: []model.ReceiptItem{
			{Key: "10.0.0.5|endpoint|/web/b|auth=anonymous", Title: "10.0.0.5 /web/b auth=anonymous", Reason: "未测"},
			{Key: "10.0.0.5|endpoint|/web/b|auth=anonymous", Title: "10.0.0.5 /web/b auth=anonymous", Reason: "未测"},
			{Key: "10.0.0.5|endpoint|/web/c|auth=anonymous", Title: "10.0.0.5 /web/c auth=anonymous", Reason: "未测"},
		},
	}
	if _, err := st.PinGoalByRun(g.ID, ev.ID, "fixture complete", []string{f.ID}, "", receipt); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetGoalCoverageScope(g.ID, &model.GoalCoverage{PathPrefixes: []string{"/web"}}); err != nil {
		t.Fatal(err)
	}

	r := NewRunner(st, nil, "")
	if r.workFinished() {
		t.Fatal("workFinished ignored unwaived blind spots and may auto-pause before they are addressed")
	}
	if !r.needsAttention() {
		t.Fatal("an unwaived blind spot must require a decision round")
	}

	// Waiving only /web/b leaves /web/c open; the duplicate /web/b row is not
	// a second thing to waive.
	if _, err := st.SetGoalCoverageScope(g.ID, &model.GoalCoverage{
		PathPrefixes: []string{"/web"},
		Waivers:      []string{"10.0.0.5|endpoint|/web/b|auth=anonymous"},
	}); err != nil {
		t.Fatal(err)
	}
	if r.workFinished() {
		t.Fatal("one remaining unwaived blind spot was ignored")
	}

	// Both keys waived: the declared surface is accounted for, so the project
	// may settle.
	if _, err := st.SetGoalCoverageScope(g.ID, &model.GoalCoverage{
		PathPrefixes: []string{"/web"},
		Waivers: []string{
			"10.0.0.5|endpoint|/web/b|auth=anonymous",
			"10.0.0.5|endpoint|/web/c|auth=anonymous",
		},
	}); err != nil {
		t.Fatal(err)
	}
	r = NewRunner(st, nil, "")
	if !r.workFinished() {
		t.Fatal("all blind spots waived but workFinished is still false")
	}
	if r.needsAttention() {
		t.Fatal("all blind spots waived but a decision round is still demanded")
	}
}

// Goals stamped before CoverageScope existed (and goals that never declared
// one) keep the old completion behaviour: a met goal with no open work is
// finished even if its material receipt mentions blind spots from some other
// source.
func TestWorkFinishedIgnoresBlindSpotsWithoutADeclaredScope(t *testing.T) {
	st := newStore(t)
	ev, err := st.AddEvidence(model.Evidence{URI: "fixture.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{Kind: "vuln", Title: "support", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	g, err := st.AddGoal(model.Goal{Statement: "legacy goal"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.PinGoalByRun(g.ID, ev.ID, "fixture complete", []string{f.ID}, "", &model.CoverageReceipt{
		BlindSpots: []model.ReceiptItem{{Key: "cell:orphan", Reason: "未测"}},
	}); err != nil {
		t.Fatal(err)
	}

	r := NewRunner(st, nil, "")
	if !r.workFinished() {
		t.Fatal("a met goal without CoverageScope changed behaviour")
	}
	if r.needsAttention() {
		t.Fatal("a met goal without CoverageScope demanded a round")
	}
}
