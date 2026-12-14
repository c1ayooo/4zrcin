package api

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
)

type reliabilityLateOverflowExec struct{ calls atomic.Int32 }

func (e *reliabilityLateOverflowExec) Name() string { return "audit-late-overflow" }
func (e *reliabilityLateOverflowExec) Run(_ context.Context, _ executor.Request, emit func(executor.Event)) (executor.Result, error) {
	if e.calls.Add(1) == 1 {
		emit(executor.Event{Kind: executor.KindToolCall, Tool: "fixture_external_operation", Text: "an operation was issued"})
		emit(executor.Event{Kind: executor.KindToolResult, Tool: "fixture_external_operation", Text: "operation outcome unknown"})
		return executor.Result{ExitCode: 1, IsError: true, StopReason: "error", Output: "context_window_exhausted after tool output"}, nil
	}
	return executor.Result{StopReason: "completed"}, nil
}
func TestReliabilityLateContextFailureMustNotReplayWholeIntent(t *testing.T) {
	ex := &reliabilityLateOverflowExec{}
	s, st, _ := newContextLimitServer(t, ex)
	in, err := st.CreateIntent(model.Intent{Title: "fixture", Description: "an operation may already have happened"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.StartRun(in.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		f, _ := st.GetIntent(in.ID)
		return f.Status == model.StatusDone || f.Status == model.StatusPending
	})
	time.Sleep(250 * time.Millisecond)
	if ex.calls.Load() > 1 {
		t.Fatalf("automatically replayed whole intent %d times after a tool operation with unknown effects", ex.calls.Load())
	}
}

type reliabilityFinishOnlyExec struct{}

func (reliabilityFinishOnlyExec) Name() string { return "audit-finish" }
func (reliabilityFinishOnlyExec) Run(context.Context, executor.Request, func(executor.Event)) (executor.Result, error) {
	return executor.Result{StopReason: "completed"}, nil
}
func TestReliabilityChildWaitMustNotBeLabeledHumanWait(t *testing.T) {
	s, st, _ := newContextLimitServer(t, reliabilityFinishOnlyExec{})
	in, _ := st.CreateIntent(model.Intent{Title: "parent"})
	_, err := st.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusWaiting
		i.Wait = &model.Wait{Actions: []string{"child"}}
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.projectState(); got.Kind == pauseKindWaitingHuman {
		t.Fatalf("child-only wait incorrectly asks for a human: %+v", got)
	}
}
