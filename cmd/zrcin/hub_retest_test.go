package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/verifier"
)

// retestTurnStub writes a concluded retest.json and nothing else.
type retestTurnStub struct{}

func (retestTurnStub) Name() string { return "retest-turn-stub" }

func (retestTurnStub) Run(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
	if err := os.WriteFile(filepath.Join(req.WorkDir, verifier.RetestVerdictPath),
		[]byte(`{"status":"reproduced","note":"仍可复现"}`), 0o644); err != nil {
		return executor.Result{ExitCode: 1}, err
	}
	return executor.Result{ExitCode: 0}, nil
}

// 4z product file. The two lines the hub adds for retests, read back through the
// runtime they build.

// A retest is registered like a report run and not like a review: the project
// pause sweeps it and refuses it at registration, while the review keeps its
// D137 exemption. Read off the verifier the hub built, so the assertion is
// about the wiring and not about a tracker named in the test.
func TestHubWiresRetestsAsPurposeRuns(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{NoDecider: true})
	p, err := mgr.Create("retest-wiring", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	k := h.attach(p)
	if k == nil {
		t.Fatal("attach returned no runtime")
	}
	t.Cleanup(k.cancel)
	vf := k.srv.Verifier
	if vf == nil {
		t.Fatal("attach built no verifier: the retest entry answers 503")
	}
	if vf.TrackRetest == nil || vf.Track == nil {
		t.Fatal("attach left a retest or review tracker unwired: that run could not be stopped")
	}

	var retestCanceled, reviewCanceled int
	releaseRetest := vf.TrackRetest("r_rt", func() { retestCanceled++ })
	releaseReview := vf.Track("r_rv", func() { reviewCanceled++ })
	defer releaseReview()
	if !k.srv.Lifecycle.RunActive("r_rt") || !k.srv.Lifecycle.RunActive("r_rv") {
		t.Fatal("both runs must be active before the pause")
	}
	k.srv.CancelProjectWorkWithCause(model.CancelCausePause, "项目暂停")
	if retestCanceled != 1 || reviewCanceled != 0 {
		t.Fatalf("retest canceled %d time(s), review %d: want the retest swept and the review untouched", retestCanceled, reviewCanceled)
	}
	if cause := releaseRetest(); cause != model.CancelCausePause {
		t.Fatalf("retest settle cause = %q, want %q (it is what the inconclusive note carries)", cause, model.CancelCausePause)
	}
	if cause := releaseReview(); cause != "" {
		t.Fatalf("review settle cause = %q, want nobody having stopped it", cause)
	}

	// A pause already in place refuses the next retest on registration.
	k.srv.SetPaused(true)
	defer k.srv.SetPaused(false)
	refused := 0
	releaseRefused := vf.TrackRetest("r_rt_paused", func() { refused++ })
	if refused != 1 {
		t.Fatalf("a retest registered on a paused project was canceled %d time(s), want 1", refused)
	}
	if cause := releaseRefused(); cause != model.CancelCausePause {
		t.Fatalf("refused retest settle cause = %q, want %q", cause, model.CancelCausePause)
	}
}

// Boot closes out a retest the previous process left in progress: the kernel's
// recovery converges the run row, then the ledger row concludes as inconclusive
// with a review record bound to that run. Without it the row stays in progress
// and the double-start check refuses every new retest of the fact.
func TestHubBootClosesRetestsLeftInProgress(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{NoDecider: true})
	p, err := mgr.Create("retest-boot", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	k := h.attach(p)
	if k == nil {
		t.Fatal("attach returned no runtime")
	}
	t.Cleanup(k.cancel)

	fact, err := p.Store.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "/admin 越权"})
	if err != nil {
		t.Fatal(err)
	}
	// What a killed control plane leaves behind: a running retest run and its
	// in-progress ledger row, with no goroutine owning either.
	run, err := p.Store.AddRun(model.Run{IntentID: fact.IntentID, Node: "local", Purpose: "retest"})
	if err != nil {
		t.Fatal(err)
	}
	row, err := p.Store.AddRetest(model.Retest{
		FactID: fact.ID, AssertionVersion: fact.ClaimVersion, Status: model.RetestInProgress, RunID: run.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	// The boot sequence, in the order attachState runs it.
	if _, err := k.srv.Recover(); err != nil {
		t.Fatal(err)
	}
	restoreRetests(k.srv, p.ID)

	rows := p.Store.Retests(fact.ID)
	if len(rows) != 1 || rows[0].ID != row.ID || rows[0].Status != model.RetestInconclusive || rows[0].RunID != run.ID {
		t.Fatalf("the leftover retest is still open: %+v", rows)
	}
	reviews := p.Store.Reviews(fact.ID)
	if len(reviews) != 1 || reviews[0].VerifierRun != run.ID || reviews[0].Verdict != "needs_evidence" {
		t.Fatalf("no record bound to the interrupted run: %+v", reviews)
	}
	if settled, ok := p.Store.GetRun(run.ID); !ok || settled.Status != model.RunCanceled {
		t.Fatalf("the run row was not converged by recovery: %+v ok=%v", settled, ok)
	}
	// The fact is retestable again: the admission no longer finds an open row.
	// The turn runs on a stub: this test is about the boot close-out, not the
	// harness. Wait for it to settle so cleanup does not race a live run.
	k.srv.Verifier.Exec = &retestTurnStub{}
	k.srv.Verifier.Admit = nil
	if err := k.srv.Verifier.StartRetest(t.Context(), fact.ID, nil); err != nil {
		t.Fatalf("a retest after the boot close-out = %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		rows := p.Store.Retests(fact.ID)
		if len(rows) == 2 && rows[0].Status != model.RetestInProgress {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the retest started after boot never settled: %+v", rows)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
