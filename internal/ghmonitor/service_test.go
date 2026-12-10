package ghmonitor

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4znotify/notify"
	"github.com/c1ayooo/4zops/github"
)

type fakeNotifier struct {
	snapshots []notify.Snapshot
}

func (f *fakeNotifier) EmitSnapshot(s notify.Snapshot) {
	f.snapshots = append(f.snapshots, s)
}

func TestRebuildBaselineClearsOnlyTheTarget(t *testing.T) {
	s := storeFixture(t)
	if _, err := s.AddQuery(validQuery("q1")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddQuery(validQuery("q2")); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	s.stateMu.Lock()
	s.state.Queries["q1"] = github.QueryState{Baseline: true, LastError: "boom", Seen: map[string]time.Time{"keep": now}}
	s.state.Queries["q2"] = github.QueryState{Baseline: true, LastError: "bad", Seen: map[string]time.Time{}}
	if err := s.state.Save(statePath(s.dataDir)); err != nil {
		s.stateMu.Unlock()
		t.Fatal(err)
	}
	s.stateMu.Unlock()

	if err := s.RebuildBaseline("q1"); err != nil {
		t.Fatal(err)
	}
	s.stateMu.Lock()
	q1, q2 := s.state.Queries["q1"], s.state.Queries["q2"]
	s.stateMu.Unlock()
	if q1.Baseline || q1.LastError != "" {
		t.Fatalf("q1 baseline not reset: %+v", q1)
	}
	if _, ok := q1.Seen["keep"]; !ok {
		t.Fatal("baseline reset must not erase already-seen keys")
	}
	if !q2.Baseline || q2.LastError == "" {
		t.Fatalf("q2 should be untouched: %+v", q2)
	}
	if err := s.RebuildBaseline("missing"); !errors.Is(err, ErrQueryNotFound) {
		t.Fatalf("unknown query error = %v", err)
	}
	if err := s.RebuildBaseline(""); err != nil {
		t.Fatal(err)
	}
	s.stateMu.Lock()
	q2 = s.state.Queries["q2"]
	s.stateMu.Unlock()
	if q2.Baseline || q2.LastError != "" {
		t.Fatalf("reset-all missed q2: %+v", q2)
	}
}

func TestNotifyOnlyNewSubscribedFindings(t *testing.T) {
	fake := &fakeNotifier{}
	root := t.TempDir()
	s, err := New(root, Options{Notifier: fake})
	if err != nil {
		t.Fatal(err)
	}
	f := github.Finding{
		ID: "f1", QueryID: "q1", Category: github.CategoryCredential, RuleName: "GitHub Token",
		Severity: "high", Repo: "org/one", Path: "a.yml", SHA: "abc", URL: "https://example.test",
		Secret: "raw-value", Context: strings.Repeat("x", 600), Line: 7, Status: github.StatusNew,
	}
	q := github.Query{ID: "q1", Notify: true}
	s.notifyFinding(f, q)
	if len(fake.snapshots) != 1 {
		t.Fatalf("snapshots = %d, want 1", len(fake.snapshots))
	}
	got := fake.snapshots[0]
	if got.Kind != notify.EventGitHubFinding || got.RefID != "f1" || got.ProjectID != "" ||
		got.Title != "org/one · a.yml" || got.Severity != "high" {
		t.Fatalf("unexpected snapshot: %+v", got)
	}
	wantKeys := []string{"category", "rule", "severity", "repo", "path", "commit", "url", "snippet", "secret", "audit"}
	if len(got.Details) != len(wantKeys) {
		t.Fatalf("details len = %d", len(got.Details))
	}
	for i, key := range wantKeys {
		if got.Details[i].Key != key {
			t.Fatalf("details[%d] = %s, want %s", i, got.Details[i].Key, key)
		}
	}
	if got.Details[8].Value != "raw-value" || got.Details[9].Value != "" {
		t.Fatalf("secret/audit detail wrong: %+v", got.Details[8:])
	}
	if len(got.Details[7].Value) != snippetCap {
		t.Fatalf("snippet len = %d, want %d", len(got.Details[7].Value), snippetCap)
	}

	baseline := f
	baseline.Status = github.StatusBaseline
	s.notifyFinding(baseline, q)
	s.notifyFinding(f, github.Query{ID: "q1", Notify: false})
	if len(fake.snapshots) != 1 {
		t.Fatalf("baseline or unsubscribed finding was pushed: %d", len(fake.snapshots))
	}
	s.notifier = nil
	s.notifyFinding(f, q) // nil notifier must be a no-op, not a panic
}

func TestDueAndSingleFlight(t *testing.T) {
	now := time.Now()
	if due(now.Add(-30*time.Second), time.Minute, now) {
		t.Fatal("a just-run pass must not be due")
	}
	if !due(now.Add(-2*time.Minute), time.Minute, now) || !due(time.Time{}, time.Minute, now) {
		t.Fatal("an overdue or never-run pass must be due")
	}
	if due(time.Time{}, 0, now) {
		t.Fatal("interval 0 disables the timer")
	}

	s := storeFixture(t)
	if !s.RunNow() {
		t.Fatal("first pass should start")
	}
	if s.RunNow() {
		t.Fatal("second pass must be refused while running")
	}
	if !s.Cancel() {
		t.Fatal("a live pass should be cancelable")
	}
	s.Wait()
	if s.Running() {
		t.Fatal("pass still running after Wait")
	}
}
