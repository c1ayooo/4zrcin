package api

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/project"
	"github.com/c1ayooo/4zrcin/internal/report"
	"github.com/c1ayooo/4zrcin/internal/scope"
	"github.com/c1ayooo/4zrcin/internal/store"
	"github.com/c1ayooo/4zrcin/internal/verifier"
	"github.com/chainreactors/cyber/aop/payloads"
	"github.com/chainreactors/cyber/exts/4zfence/scoperules"
	"google.golang.org/protobuf/types/known/anypb"
)

// fenceExtsStub is the hub's FenceExtensions closure in miniature: the three
// saved configs turned into turn extensions, validation failures surfaced
// verbatim — the shape the wiring must honor on every purpose.
func fenceExtsStub(t *testing.T, st *store.Store, fence *scope.FenceConfig) func() ([]*anypb.Any, error) {
	t.Helper()
	return func() ([]*anypb.Any, error) {
		in := scope.TurnInput{}
		if row, ok := st.ScopeRules(); ok {
			set := row.Set
			in.ScopeRules = &set
		}
		if e, ok := st.EgressProxy(); ok {
			cfg := e.Config
			in.Egress = &cfg
		}
		in.Fence = fence
		return scope.TurnExtensions(in)
	}
}

func fenceURLs(exts []*anypb.Any) map[string]bool {
	out := map[string]bool{}
	for _, ext := range exts {
		out[ext.GetTypeUrl()] = true
	}
	return out
}

func sampleStoreSet(t *testing.T, st *store.Store) {
	t.Helper()
	_, err := st.SaveScopeRules(0, scoperules.Set{
		Enabled: true, DefaultAction: scoperules.ActionBlock, Shadow: true,
		Rules: []scoperules.Rule{{ID: "in-range", Action: scoperules.ActionRecord, Method: "*", Host: "10.0.0.0/8", PathPrefix: "/"}},
	}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveEgressProxy(0, scope.EgressConfig{Enabled: true, URL: "http://127.0.0.1:8080"}, "operator"); err != nil {
		t.Fatal(err)
	}
}

const fenceScopeURL = payloads.ScopeRulesExtensionURL
const fenceGlobalURL = payloads.GlobalFenceExtensionURL
const fenceEgressURL = payloads.EgressProxyExtensionURL

// Every intent dispatch rides the fence: the project rule table, the instance
// red lines and the egress binding, exactly as saved — the node registers them
// per session, so a turn without them runs unfenced.
func TestDispatchCarriesFenceExtensions(t *testing.T) {
	s, p := newBindingServer(t)
	sampleStoreSet(t, p.Store)
	s.FenceExtensions = fenceExtsStub(t, p.Store, &scope.FenceConfig{
		EnabledDomains: true, Domains: []scope.FenceDomain{{ID: "d1", Host: "10.9.0.0/16"}},
	})
	rec := &recordExec{}
	s.Exec = rec

	in, err := p.Store.CreateIntent(model.Intent{Title: "摸一遍边界", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartRun(in.ID); err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, runIDFor(t, p, in.ID))

	urls := fenceURLs(rec.Request().Extensions)
	for _, want := range []string{fenceScopeURL, fenceGlobalURL, fenceEgressURL} {
		if !urls[want] {
			t.Fatalf("dispatch extensions missing %s, got %v", want, urls)
		}
	}
}

// Nothing configured means no fence extension at all: the request carries
// exactly what it carried before the fence existed.
func TestDispatchWithoutFenceConfigSendsNoFence(t *testing.T) {
	s, p := newBindingServer(t)
	s.FenceExtensions = fenceExtsStub(t, p.Store, nil)
	rec := &recordExec{}
	s.Exec = rec

	in, err := p.Store.CreateIntent(model.Intent{Title: "摸一遍边界", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartRun(in.ID); err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, runIDFor(t, p, in.ID))

	urls := fenceURLs(rec.Request().Extensions)
	for _, bad := range []string{fenceScopeURL, fenceGlobalURL, fenceEgressURL} {
		if urls[bad] {
			t.Fatalf("unconfigured dispatch carried %s", bad)
		}
	}
}

// A table the node would refuse (hand-edited ledger) fails the dispatch with
// the field named — never a silent unfenced turn.
func TestDispatchFailsOnInvalidFence(t *testing.T) {
	s, p := newBindingServer(t)
	rec := &recordExec{}
	s.Exec = rec
	s.FenceExtensions = func() ([]*anypb.Any, error) {
		// The store validates on save, so the only way an invalid table gets
		// here is a hand-edited ledger; the closure must surface its field
		// errors instead of dropping the extension.
		set := scoperules.Set{Enabled: true, DefaultAction: "deny"}
		return scope.TurnExtensions(scope.TurnInput{ScopeRules: &set})
	}

	in, err := p.Store.CreateIntent(model.Intent{Title: "摸一遍边界", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := s.StartRun(in.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, runID)

	failed, ok := p.Store.GetRun(runID)
	if !ok || failed.Status != model.RunFailed {
		t.Fatalf("run = %+v, want failed", failed)
	}
	if !strings.Contains(failed.ExitReason, "范围围栏") || !strings.Contains(failed.ExitReason, "default_action") {
		t.Fatalf("exit reason must name the fence and the field: %q", failed.ExitReason)
	}
	if rec.run {
		t.Fatal("an invalid fence must not reach the harness")
	}
}

// The reviewer runs against the target the finding names; its turns are fenced
// exactly like the dispatch that produced the finding.
func TestVerifierCarriesFenceExtensions(t *testing.T) {
	s, st, f, cases := newPurposeServer(t)
	sampleStoreSet(t, st)
	s.FenceExtensions = fenceExtsStub(t, st, nil)
	rec := &recordExec{}
	s.Exec = rec
	vf := verifier.New(st, s.Exec, cases)
	vf.Track = s.TrackReviewRun
	vf.Log = s.OpenPurposeRunLog
	vf.FenceExtensions = s.FenceExtensions
	s.Verifier = vf

	if err := vf.Start(s.Ctx, f.ID, nil); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		for _, r := range st.Runs() {
			if r.Purpose == "verifier" {
				return r.Status != model.RunRunning
			}
		}
		return false
	})
	urls := fenceURLs(rec.Request().Extensions)
	for _, want := range []string{fenceScopeURL, fenceEgressURL} {
		if !urls[want] {
			t.Fatalf("verifier extensions missing %s, got %v", want, urls)
		}
	}
}

// The commander round is a harness session on the same node; it rides the
// fence too, so the operator's red lines hold for it as well.
func TestCommanderCarriesFenceExtensions(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	sampleStoreSet(t, st)
	ex := &recordExec{}
	s := New(st, ex, dir, filepath.Join(dir, "cases"))
	s.Project = &project.Project{Dir: dir, Manifest: project.Manifest{ID: "default"}}
	s.FenceExtensions = fenceExtsStub(t, st, nil)
	t.Cleanup(func() {
		s.CancelAll()
		s.WaitIdle(5 * time.Second)
	})

	if _, _, err := s.StartCommander(context.Background(), withBoardAnchor("## 本轮"), false); err != nil {
		t.Fatalf("StartCommander: %v", err)
	}
	urls := fenceURLs(ex.Request().Extensions)
	if !urls[fenceScopeURL] || !urls[fenceEgressURL] {
		t.Fatalf("commander extensions missing the fence, got %v", urls)
	}
}

// The report writing pass is this project's harness session on the project's
// node; the fence holds there too, and an invalid table fails the run instead
// of writing unfenced.
func TestReportCarriesFenceExtensions(t *testing.T) {
	s, st, _, cases := newPurposeServer(t)
	sampleStoreSet(t, st)
	ex := &blockingExec{}
	s.Reports = &report.Generator{
		Store: st, Exec: ex, CaseRoot: cases, Track: s.TrackPurposeRun,
		FenceExtensions: fenceExtsStub(t, st, nil),
	}

	errCh := make(chan error, 1)
	go func() {
		_, err := s.Reports.Generate(s.Ctx)
		errCh <- err
	}()
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 1 })
	urls := fenceURLs(ex.requests()[0].Extensions)
	for _, want := range []string{fenceScopeURL, fenceEgressURL} {
		if !urls[want] {
			t.Fatalf("report extensions missing %s, got %v", want, urls)
		}
	}
	s.CancelAll()
	s.WaitIdle(5 * time.Second)
}

func TestReportFailsOnInvalidFence(t *testing.T) {
	s, st, _, cases := newPurposeServer(t)
	ex := &blockingExec{}
	s.Reports = &report.Generator{
		Store: st, Exec: ex, CaseRoot: cases, Track: s.TrackPurposeRun,
		FenceExtensions: func() ([]*anypb.Any, error) {
			set := scoperules.Set{Enabled: true, DefaultAction: "deny"}
			return scope.TurnExtensions(scope.TurnInput{ScopeRules: &set})
		},
	}

	_, err := s.Reports.Generate(s.Ctx)
	if err == nil || !strings.Contains(err.Error(), "范围围栏") || !strings.Contains(err.Error(), "default_action") {
		t.Fatalf("Generate() = %v, want a fence error naming the field", err)
	}
	if len(ex.requests()) != 0 {
		t.Fatal("an invalid fence must not reach the harness")
	}
	for _, r := range st.Runs() {
		if r.Purpose == "report" && r.Status != model.RunFailed {
			t.Fatalf("report run status = %q, want failed", r.Status)
		}
	}
}

// runIDFor reads the run row a settled intent produced.
func runIDFor(t *testing.T, p *project.Project, intentID string) string {
	t.Helper()
	for _, r := range p.Store.Runs() {
		if r.IntentID == intentID {
			return r.ID
		}
	}
	t.Fatalf("no run row for intent %s", intentID)
	return ""
}
