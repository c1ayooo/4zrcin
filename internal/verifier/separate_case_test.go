package verifier

import (
	"context"
	"errors"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// separateNodeExec is a registry whose "lab" node declares the case directory
// not shared. The reviewer re-proves a finding by reading its original
// evidence, so a review must refuse on such a node — synchronously, without a
// run row or a review record that pretends anything ran.
type separateNodeExec struct {
	*stubExec
}

func (separateNodeExec) Name() string { return "nodes" }

func (separateNodeExec) Nodes() []executor.NodeInfo {
	falsy := false
	return []executor.NodeInfo{
		{ID: "local", Transport: "aop", Default: true},
		{ID: "lab", Transport: "aop", SharedCase: &falsy},
	}
}

func (separateNodeExec) ResolveNode(requested string) string {
	if requested == "" {
		return "local"
	}
	return requested
}

func TestReviewRefusesANodeWithoutASharedCaseDirectory(t *testing.T) {
	st, fact, root := setup(t)
	v := New(st, &separateNodeExec{&stubExec{body: `{"verdict":"pass","notes":"复现了"}`}}, root)
	v.NodeFor = func(model.Fact) string { return "lab" }

	// The synchronous entry (the operator's verify button) answers the refusal.
	err := v.Start(context.Background(), fact.ID, nil)
	var separate *executor.SeparateCaseErr
	if !errors.As(err, &separate) || separate.Node != "lab" {
		t.Fatalf("Start err = %v, want SeparateCaseErr naming lab", err)
	}
	// The batch entry (verify-pending runs Run) refuses without a trace of a run.
	if _, err := v.Run(context.Background(), fact.ID); !errors.As(err, &separate) {
		t.Fatalf("Run err = %v, want SeparateCaseErr", err)
	}
	for _, r := range st.Snapshot().Runs {
		if r.Purpose == "verifier" {
			t.Fatalf("a refused review left a run row behind: %+v", r)
		}
	}
	if reviews := st.Reviews(fact.ID); len(reviews) != 0 {
		t.Fatalf("a refused review left a review record: %+v", reviews)
	}
}

// A review aimed at a node that does share the case directory runs as before.
func TestReviewOnASharedNodeIsUnchanged(t *testing.T) {
	st, fact, root := setup(t)
	v := New(st, &separateNodeExec{&stubExec{body: `{"verdict":"pass","notes":"复现了"}`}}, root)
	v.NodeFor = func(model.Fact) string { return "local" }
	review, err := v.Run(context.Background(), fact.ID)
	if err != nil {
		t.Fatalf("shared node review: %v", err)
	}
	if review.Verdict != "pass" {
		t.Fatalf("review = %+v", review)
	}
}
