package report

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/board"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// A single-finding auto run reports that finding alone: the writer's snapshot
// holds one conclusion and the prompt asks for one, the run registers through
// TrackAuto, the written report reaches OnAutoReady with the fact id, and the
// ledger keeps the conclusion the report left out. Its precheck reads the same
// scope — the other finding's evidence file is absent, and the whole report is
// refused for it while the single-finding report is not. The manual run that
// follows, once the file exists, sees both findings again and publishes nothing.
func TestStartAutoScopesTheReportToOneFinding(t *testing.T) {
	st, caseRoot, fact, ev := reportRunFixture(t)
	ev2, err := st.AddEvidence(model.Evidence{IntentID: "in_1", URI: "in_1/other.txt", Name: "other.txt", Digest: digestOf([]byte("other"))})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "报告之外的另一条", EvidenceIDs: []string{ev2.ID},
	}); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 2)
	published := []string{}
	// Staleness compares the report's source digest with the whole project's,
	// so a single-finding report must carry the digest of the whole frozen
	// ledger, not of the finding alone.
	wantDigest := board.ContentDigest(board.BuildFromDB(st.Snapshot(), 20))
	gotDigest := ""
	track, trackAuto := 0, 0
	evidenceRel := EvidenceDir + "/" + ev.ID + "-proof.txt"
	calls := 0
	ex := &hookExec{run: func(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
		calls++
		raw, err := os.ReadFile(filepath.Join(req.WorkDir, Snapshot))
		if err != nil {
			return executor.Result{ExitCode: 1}, err
		}
		var snap snapshot
		if err := json.Unmarshal(raw, &snap); err != nil {
			return executor.Result{ExitCode: 1}, err
		}
		want := 2 // the manual run: every reportable conclusion
		if calls == 1 {
			want = 1 // the auto run: only the finding it was started for
		}
		if len(snap.Facts) != want {
			return executor.Result{ExitCode: 1}, fmt.Errorf("call %d: snapshot holds %d conclusions, want %d", calls, len(snap.Facts), want)
		}
		if calls == 1 && (snap.Facts[0].ID != fact.ID || !strings.HasSuffix(req.Prompt, BuildPrompt(1, ""))) {
			return executor.Result{ExitCode: 1}, fmt.Errorf("auto run is not about %s alone: %s / prompt tail %q", fact.ID, snap.Facts[0].ID, req.Prompt[len(req.Prompt)-80:])
		}
		writeCompleteReport(t, req.WorkDir, fact.ID, evidenceRel)
		return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
	}}
	g := &Generator{
		Store: st, Exec: ex, CaseRoot: caseRoot,
		Track: func(string, context.CancelFunc) func() string {
			track++
			return func() string { return "" }
		},
		TrackAuto: func(string, context.CancelFunc) func() string {
			trackAuto++
			return func() string { return "" }
		},
		OnAutoReady: func(meta Meta, factID string) {
			published = append(published, factID)
			gotDigest = meta.SourceDigest
			done <- nil
		},
	}
	onError := func(err error) { done <- err }

	if _, err := g.StartAuto(context.Background(), fact.ID, onError); err != nil {
		t.Fatalf("StartAuto: %v", err)
	}
	waitDone(t, done)
	// The publisher is called while the reservation is still held; the markers
	// go with it.
	waitIdle(t, g)
	if len(published) != 1 || published[0] != fact.ID {
		t.Fatalf("published = %q, want the finding the run was started for", published)
	}
	if track != 0 || trackAuto != 1 {
		t.Fatalf("registration channel: Track used %d times, TrackAuto %d; an auto run must use TrackAuto alone", track, trackAuto)
	}
	if auto, factID := g.auto(); auto || factID != "" {
		t.Fatalf("the auto markers outlived their run (auto=%v fact=%q): the next manual run would publish", auto, factID)
	}
	if n := len(st.Snapshot().Facts); n != 2 {
		t.Fatalf("the ledger holds %d facts after the auto run, want 2: scoping must not reach the store", n)
	}
	if gotDigest != wantDigest {
		t.Fatalf("source digest = %s, want the whole ledger's %s: a single-finding report would read as stale from birth", gotDigest, wantDigest)
	}

	// The whole report is still answerable for the other finding's evidence:
	// until the file is back, the manual report is refused for it.
	if _, err := g.Start(context.Background(), onError); err == nil || !strings.Contains(err.Error(), "other.txt") {
		t.Fatalf("manual Start with a missing evidence file = %v, want the refusal naming it", err)
	}
	if err := os.WriteFile(filepath.Join(caseRoot, "in_1", "other.txt"), []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Start(context.Background(), onError); err != nil {
		t.Fatalf("manual Start: %v", err)
	}
	// A manual run has no publisher to signal through; wait for the generator.
	waitIdle(t, g)
	if track != 1 || len(published) != 1 {
		t.Fatalf("manual run: Track used %d times, published %q; it must take Track and publish nothing", track, published)
	}
}

// The generator holds one run at a time. StartAuto answers ErrBusy — the
// sentinel a trigger waits on — and never displaces the run that holds it.
func TestStartAutoIsRefusedWhileAnotherReportRuns(t *testing.T) {
	st, caseRoot, fact, ev := reportRunFixture(t)
	started, release := make(chan struct{}), make(chan struct{})
	ex := &hookExec{run: func(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
		close(started)
		<-release
		writeCompleteReport(t, req.WorkDir, fact.ID, EvidenceDir+"/"+ev.ID+"-proof.txt")
		return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
	}}
	g := &Generator{Store: st, Exec: ex, CaseRoot: caseRoot}
	if _, err := g.Start(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	<-started
	if _, err := g.StartAuto(context.Background(), fact.ID, nil); !errors.Is(err, ErrBusy) {
		t.Fatalf("StartAuto on a busy generator = %v, want ErrBusy", err)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for g.Busy() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if g.Busy() {
		t.Fatal("the generator was not released")
	}
}

func waitIdle(t *testing.T, g *Generator) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for g.Busy() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if g.Busy() {
		t.Fatal("the report run did not finish")
	}
}

func waitDone(t *testing.T, done chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the report run did not finish")
	}
}

// An evaluation run (the report-eval command's trigger) registers the way an
// auto run does and never publishes: its samples are synthetic, so the written
// report stays on disk instead of reaching a real channel. The run reports the
// whole engagement, and its markers go with it like an auto run's.
func TestStartEvalReportRegistersLikeAutoAndNeverPublishes(t *testing.T) {
	st, caseRoot, fact, ev := reportRunFixture(t)
	published := 0
	track, trackAuto := 0, 0
	ex := &hookExec{run: func(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
		writeCompleteReport(t, req.WorkDir, fact.ID, EvidenceDir+"/"+ev.ID+"-proof.txt")
		return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
	}}
	g := &Generator{
		Store: st, Exec: ex, CaseRoot: caseRoot,
		Track: func(string, context.CancelFunc) func() string {
			track++
			return func() string { return "" }
		},
		TrackAuto: func(string, context.CancelFunc) func() string {
			trackAuto++
			return func() string { return "" }
		},
		OnAutoReady: func(Meta, string) { published++ },
	}
	if _, err := g.StartEvalReport(context.Background(), "", nil); err != nil {
		t.Fatalf("StartEvalReport: %v", err)
	}
	waitIdle(t, g)
	if published != 0 {
		t.Fatalf("the publisher ran %d time(s): an evaluation run must never reach a real channel", published)
	}
	if track != 0 || trackAuto != 1 {
		t.Fatalf("registration channel: Track used %d times, TrackAuto %d; an evaluation run must use TrackAuto alone", track, trackAuto)
	}
	if auto, factID := g.auto(); auto || factID != "" {
		t.Fatalf("the auto markers outlived the evaluation run (auto=%v fact=%q)", auto, factID)
	}
	if reports := List(caseRoot); len(reports) != 1 {
		t.Fatalf("reports on disk = %d, want the one the evaluation run wrote", len(reports))
	}
}
