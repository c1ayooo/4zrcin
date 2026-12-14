package api

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// capturedExec records the dispatch request the control plane builds. The
// evaluator trigger and its coverage are decided there: the executor's turn
// carries the whole brief as input, while the evaluator gets the intent's short
// goal and its acceptance criterion as separate structured fields.
type capturedExec struct {
	mu  sync.Mutex
	req executor.Request
}

func (e *capturedExec) Name() string { return "captured" }

func (e *capturedExec) Run(_ context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	e.mu.Lock()
	e.req = req
	e.mu.Unlock()
	emit(executor.Event{Kind: executor.KindTurnEnd, StopReason: "completed", OK: executor.BoolPtr(true)})
	return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
}

// A dispatched executor run is the evaluation trigger: it sends the intent's
// title as the control-plane goal and its acceptance criterion as the eval
// criterion, never folded into the executor's brief. The brief stays the turn
// input, so the evaluator judges the intent and the executor reads its task.
func TestDispatchSeparatesEvaluatorGoalFromExecutorBrief(t *testing.T) {
	s, p := newBindingServer(t)
	if err := p.SetNodeBinding([]string{"local"}, "local"); err != nil {
		t.Fatal(err)
	}
	s.LocalNode = "local"
	ex := &capturedExec{}
	s.Exec = ex
	in, err := p.Store.CreateIntent(model.Intent{
		Title:       "枚举门户的未授权入口",
		Description: "只做只读枚举，记下每个入口的响应码",
		Eval:        "列出可复现的未授权入口，并附上响应原文",
	})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, runID)

	ex.mu.Lock()
	req := ex.req
	ex.mu.Unlock()
	if req.Goal != in.Title {
		t.Fatalf("evaluator goal = %q, want the intent title %q", req.Goal, in.Title)
	}
	if req.Eval != in.Eval {
		t.Fatalf("eval criterion = %q, want %q", req.Eval, in.Eval)
	}
	// The criterion is coverage, not the brief: the executor still receives the
	// whole task, including the description the evaluator is not asked to judge.
	for _, want := range []string{in.Title, in.Description} {
		if !strings.Contains(req.Prompt, want) {
			t.Fatalf("executor brief does not carry %q:\n%s", want, req.Prompt)
		}
	}
	if strings.TrimSpace(req.Prompt) == strings.TrimSpace(req.Goal) {
		t.Fatal("the executor brief was collapsed into the evaluator goal")
	}
}
