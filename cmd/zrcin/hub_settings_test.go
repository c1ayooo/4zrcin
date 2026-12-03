package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/project"
)

func TestInvalidProjectSettingsDoNotApplyEarlierFields(t *testing.T) {
	for _, body := range []string{
		`{"scope":"changed","max_runs":-1}`,
		`{"scope":"changed","max_runs":2,"round_timeout":"bad-duration"}`,
		`{"scope":"changed","max_runs":2,"worker_profile":"missing"}`,
	} {
		t.Run(body, func(t *testing.T) {
			h, _ := singleModelHub(t)
			mgr, err := project.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			p, err := mgr.Create("settings", "original")
			if err != nil {
				t.Fatal(err)
			}
			h.mgr = mgr
			w := httptest.NewRecorder()
			h.updateProject(w, httptest.NewRequest(http.MethodPut, "/api/projects/"+p.ID, strings.NewReader(body)), p.ID)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d: %s", w.Code, w.Body.String())
			}
			// Reopen from disk too: a rejected request must leave no partial save.
			reopened, err := project.Open(mgr.Root)
			if err != nil {
				t.Fatal(err)
			}
			got := reopened.Get(p.ID)
			if got.ScopeText() != "original" || got.RoundTimeoutRaw() != "" {
				t.Fatalf("rejected settings changed scope or timeout")
			}
			if _, ok := got.MaxRunsOverride(); ok {
				t.Fatal("rejected settings changed concurrency")
			}
		})
	}
}

// The project info response carries no premise_policy key: the field is gone
// from the API surface, not merely defaulted.
func TestProjectInfoHasNoPremisePolicyKey(t *testing.T) {
	h, _ := singleModelHub(t)
	mgr, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("surface", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	h.mgr = mgr
	var body map[string]any
	if err := json.Unmarshal(mustJSON(t, h.info(mgr.Get(p.ID))), &body); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["premise_policy"]; ok {
		t.Fatalf("project info still carries premise_policy: %v", body)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
