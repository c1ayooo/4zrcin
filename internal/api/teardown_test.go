package api

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/testutil"
)

// Teardown for every fixture that dispatches real run goroutines.
//
// A settled run is not a quiet run: dispatch's deferred teardown (the LogPath
// write-back, the journal close, startObservation) runs after the ledger
// already shows the terminal status, and startObservation launches a backfill
// consumer that opens runs/<run id>.jsonl and pages the host on a 2s cadence —
// bounded by a 15-minute idle window (no new reads) and a 6-hour hard cap. A
// test that ends on "the row says done" therefore leaves writers alive:
// t.TempDir's RemoveAll races the ledger writes ("directory not empty") and
// Windows refuses to unlink the run journal this process's consumer still
// holds open ("The process cannot access the file"). Both failures are
// teardown artifacts — the assertions themselves passed.
//
// teardownRuns is the one sequence fixtures register via t.Cleanup, in the
// order the writers go away:
//
//  1. cancel and settle every live run;
//  2. wait for the dispatch goroutines — the lifecycle registry entry is
//     removed by the goroutine's own defer, after its teardown has finished,
//     so an empty registry is the real completion signal (RunningIntentCount
//     drops at Finish, before any of that teardown runs; WaitIdle would also
//     wait on hand-built purpose-run rows that have no goroutine behind them);
//  3. cancel every registered observation consumer — registration happens in
//     launchObservation before the goroutine starts, so nothing launched can
//     be missing from the registry;
//  4. wait for the consumers to deregister — only their exit releases the
//     journal handle.
//
// The sequence is idempotent: a test that already settled everything through
// stopRunning (or a second fixture's cleanup) finds nothing to do.
func teardownRuns(t *testing.T, s *Server) {
	t.Helper()
	if s == nil || s.Store == nil || s.Lifecycle == nil {
		return
	}
	for _, r := range s.Store.Runs() {
		if r.Status == model.RunRunning {
			_ = s.CancelRun(r.ID)
		}
	}
	if !pollUntil(5*time.Second, s.Lifecycle.RegistryEmpty) {
		t.Errorf("dispatch goroutines still alive 5s after cancellation; the temp dir would race their writes")
	}
	s.obsMu.Lock()
	cancels := make([]context.CancelFunc, 0, len(s.observations))
	for _, cancel := range s.observations {
		cancels = append(cancels, cancel)
	}
	s.obsMu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	if !pollUntil(5*time.Second, func() bool {
		s.obsMu.Lock()
		defer s.obsMu.Unlock()
		return len(s.observations) == 0
	}) {
		t.Errorf("observation consumers still alive 5s after cancellation; the run journal stays open past the temp dir cleanup")
	}
}

// pollUntil reports whether cond became true within d. Unlike waitFor it
// never Fatals: teardownRuns also runs inside t.Cleanup, where FailNow would
// abort the remaining cleanups (t.TempDir's removal among them) instead of
// only failing the test.
func pollUntil(d time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return cond()
}

// TestTeardownRunsReleasesSettledRunWriters reproduces the failure that
// motivated the teardown, end to end: a run dispatched onto a reachable fake
// host settles into its backfill consumer, which holds runs/<run id>.jsonl
// open and pages on a 2s cadence (15-minute idle window, 6-hour cap) — on the
// pre-fix tree nothing canceled it, so t.TempDir's RemoveAll raced the ledger
// writes and Windows refused to unlink the journal the consumer in this
// process still held open. After teardownRuns the dispatch goroutines have
// exited, no consumer is registered, and removing the journal file succeeds —
// the file-level proof that no writer survives the cleanup.
func TestTeardownRunsReleasesSettledRunWriters(t *testing.T) {
	rpc := &nativeSessionRPC{resetAccepted: true}
	srv := testutil.NewServer(t, rpc.handler(t))
	defer srv.Close()
	f := newNativeFixture(t, srv.URL)
	work := filepath.Join(f.server.CaseRoot, f.intent.ID)
	if err := os.MkdirAll(filepath.Join(work, ".zrcin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, ".zrcin", "aop-session.json"),
		[]byte(`{"url":"`+srv.URL+`","agent":"local","session":"sess-gone"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f.run, _ = f.server.Store.UpdateRun(f.run.ID, func(r *model.Run) {
		r.Status = model.RunFailed
		r.SessionID = "sess-gone"
	})
	if _, err := f.server.Store.UpdateIntent(f.intent.ID, func(i *model.Intent) {
		i.Status = model.StatusPending
		i.RunID = f.run.ID
		i.StoppedReason = "运行失败：sess-gone"
	}); err != nil {
		t.Fatal(err)
	}
	f.server.fallbackToFreshSession(f.run.ID, f.intent.ID)
	waitFor(t, 5*time.Second, func() bool { return len(f.exec.requests()) == 1 })
	live, _ := f.server.Store.GetIntent(f.intent.ID)
	newRunID := live.RunID

	teardownRuns(t, f.server)

	if !f.server.Lifecycle.RegistryEmpty() {
		t.Errorf("dispatch goroutines still alive after teardownRuns")
	}
	f.server.obsMu.Lock()
	n := len(f.server.observations)
	f.server.obsMu.Unlock()
	if n != 0 {
		t.Errorf("observation consumers still registered after teardownRuns: %d", n)
	}
	if err := os.Remove(filepath.Join(f.server.DataDir, "runs", newRunID+".jsonl")); err != nil {
		t.Fatalf("run journal still held after teardownRuns: %v", err)
	}
}
