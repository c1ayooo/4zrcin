package api

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// handoffExec writes a facts.jsonl the way a real agent would and finishes.
type handoffExec struct {
	lines string
	file  string // optional real file to create inside the work dir
}

func (h *handoffExec) Name() string { return "handoff" }

func (h *handoffExec) Run(ctx context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	if h.file != "" {
		if err := os.WriteFile(filepath.Join(req.WorkDir, h.file), []byte("proof"), 0o644); err != nil {
			return executor.Result{ExitCode: -1}, err
		}
	}
	dir := filepath.Join(req.WorkDir, ".zrcin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return executor.Result{ExitCode: -1}, err
	}
	if err := os.WriteFile(filepath.Join(dir, "facts.jsonl"), []byte(h.lines), 0o644); err != nil {
		return executor.Result{ExitCode: -1}, err
	}
	return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
}

// stopRunServer lets the asynchronous settle/auto-pause writers finish before the
// temporary ledger is removed. The order matters: stop the server first, then
// close the store; a late write after Close would otherwise reload the ledger and
// recreate side files while t.TempDir walks the directory (Linux then reports
// "directory not empty").
func stopRunServer(t *testing.T, s *Server, st *store.Store) {
	t.Helper()
	t.Cleanup(func() {
		s.SetPaused(true)
		s.CancelAll()
		s.WaitIdle(3 * time.Second)
		_ = st.Close()
	})
}

// TestRunKeepsAFactWhoseOnlySourceIsAURL is the end-to-end version of the D44
// fix: dispatch → handoff → ledger, with no file anywhere.
func TestRunKeepsAFactWhoseOnlySourceIsAURL(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ex := &handoffExec{lines: `{"kind":"vuln","title":"只在线上","summary":"当时看得到","doc":"GET /admin","evidence":[{"url":"https://target/admin"}],"confidence":"observed"}` + "\n"}
	s := New(st, ex, dir, filepath.Join(dir, "cases"))
	stopRunServer(t, s, st)

	in, err := st.CreateIntent(model.Intent{Title: "查 /admin", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartRun(in.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := st.GetIntent(in.ID)
		return ok && got.Status == model.StatusDone
	})

	db := st.Snapshot()
	if len(db.Evidence) != 0 {
		t.Fatalf("a url must not become evidence: %+v", db.Evidence)
	}
	var found *model.Fact
	for i := range db.Facts {
		if db.Facts[i].Kind == "vuln" {
			found = &db.Facts[i]
		}
	}
	if found == nil {
		t.Fatalf("the fact was dropped: %+v", db.Facts)
	}
	if len(found.EvidenceIDs) != 0 {
		t.Fatalf("evidence ids = %v", found.EvidenceIDs)
	}
	want := model.Ref{Scheme: model.RefURL, Locator: "https://target/admin"}
	if len(found.Refs) != 1 || found.Refs[0] != want {
		t.Fatalf("refs = %+v, want [%+v]", found.Refs, want)
	}
}

// A file that exists is still evidence, and its origin is still recorded.
func TestRunKeepsEvidenceWhenTheFileIsThere(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	// The run settles asynchronously: a background settlement/auto-pause write can
	// still hold the SQLite connection when the test body returns. Stop the server
	// first, then close the ledger; closing first would let a late reload write
	// recreate side files while t.TempDir walks the directory. Without this, Linux
	// deterministically leaves ledger.json-journal behind and cleanup fails with
	// "directory not empty"; Windows only passes because its removal timing hides
	// the same race.
	ex := &handoffExec{
		file:  "admin-200.html",
		lines: `{"kind":"vuln","title":"文件在","evidence":[{"file":"admin-200.html","url":"https://target/admin"}]}` + "\n",
	}
	s := New(st, ex, dir, filepath.Join(dir, "cases"))
	stopRunServer(t, s, st)

	in, err := st.CreateIntent(model.Intent{Title: "查 /admin", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartRun(in.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, ok := st.GetIntent(in.ID)
		return ok && got.Status == model.StatusDone
	})

	db := st.Snapshot()
	var f *model.Fact
	for i := range db.Facts {
		if db.Facts[i].Kind == "vuln" {
			f = &db.Facts[i]
		}
	}
	if f == nil || len(f.EvidenceIDs) != 1 {
		t.Fatalf("fact = %+v evidence = %+v", f, db.Evidence)
	}
	if len(f.Refs) != 0 {
		t.Fatalf("a resolved file must not add refs: %+v", f.Refs)
	}
	e, ok := st.EvidenceByID(f.EvidenceIDs[0])
	if !ok || e.From != "url:https://target/admin" {
		t.Fatalf("evidence = %+v ok=%v", e, ok)
	}
}

// Review and retest runs carry the intent's ID (verifier.go, retest.go), so the
// handoff's "previous attempts" loop — keyed on IntentID alone — would list
// "verification done" or "retest inconclusive" as an earlier attempt of this
// direction. Support runs are invisible to commander and executor sessions
// (supportPurpose); handoff text is executor context, so it is filtered there too.
func TestHandoffAttemptsLeaveOutSupportRuns(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, &handoffExec{}, dir, filepath.Join(dir, "cases"))
	stopRunServer(t, s, st)

	in, err := st.CreateIntent(model.Intent{Title: "查 /admin", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	rows := []struct{ purpose, status, reason string }{
		{"", "stopped", "需要登录凭据"},
		{"verifier", "done", "已完成核验"},
		{"retest", "failed", "复测超时"},
	}
	for _, row := range rows {
		r, err := st.AddRun(model.Run{IntentID: in.ID, Purpose: row.purpose, Model: "m"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpdateRun(r.ID, func(r *model.Run) {
			r.Status, r.StopReason = row.status, row.reason
		}); err != nil {
			t.Fatal(err)
		}
	}

	h := s.buildHandoff(in, "")
	if len(h.Attempts) != 1 || h.Attempts[0] != "stopped/m: 需要登录凭据" {
		t.Fatalf("attempts = %#v, want only the intent run's stop reason", h.Attempts)
	}
	text := handoffSection(st.Snapshot(), in, h, handoffAuthorization{})
	if strings.Contains(text, "已完成核验") || strings.Contains(text, "复测超时") {
		t.Fatalf("handoff text carries a support run's stop reason:\n%s", text)
	}
}
