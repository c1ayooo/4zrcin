package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/c1ayooo/4zcontrol/wafpolicy"
	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/model"
	"google.golang.org/protobuf/types/known/anypb"
)

// resolvedWAFProject is a paused-then-continued intent: a confirmed flow
// parked it, the operator clicked 继续, and the wake is about to dispatch.
func resolvedWAFProject(t *testing.T, cfg *wafpolicy.Config) (*wafFixture, model.Intent) {
	t.Helper()
	f := newWAFFixture(t, cfg)
	f.t = t
	f.adopt()
	f.s.wafWatchFlow(&model.Run{ID: f.runID, IntentID: f.intentID}, blockedFlow())
	in, ok := f.s.Store.GetIntent(f.intentID)
	if !ok || in.Wait == nil || in.Wait.Operator == nil {
		t.Fatal("fixture did not park the intent")
	}
	rec := call(t, f.s, "POST", "/api/intents/"+f.intentID+"/operator/complete",
		map[string]any{"request_id": in.Wait.Operator.ID, "response": "风险已解除", "resolution": "completed"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("operator/complete = %d %s", rec.Code, rec.Body.String())
	}
	in, _ = f.s.Store.GetIntent(f.intentID)
	return f, in
}

// The resumed turn paces its outbound: the dispatch of an intent whose WAF
// wait the operator just resolved carries the slowdown payload at the
// policy's interval, and the run records that it ran with it.
func TestDispatchOfResumedWafIntentCarriesSlowdown(t *testing.T) {
	f, in := resolvedWAFProject(t, &wafpolicy.Config{
		Version:         wafpolicy.ConfigVersion,
		BlockedStatuses: []int{403},
		SlowdownMS:      1500,
	})
	rec := &recordExec{}
	f.s.Exec = rec
	run, err := f.p.Store.AddRun(model.Run{IntentID: f.intentID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	// The wake claims the intent for its new run before dispatching.
	if _, err := f.p.Store.UpdateIntent(f.intentID, func(i *model.Intent) {
		i.Status = model.StatusRunning
		i.RunID = run.ID
	}); err != nil {
		t.Fatal(err)
	}
	f.s.dispatch(context.Background(), in, run.ID, "local", true, "继续", true)

	if !carriesURL(rec.Request().Extensions, aop.WafSlowdownExtensionURL) {
		t.Fatalf("resumed dispatch carried no slowdown payload: %v", rec.Request().Extensions)
	}
	got, ok := f.p.Store.GetRun(run.ID)
	if !ok || !got.WafSlowdown {
		t.Fatalf("run did not record the slowdown: %+v", got)
	}
}

// A plain dispatch — no WAF wait involved — never carries the payload, even
// with the interval configured.
func TestPlainDispatchCarriesNoSlowdown(t *testing.T) {
	f := newWAFFixture(t, &wafpolicy.Config{Version: wafpolicy.ConfigVersion, SlowdownMS: 1500})
	rec := &recordExec{}
	f.s.Exec = rec
	in, err := f.p.Store.CreateIntent(model.Intent{Title: "普通意图", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := f.p.Store.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	fresh, _ := f.p.Store.GetIntent(in.ID)
	f.s.dispatch(context.Background(), fresh, run.ID, "local", false, "开工", true)

	if carriesURL(rec.Request().Extensions, aop.WafSlowdownExtensionURL) {
		t.Fatal("plain dispatch carried a slowdown payload")
	}
	got, _ := f.p.Store.GetRun(run.ID)
	if got.WafSlowdown {
		t.Fatal("plain run recorded a slowdown")
	}
}

// A resolved WAF wait with no configured interval dispatches unpaced: the
// operator opted out by leaving the field empty.
func TestResumedDispatchWithoutIntervalCarriesNoSlowdown(t *testing.T) {
	f, in := resolvedWAFProject(t, &wafpolicy.Config{Version: wafpolicy.ConfigVersion, BlockedStatuses: []int{403}})
	rec := &recordExec{}
	f.s.Exec = rec
	run, err := f.p.Store.AddRun(model.Run{IntentID: f.intentID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	// The wake claims the intent for its new run before dispatching.
	if _, err := f.p.Store.UpdateIntent(f.intentID, func(i *model.Intent) {
		i.Status = model.StatusRunning
		i.RunID = run.ID
	}); err != nil {
		t.Fatal(err)
	}
	f.s.dispatch(context.Background(), in, run.ID, "local", true, "继续", true)
	if carriesURL(rec.Request().Extensions, aop.WafSlowdownExtensionURL) {
		t.Fatal("unpaced policy still carried a slowdown payload")
	}
}

func carriesURL(exts []*anypb.Any, url string) bool {
	for _, ext := range exts {
		if ext.GetTypeUrl() == url {
			return true
		}
	}
	return false
}
