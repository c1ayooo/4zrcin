package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/api"
)

// The --report-eval startup flag decides whether the two operator-only eval
// endpoints exist at all. Off: both routes answer 404 on a live project, so a
// command pointed at a real instance by mistake finds nothing to talk to. On:
// the seed route is reachable (the fixture has no harness, so the trigger
// route answers 503 rather than 404 — proving it is mounted).
func TestReportEvalFlagGatesTheEndpoints(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{ReportEval: false, NoDecider: true})
	code, out := postProject(t, h, `{"name":"report-eval-off"}`)
	if code != http.StatusCreated {
		t.Fatalf("create = %d %v", code, out)
	}
	p := mgr.Get(out["id"].(string))
	if p == nil || h.kits[p.ID] == nil {
		t.Fatal("project not attached")
	}
	srv := h.kits[p.ID].srv
	if srv.ProductState().EvalMode {
		t.Fatal("the flag off left EvalMode on")
	}
	for _, path := range []string{"/api/eval/seed", "/api/eval/report"} {
		if rec := callProjectAPI(t, srv, http.MethodPost, path); rec.Code != http.StatusNotFound {
			t.Fatalf("%s with the flag off = %d, want 404", path, rec.Code)
		}
	}

	h2, mgr2 := createOptionsHub(t, hubConfig{ReportEval: true, NoDecider: true})
	code, out = postProject(t, h2, `{"name":"report-eval-on"}`)
	if code != http.StatusCreated {
		t.Fatalf("create(on) = %d %v", code, out)
	}
	p2 := mgr2.Get(out["id"].(string))
	srv2 := h2.kits[p2.ID].srv
	if !srv2.ProductState().EvalMode {
		t.Fatal("the flag on left EvalMode off")
	}
	if rec := callProjectAPI(t, srv2, http.MethodPost, "/api/eval/seed", map[string]any{
		"sample_id": "idor",
	}); rec.Code != http.StatusOK {
		t.Fatalf("seed with the flag on = %d %s", rec.Code, rec.Body.String())
	}
	// The trigger route is mounted: whatever non-404 it answers (here the
	// fixture ledger has no reportable conclusions, so preflight answers 409)
	// proves the route exists — with the flag off it was a 404.
	if rec := callProjectAPI(t, srv2, http.MethodPost, "/api/eval/report", map[string]any{}); rec.Code == http.StatusNotFound {
		t.Fatalf("trigger with the flag on = 404, want the route mounted")
	}
}

// callProjectAPI routes through the project server's own Register — the same
// mux the hub forwards /p/<project>/api/... to.
func callProjectAPI(t *testing.T, srv *api.Server, method, path string, body ...any) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	srv.Register(mux)
	var raw string
	if len(body) > 0 {
		raw = `{"sample_id":"idor"}`
		if path == "/api/eval/report" {
			raw = `{}`
		}
	}
	req := httptest.NewRequest(method, path, strings.NewReader(raw))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}
