package api

import (
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// --max-workers is an instance cap: the hub supplies GlobalRunning, and a new
// dispatch is refused once that count reaches the cap. Purpose runs are not
// workers and never appear in that count (RunningIntentCount filters them), so
// every newly started intent run must pass this gate.
func TestInstanceMaxWorkersRejectsNewDispatch(t *testing.T) {
	s, p := newBindingServer(t)
	s.MaxWorkers = 2
	running := 2
	s.GlobalRunning = func() int { return running }
	in, err := p.Store.CreateIntent(model.Intent{Title: "容量测试", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartRun(in.ID); err == nil || !strings.Contains(err.Error(), "--max-workers") {
		t.Fatalf("cap reached started a run: %v", err)
	}
	// Below the cap a dispatch is accepted.
	running = 1
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, runID)
	// A 0 cap means uncapped: the hook is present but never consulted.
	s.MaxWorkers = 0
	s.GlobalRunning = func() int { return 99 }
	in2, err := p.Store.CreateIntent(model.Intent{Title: "容量测试2", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	runID2, err := s.StartRun(in2.ID)
	if err != nil {
		t.Fatalf("0 cap refused a run: %v", err)
	}
	waitRun(t, p, runID2)
}

// The runtime-settings overrides are read at admission time, not cached: a
// changed callback takes effect on the same server without a rebuild. A
// project's own max_runs still wins over the instance default.
func TestRuntimeConcurrencyOverridesAreLive(t *testing.T) {
	s, p := newBindingServer(t)
	s.MaxRuns = 3
	s.MaxWorkers = 5
	runs, workers := 1, 2
	s.InstanceMaxRuns = func() int { return runs }
	s.InstanceMaxWorkers = func() int { return workers }

	if got := s.maxRunsLimit(); got != 1 {
		t.Fatalf("maxRunsLimit = %d, want 1", got)
	}
	if got := s.maxWorkersLimit(); got != 2 {
		t.Fatalf("maxWorkersLimit = %d, want 2", got)
	}

	// Raise both live; the same server now reports the new caps.
	runs, workers = 0, 0
	if got := s.maxRunsLimit(); got != 0 {
		t.Fatalf("live maxRunsLimit = %d, want 0", got)
	}
	if got := s.maxWorkersLimit(); got != 0 {
		t.Fatalf("live maxWorkersLimit = %d, want 0", got)
	}

	// The project's own max_runs overrides the instance default.
	override := 2
	p.MaxRuns = &override
	if got := s.maxRunsLimit(); got != 2 {
		t.Fatalf("project override = %d, want 2", got)
	}
}
