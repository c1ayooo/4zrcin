package api

// A goal's acceptance surface is operator input, not a verdict. The endpoint
// exists so the universal stop line can be opted into: without a declared
// scope the old "met + no backlog" auto-pause is unchanged. This test pins the
// validation (path prefixes), the stored shape and the clear operation.

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

func TestSetGoalCoverageEndpointValidatesAndStores(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := st.AddGoal(model.Goal{Statement: "覆盖全部授权业务模块"})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: st}
	call := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/goals/"+g.ID+"/coverage", strings.NewReader(body))
		req.SetPathValue("id", g.ID)
		rec := httptest.NewRecorder()
		s.setGoalCoverage(rec, req)
		return rec
	}

	// A path prefix that cannot be an address is refused; storing it would make
	// the filter never match and look like a fully tested scope.
	if rec := call(`{"path_prefixes":["api/"]}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid prefix = %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(`{"hosts":["host:10.0.0.5","10.0.0.5"],"path_prefixes":["/api/"],"conditions":["anonymous"],"waivers":[]}`); rec.Code != http.StatusOK {
		t.Fatalf("valid scope = %d %s", rec.Code, rec.Body.String())
	}
	got := st.Goals()[0]
	if got.CoverageScope == nil || len(got.CoverageScope.Hosts) != 2 ||
		got.CoverageScope.PathPrefixes[0] != "/api/" || got.CoverageScope.Conditions[0] != "anonymous" {
		t.Fatalf("stored scope = %+v", got.CoverageScope)
	}

	// Empty is "not declared", not "cover nothing": it clears the field and
	// restores the legacy completion behaviour.
	if rec := call(`{}`); rec.Code != http.StatusOK {
		t.Fatalf("clear scope = %d %s", rec.Code, rec.Body.String())
	}
	if got := st.Goals()[0]; got.CoverageScope != nil {
		t.Fatalf("empty scope did not clear: %+v", got.CoverageScope)
	}
}

// The coverage endpoint owns the scope only. A coverage_manifest sent here is
// refused with 400 — the manifest belongs to the goal definition and would be
// silently dropped if this endpoint accepted the key — and the stored scope is
// left exactly as it was.
func TestSetGoalCoverageRejectsManifestKey(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := st.AddGoal(model.Goal{Statement: "覆盖清单目标"})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: st}
	call := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/goals/"+g.ID+"/coverage", strings.NewReader(body))
		req.SetPathValue("id", g.ID)
		rec := httptest.NewRecorder()
		s.setGoalCoverage(rec, req)
		return rec
	}
	if rec := call(`{"hosts":["host:10.0.0.5"]}`); rec.Code != http.StatusOK {
		t.Fatalf("plain scope = %d %s", rec.Code, rec.Body.String())
	}
	for _, body := range []string{
		`{"coverage_manifest":{"mode":"all","source":"x","members":[{"key":"h|endpoint|/a"}]}}`,
		`{"coverage_manifest":null}`,
	} {
		if rec := call(body); rec.Code != http.StatusBadRequest {
			t.Fatalf("coverage_manifest on scope endpoint = %d %s", rec.Code, rec.Body.String())
		}
	}
	got := st.Goals()[0]
	if got.CoverageScope == nil || len(got.CoverageScope.Hosts) != 1 {
		t.Fatalf("rejected writes changed the stored scope: %+v", got.CoverageScope)
	}
}
