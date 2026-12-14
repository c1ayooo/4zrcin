package api

import (
	"net/http"
	"testing"
	"time"

	"github.com/c1ayooo/4zcontrol/wafpolicy"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// parkedWAFIntent is an intent a confirmed flow stopped: its WAF wait is
// registered and its run canceled with the waf cause.
func parkedWAFIntent(t *testing.T, cfg *wafpolicy.Config) *wafFixture {
	t.Helper()
	f := newWAFFixture(t, cfg)
	f.adopt()
	f.s.wafWatchFlow(f.blockedRun(), blockedFlow())
	in, ok := f.s.Store.GetIntent(f.intentID)
	if !ok || in.Wait == nil || in.Wait.Operator == nil {
		t.Fatal("fixture did not park the intent")
	}
	return f
}

// arm points the dispatcher at a recording executor on the local node.
func (f *wafFixture) arm(t *testing.T) *recordExec {
	t.Helper()
	rec := &recordExec{}
	f.s.Exec = rec
	if err := f.p.SetNodeBinding([]string{"local"}, "local"); err != nil {
		t.Fatal(err)
	}
	f.s.LocalNode = "local"
	return rec
}

// continueAndWait is the operator's 继续 followed by the real wake: the receipt
// resolves the wait, the scheduler settles it and dispatches the intent's next
// run. The receipt pumps asynchronously; the explicit pump here is the same
// scheduler under the same lock, so it returns once the wake has dispatched.
func (f *wafFixture) continueAndWait(t *testing.T) (executor.Request, model.Run) {
	t.Helper()
	rec := f.arm(t)
	in, _ := f.s.Store.GetIntent(f.intentID)
	receipt := call(t, f.s, http.MethodPost, "/api/intents/"+f.intentID+"/operator/complete",
		map[string]any{"request_id": in.Wait.Operator.ID, "response": "风险已解除", "resolution": "completed"})
	if receipt.Code != http.StatusAccepted {
		t.Fatalf("operator/complete = %d %s", receipt.Code, receipt.Body.String())
	}
	f.s.pump()
	deadline := time.Now().Add(5 * time.Second)
	for {
		for _, run := range f.p.Store.Runs() {
			if run.ID != f.runID && run.IntentID == f.intentID {
				waitRun(t, f.p, run.ID)
				// Re-read: the snapshot above was taken while the run was live.
				run, _ = f.p.Store.GetRun(run.ID)
				return rec.Request(), run
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the continue receipt did not wake the intent")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// The resumed turn paces its outbound: the wake an operator's 继续 produced
// asks the node for the policy's interval, and the run records that it ran
// with it.
func TestContinuedWafIntentDispatchesPaced(t *testing.T) {
	f := parkedWAFIntent(t, &wafpolicy.Config{
		Version: wafpolicy.ConfigVersion, BlockedStatuses: []int{403}, SlowdownMS: 1500,
	})
	request, run := f.continueAndWait(t)
	if request.WafSlowdownMS != 1500 {
		t.Fatalf("continued dispatch asked for %d ms, want the policy's 1500", request.WafSlowdownMS)
	}
	if !run.WafSlowdown {
		t.Fatalf("run did not record the slowdown: %+v", run)
	}
}

// A plain dispatch — no WAF wait involved — never asks for pacing, even with
// the interval configured.
func TestPlainIntentIsNeverPaced(t *testing.T) {
	f := newWAFFixture(t, &wafpolicy.Config{Version: wafpolicy.ConfigVersion, SlowdownMS: 1500})
	in, err := f.p.Store.CreateIntent(model.Intent{Title: "普通意图", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	rec := f.arm(t)
	runID, err := f.s.StartRun(in.ID)
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	waitRun(t, f.p, runID)
	run, _ := f.p.Store.GetRun(runID)
	if request := rec.Request(); request.WafSlowdownMS != 0 || run.WafSlowdown {
		t.Fatalf("plain dispatch asked for %d ms (run flag %t)", request.WafSlowdownMS, run.WafSlowdown)
	}
}

// A continued WAF intent with no configured interval dispatches unpaced: the
// operator left the field empty, and the shell presets no number.
func TestContinuedWafIntentWithoutIntervalIsUnpaced(t *testing.T) {
	f := parkedWAFIntent(t, blockedOnly())
	request, run := f.continueAndWait(t)
	if request.WafSlowdownMS != 0 || run.WafSlowdown {
		t.Fatalf("unpaced policy still asked for %d ms (run flag %t)", request.WafSlowdownMS, run.WafSlowdown)
	}
}
