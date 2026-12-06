package report

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// separateExec is a registry whose "lab" node declares the case directory not
// shared. The report reads the ledger snapshot and copies evidence originals
// out of the case directory, so writing it on such a node would produce a
// deliverable without proofs.
type separateExec struct{}

func (separateExec) Name() string { return "nodes" }

func (separateExec) Run(context.Context, executor.Request, func(executor.Event)) (executor.Result, error) {
	return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
}

func (separateExec) Nodes() []executor.NodeInfo {
	falsy := false
	return []executor.NodeInfo{
		{ID: "local", Transport: "aop", Default: true},
		{ID: "lab", Transport: "aop", SharedCase: &falsy},
	}
}

func (separateExec) ResolveNode(requested string) string {
	if requested == "" {
		return "local"
	}
	return requested
}

// The refusal lands in prepareRun, before the run row exists: Start answers it
// synchronously and no fake success is recorded.
func TestReportRefusesANodeWithoutASharedCaseDirectory(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	g := &Generator{Store: st, CaseRoot: root, Exec: separateExec{}, NodeFor: func() string { return "lab" }}
	run, err := g.prepareRun()
	var separate *executor.SeparateCaseErr
	if !errors.As(err, &separate) || separate.Node != "lab" {
		t.Fatalf("prepareRun err = %v, want SeparateCaseErr naming lab", err)
	}
	if run.ID != "" {
		t.Fatalf("a refused report left a run row: %+v", run)
	}
	// The generator entry answers the same refusal — with a reportable fact on
	// disk so preflight passes and the node check is what stops the run.
	if err := os.MkdirAll(filepath.Join(root, "in_1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "in_1", "proof.html"), []byte("proof"), 0o644); err != nil {
		t.Fatal(err)
	}
	e, err := st.AddEvidence(model.Evidence{RunID: "r1", IntentID: "in_1", Name: "proof.html", URI: "in_1/proof.html", Digest: digestOf([]byte("proof"))})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "t", EvidenceIDs: []string{e.ID}}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Start(context.Background(), nil); !errors.As(err, &separate) {
		t.Fatalf("Start err = %v, want SeparateCaseErr", err)
	}
}

// The default node sharing the case directory keeps the old behavior: the run
// row is created and generation proceeds past node resolution.
func TestReportOnASharedNodeIsUnchanged(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	g := &Generator{Store: st, CaseRoot: root, Exec: separateExec{}}
	run, err := g.prepareRun()
	if err != nil {
		t.Fatalf("shared node report: %v", err)
	}
	if run.Node != "local" || run.Purpose != "report" {
		t.Fatalf("run = %+v", run)
	}
}
