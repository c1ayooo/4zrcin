package api

// The account chain's seat on the two provider-failure paths is a promise: a
// handled failure never replays the run — not even when the harness had already
// streamed output before the gateway rejected it — and the run keeps the chain's
// warning instead of a project pause. These tests pin that promise on both
// paths: the executor settle hook (AfterProviderFailure) and the commander
// round. The no-chain commander branch is pinned alongside it: warn and pause,
// the behaviour the chain replaces.

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/project"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// chainCapture records what one RouteFailure hook saw. The settle hook fires on
// its own goroutine, so the hook takes the lock and readers take it too.
type chainCapture struct {
	mu    sync.Mutex
	keyID string
	class string
	msg   string
	calls int
}

func (c *chainCapture) hook() func(keyID, class, msg string) (bool, string) {
	return func(keyID, class, msg string) (bool, string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.keyID, c.class, c.msg = keyID, class, msg
		c.calls++
		return true, ""
	}
}

func (c *chainCapture) snapshot() (keyID, class, msg string, calls int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.keyID, c.class, c.msg, c.calls
}

// chainGatewayExec fails on the first call with a gateway rejection.
type chainGatewayExec struct{ calls atomic.Int32 }

func (e *chainGatewayExec) Name() string { return "chain-gateway" }

func (e *chainGatewayExec) Run(context.Context, executor.Request, func(executor.Event)) (executor.Result, error) {
	e.calls.Add(1)
	return executor.Result{ExitCode: 1, IsError: true, Output: "API error (401): invalid_api_key", StopReason: "error"}, nil
}

// streamedGatewayExec delivers a partial assistant message before the same
// rejection: the harness had observable output when the gateway said no.
type streamedGatewayExec struct{ calls atomic.Int32 }

func (e *streamedGatewayExec) Name() string { return "chain-gateway-streamed" }

func (e *streamedGatewayExec) Run(_ context.Context, _ executor.Request, emit func(executor.Event)) (executor.Result, error) {
	if e.calls.Add(1) == 1 {
		emit(executor.Event{Kind: executor.KindMessageDelta, Role: "assistant", Text: "侦察进行到一半，先交付这段进度"})
		return executor.Result{ExitCode: 1, IsError: true, Output: "API error (401): invalid_api_key", StopReason: "error"}, nil
	}
	return executor.Result{StopReason: "completed"}, nil
}

// runChainWarning returns the run's chain warning, or "" when it has none.
func runChainWarning(t *testing.T, st *store.Store, runID, needle string) string {
	t.Helper()
	run, ok := st.GetRun(runID)
	if !ok {
		return ""
	}
	for _, w := range run.Warnings {
		if strings.Contains(w, needle) {
			return w
		}
	}
	return ""
}

// assertFailedOnceWithoutReplay is the shared body: the run failed exactly
// once, the chain was offered it exactly once, and the project did not pause.
func assertFailedOnceWithoutReplay(t *testing.T, st *store.Store, paused func() bool, calls *atomic.Int32, runCount int) {
	t.Helper()
	if calls.Load() != 1 {
		t.Fatalf("executor ran %d times: a chain-handled failure must not replay", calls.Load())
	}
	if runCount != 1 {
		t.Fatalf("runs = %d: a chain-handled failure must not spawn a replay run", runCount)
	}
	if paused() {
		t.Fatal("chain-handled failure paused the project; only an exhausted chain does")
	}
	_ = st
}

func TestChainHandledGatewayFailureKeepsRunFailedWithoutReplay(t *testing.T) {
	f := newWorkerFixture(t)
	ex := &chainGatewayExec{}
	f.srv.Exec = ex
	f.srv.ModelSettings = func() (string, string, int) { return "openai", "gateway", 64000 }
	cap := &chainCapture{}
	f.srv.ProductState().RouteCurrentKey = func() string { return "a1" }
	f.srv.ProductState().RouteFailure = cap.hook()
	in, err := f.p.Store.CreateIntent(model.Intent{Title: "chain intent"})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := f.srv.startRun(in.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !f.srv.WaitIdle(3 * time.Second) {
		t.Fatal("failed gateway run did not settle")
	}
	waitFor(t, 3*time.Second, func() bool {
		return runChainWarning(t, f.p.Store, runID, "账号链已接管") != ""
	})
	run, ok := f.p.Store.GetRun(runID)
	if !ok || run.Status != model.RunFailed {
		t.Fatalf("chain-handled run = %+v, want failed", run)
	}
	assertFailedOnceWithoutReplay(t, f.p.Store, f.srv.paused.Load, &ex.calls, len(f.p.Store.Runs()))
	keyID, class, msg, calls := cap.snapshot()
	if calls != 1 {
		t.Fatalf("RouteFailure was called %d times, want once", calls)
	}
	if keyID != "a1" {
		t.Fatalf("frozen key = %q, want the dispatch-time a1", keyID)
	}
	if class != "auth" {
		t.Fatalf("class = %q, want auth", class)
	}
	if !strings.Contains(msg, "401") {
		t.Fatalf("classified message lost the rejection text: %q", msg)
	}
}

func TestChainHandledFailureAfterStreamedOutputIsNotReplayed(t *testing.T) {
	f := newWorkerFixture(t)
	ex := &streamedGatewayExec{}
	f.srv.Exec = ex
	f.srv.ModelSettings = func() (string, string, int) { return "openai", "gateway", 64000 }
	cap := &chainCapture{}
	f.srv.ProductState().RouteCurrentKey = func() string { return "a1" }
	f.srv.ProductState().RouteFailure = cap.hook()
	in, err := f.p.Store.CreateIntent(model.Intent{Title: "streamed chain intent"})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := f.srv.startRun(in.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !f.srv.WaitIdle(3 * time.Second) {
		t.Fatal("failed gateway run did not settle")
	}
	waitFor(t, 3*time.Second, func() bool {
		return runChainWarning(t, f.p.Store, runID, "保持失败不重放") != ""
	})
	run, ok := f.p.Store.GetRun(runID)
	if !ok || run.Status != model.RunFailed {
		t.Fatalf("chain-handled run = %+v, want failed", run)
	}
	// The streamed delta reached the journal before the rejection; the failure
	// must still go to the chain once and never come back for a second try.
	assertFailedOnceWithoutReplay(t, f.p.Store, f.srv.paused.Load, &ex.calls, len(f.p.Store.Runs()))
	if _, _, _, calls := cap.snapshot(); calls != 1 {
		t.Fatalf("RouteFailure was called %d times, want once", calls)
	}
}

// commanderGatewayExec fails every round with a gateway rejection, optionally
// after streaming a partial message the way the real harness does.
type commanderGatewayExec struct {
	calls  atomic.Int32
	stream func(emit func(executor.Event))
}

func (e *commanderGatewayExec) Name() string { return "commander-gateway" }

func (e *commanderGatewayExec) Run(ctx context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	e.calls.Add(1)
	_ = ctx
	_ = req
	if e.stream != nil {
		e.stream(emit)
	}
	return executor.Result{ExitCode: 1, IsError: true, StopReason: "error", Output: "API error (401): invalid_api_key"}, nil
}

func newCommanderGatewayServer(t *testing.T, ex *commanderGatewayExec) (*Server, *store.Store) {
	t.Helper()
	root := t.TempDir()
	projectDir := filepath.Join(root, "project")
	st, err := store.Open(filepath.Join(projectDir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, ex, projectDir, filepath.Join(projectDir, "cases"))
	s.Project = &project.Project{Dir: projectDir, Manifest: project.Manifest{ID: "default"}}
	s.APIBase = "http://127.0.0.1:9000"
	t.Cleanup(func() { teardownRuns(t, s) })
	return s, st
}

func TestCommanderRoundGatewayFailureGoesToChainWithoutReplay(t *testing.T) {
	ex := &commanderGatewayExec{}
	s, st := newCommanderGatewayServer(t, ex)
	cap := &chainCapture{}
	s.ProductState().RouteCurrentKey = func() string { return "a1" }
	s.ProductState().RouteFailure = cap.hook()
	_, _, err := s.StartCommander(context.Background(), withBoardAnchor("## 本轮\nboard"), false)
	if err == nil {
		t.Fatal("a gateway-rejected round must return its error")
	}
	// The round settles synchronously: the provider branch ran before
	// StartCommander returned, so no polling is needed here.
	runs := st.Runs()
	if len(runs) != 1 || runs[0].Status != model.RunFailed {
		t.Fatalf("commander runs = %+v, want one failed round", runs)
	}
	if runChainWarning(t, st, runs[0].ID, "账号链已接管") == "" {
		t.Fatalf("chain warning missing: %+v", runs[0].Warnings)
	}
	assertFailedOnceWithoutReplay(t, st, s.paused.Load, &ex.calls, len(runs))
	keyID, class, _, calls := cap.snapshot()
	if calls != 1 || keyID != "a1" || class != "auth" {
		t.Fatalf("RouteFailure saw key=%q class=%q calls=%d", keyID, class, calls)
	}
}

func TestCommanderRoundGatewayFailurePausesWithoutChain(t *testing.T) {
	ex := &commanderGatewayExec{}
	s, st := newCommanderGatewayServer(t, ex)
	if _, _, err := s.StartCommander(context.Background(), withBoardAnchor("## 本轮\nboard"), false); err == nil {
		t.Fatal("a gateway-rejected round must return its error")
	}
	runs := st.Runs()
	if len(runs) != 1 || runs[0].Status != model.RunFailed {
		t.Fatalf("commander runs = %+v, want one failed round", runs)
	}
	if !s.paused.Load() {
		t.Fatal("without a chain, an auth rejection must pause the project")
	}
	if runChainWarning(t, st, runs[0].ID, "指挥官模型凭据不可用") == "" {
		t.Fatalf("operator warning missing: %+v", runs[0].Warnings)
	}
	if ex.calls.Load() != 1 {
		t.Fatalf("executor ran %d times", ex.calls.Load())
	}
}
