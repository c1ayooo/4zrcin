package api

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

func admissionServer(t *testing.T) (*Server, *blockingExec) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ex := &blockingExec{}
	s := New(st, ex, dir, filepath.Join(dir, "cases"))
	s.Timeout = 0
	t.Cleanup(func() { s.SetPaused(true); s.CancelAll(); s.WaitIdle(3 * time.Second) })
	return s, ex
}

func TestCustomPromptCannotBypassAdmission(t *testing.T) {
	for _, gate := range []string{"project", "instance"} {
		t.Run(gate, func(t *testing.T) {
			s, _ := admissionServer(t)
			switch gate {
			case "project":
				s.MaxRuns = 1
				_, _ = s.Store.AddRun(model.Run{IntentID: "busy"})
			case "instance":
				s.MaxWorkers = 1
				s.GlobalRunning = func() int { return 1 }

			}
			in, err := s.Store.CreateIntent(model.Intent{Title: "fresh"})
			if err != nil {
				t.Fatal(err)
			}
			before := len(s.Store.Runs())
			if _, err := s.startRunWith(in.ID, "custom fresh brief", "", false, true); err == nil {
				t.Fatal("custom prompt bypassed admission")
			}
			if len(s.Store.Runs()) != before {
				t.Fatal("refused dispatch created a run")
			}
		})
	}
}

func TestCrossProjectAdmissionReservesInstanceAndProfileCapacity(t *testing.T) {
	for _, gate := range []string{"instance"} {
		t.Run(gate, func(t *testing.T) {
			a, _ := admissionServer(t)
			b, _ := admissionServer(t)
			var admission sync.Mutex
			count := func() int { return a.RunningIntentCount() + b.RunningIntentCount() }
			for _, s := range []*Server{a, b} {
				s.InstanceDispatch = &admission
				s.MaxWorkers = 1
				s.GlobalRunning = count

			}
			ia, _ := a.Store.CreateIntent(model.Intent{Title: "a"})
			ib, _ := b.Store.CreateIntent(model.Intent{Title: "b"})
			start := make(chan struct{})
			done := make(chan error, 2)
			go func() { <-start; _, err := a.StartRun(ia.ID); done <- err }()
			go func() { <-start; _, err := b.StartRun(ib.ID); done <- err }()
			close(start)
			success := 0
			for range 2 {
				if err := <-done; err == nil {
					success++
				}
			}
			if success != 1 || count() != 1 {
				t.Fatalf("admitted=%d active=%d", success, count())
			}
		})
	}
}

func TestReadyOperatorReceiptSurvivesHandoffAndExplicitRun(t *testing.T) {
	for _, mode := range []string{"handoff", "run"} {
		for _, resolution := range []string{model.OperatorCompleted, model.OperatorUnavailable} {
			t.Run(mode+"/"+resolution, func(t *testing.T) {
				f := newParentFixture(t)
				ex := &blockingExec{}
				f.srv.Exec = ex
				t.Cleanup(func() { f.srv.SetPaused(true); f.srv.CancelAll(); f.srv.WaitIdle(3 * time.Second) })
				req, err := f.p.Store.RegisterOperatorWait(f.ident.IntentID, f.run.ID, model.OperatorWait{Request: "login"})
				if err != nil {
					t.Fatal(err)
				}
				reason := "operator-constraint-preserved"
				if err := f.p.Store.ResolveOperatorWait(f.ident.IntentID, req.ID, reason, resolution); err != nil {
					t.Fatal(err)
				}
				if _, err := f.p.Store.SettleIntentForRun(f.ident.IntentID, f.run.ID, model.RunDone); err != nil {
					t.Fatal(err)
				}
				_, _ = f.p.Store.UpdateRun(f.run.ID, func(r *model.Run) { r.Status = model.RunDone })
				if mode == "handoff" {
					_, h, _, err := f.srv.HandoffIntent(context.Background(), f.ident.IntentID, "", "new session", 0)
					if err != nil {
						t.Fatal(err)
					}
					if h.Wait == nil || h.Wait.Operator.Response != reason {
						t.Fatalf("snapshot=%+v", h)
					}
				} else if _, err := f.srv.StartRun(f.ident.IntentID); err != nil {
					t.Fatal(err)
				}
				waitFor(t, livenessWait, func() bool { return len(ex.requests()) == 1 })
				if !strings.Contains(ex.requests()[0].Prompt, reason) {
					t.Fatal("replacement prompt lost receipt")
				}
				in, _ := f.p.Store.GetIntent(f.ident.IntentID)
				if in.Wait != nil {
					t.Fatal("receipt was not consumed")
				}
			})
		}
	}
}

func TestAdmittedRunCanBeCanceledImmediately(t *testing.T) {
	s, _ := admissionServer(t)
	in, _ := s.Store.CreateIntent(model.Intent{Title: "cancel immediately"})
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CancelRun(runID); err != nil {
		t.Fatal(err)
	}
	if !s.WaitIdle(3 * time.Second) {
		t.Fatal("admitted run did not finish")
	}
	r, _ := s.Store.GetRun(runID)
	if r.Status != model.RunCanceled || r.CancelCause != model.CancelCauseOperator {
		t.Fatalf("canceled=%+v", r)
	}
}
