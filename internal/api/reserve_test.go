package api

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// The in-process reservation is what keeps the scheduler, auto-resume and
// redispatch away from a direction an explicit retry/continue/handoff is
// preparing. These tests pin the contract: visible while held, gone after
// release, and skipped by every automatic path that used to read Hold.
func TestReservationLifecycle(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, &blockingExec{}, dir, filepath.Join(dir, "cases"))
	in, err := st.CreateIntent(model.Intent{Title: "预留中的方向"})
	if err != nil {
		t.Fatal(err)
	}
	if s.intentReserved(in.ID) {
		t.Fatal("nothing reserved the direction yet")
	}
	release := s.reserveIntent(in.ID)
	if !s.intentReserved(in.ID) {
		t.Fatal("reserveIntent did not hold the direction")
	}
	release()
	if s.intentReserved(in.ID) {
		t.Fatal("release left the reservation behind")
	}
	// A second reservation for the same direction is one entry: releasing once
	// clears it (the callers own their window; no counting is needed).
	r1 := s.reserveIntent(in.ID)
	r2 := s.reserveIntent(in.ID)
	r1()
	if !s.intentReserved(in.ID) {
		t.Fatal("the second reservation disappeared with the first release")
	}
	r2()
	if s.intentReserved(in.ID) {
		t.Fatal("the second release left the reservation behind")
	}
	// Shutdown and delete seal admission separately; neither may leave a stale
	// preparation hiding a direction from the sweeps.
	s.reserveIntent(in.ID)
	s.BeginShutdown()
	if s.intentReserved(in.ID) {
		t.Fatal("BeginShutdown left a reservation behind")
	}
	s.reserveIntent(in.ID)
	s.SetDeleting(true)
	if s.intentReserved(in.ID) {
		t.Fatal("SetDeleting left a reservation behind")
	}
}

// A reserved direction is invisible to the scheduler: the pump must not start
// it, whether it sits as pause-interrupted work or as a satisfied wait waiting
// to wake.
func TestPumpSkipsAReservedDirection(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, &blockingExec{}, dir, filepath.Join(dir, "cases"))
	// The wake dispatch opens a run log; Windows cannot remove the temp dir
	// while the handle is open, so settle everything before cleanup.
	t.Cleanup(func() {
		s.BeginShutdown()
		s.WaitIdle(5 * time.Second)
		time.Sleep(150 * time.Millisecond)
	})
	queued, err := st.CreateIntent(model.Intent{Title: "排队中的方向"})
	if err != nil {
		t.Fatal(err)
	}
	pauseRun, err := st.AddRun(model.Run{IntentID: queued.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateRun(pauseRun.ID, func(r *model.Run) {
		r.Status = model.RunCanceled
		r.CancelCause = model.CancelCausePause
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(queued.ID, func(i *model.Intent) { i.RunID = pauseRun.ID }); err != nil {
		t.Fatal(err)
	}
	release := s.reserveIntent(queued.ID)
	s.pump()
	time.Sleep(150 * time.Millisecond)
	if runs := st.Runs(); len(runs) != 1 {
		t.Fatalf("the pump dispatched a reserved direction: %d runs", len(runs))
	}
	release()
	s.pump()
	waitFor(t, 5*time.Second, func() bool {
		got, ok := st.GetIntent(queued.ID)
		return ok && got.Status == model.StatusRunning
	})

	// The wake half: a waiting direction whose condition is satisfied wakes
	// only when nothing reserves it.
	waked, err := st.CreateIntent(model.Intent{Title: "等唤醒的方向"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(waked.ID, func(i *model.Intent) {
		i.Status = model.StatusWaiting
		i.Wait = &model.Wait{Actions: []string{"action-x"}, WakePending: true}
	}); err != nil {
		t.Fatal(err)
	}
	before := len(st.Runs())
	release = s.reserveIntent(waked.ID)
	s.pump()
	time.Sleep(150 * time.Millisecond)
	if runs := len(st.Runs()); runs != before {
		t.Fatalf("the pump woke a reserved direction: %d -> %d runs", before, runs)
	}
	release()
	s.pump()
	waitFor(t, 5*time.Second, func() bool {
		got, ok := st.GetIntent(waked.ID)
		return ok && got.Status == model.StatusRunning
	})
}

// Auto-resume and redispatch read the reservation too: a direction an explicit
// request is preparing must not be restarted under it.
func TestAutomaticPathsSkipAReservedDirection(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, &blockingExec{}, dir, filepath.Join(dir, "cases"))
	in, err := st.CreateIntent(model.Intent{Title: "传输失败的方向"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) {
		i.RunID = run.ID
		i.StoppedReason = "运行失败：传输"
	}); err != nil {
		t.Fatal(err)
	}
	// An unclassified interruption is what the redispatch budget counts.
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		r.Status = model.RunCanceled
		ended := time.Now()
		r.EndedAt = &ended
	}); err != nil {
		t.Fatal(err)
	}
	resetAutoResumeBudget(in.ID)
	t.Cleanup(func() { resetAutoResumeBudget(in.ID) })

	release := s.reserveIntent(in.ID)
	s.autoResumeAfterFailure(run.ID, in.ID, model.RunFailed, executor.Result{FailureClass: aop.FailureTransport})
	if autoResumeUsed(in.ID) != 0 {
		t.Fatal("auto-resume charged a reserved direction")
	}
	s.redispatchInterrupted()
	time.Sleep(150 * time.Millisecond)
	if runs := st.Runs(); len(runs) != 1 {
		t.Fatalf("an automatic path restarted a reserved direction: %d runs", len(runs))
	}
	release()
}
