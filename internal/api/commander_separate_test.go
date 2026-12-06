package api

import (
	"context"
	"errors"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/executor"
)

// separateLocalExec is the binding fixture's registry with the local node
// declaring the case directory not shared. The commander's round reads the
// project through the control-plane API but keeps its session workspace in the
// case directory; on such a node the round would work in an empty directory.
type separateLocalExec struct {
	nodeExec
}

func (separateLocalExec) Nodes() []executor.NodeInfo {
	falsy := false
	return []executor.NodeInfo{
		{ID: "local", Transport: "aop", Endpoint: "http://127.0.0.1:18766", Default: true, SharedCase: &falsy},
		{ID: "lab", Transport: "aop", Endpoint: "http://10.0.0.7:18766"},
	}
}

// The refusal is StartCommander's answer, before any run row exists: the
// decision log records it as the round's failure reason.
func TestCommanderRefusesANodeWithoutASharedCaseDirectory(t *testing.T) {
	s, p := newBindingServer(t)
	s.Exec = separateLocalExec{}
	s.Ctx = context.Background()

	_, _, err := s.StartCommander(context.Background(), "跑一轮", false)
	var separate *executor.SeparateCaseErr
	if !errors.As(err, &separate) || separate.Node != "local" {
		t.Fatalf("StartCommander err = %v, want SeparateCaseErr naming local", err)
	}
	for _, r := range p.Store.Snapshot().Runs {
		if r.Purpose == "commander" {
			t.Fatalf("a refused round left a run row behind: %+v", r)
		}
	}
}
