package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/c1ayooo/4zcontrol/wafpolicy"
	"github.com/c1ayooo/4zrcin/internal/project"
)

// The console edits the project's WAF identification policy through the same
// PUT /api/projects/{id} contract as the other manifest fields: a valid object
// lands in the manifest, null restores "configured off", an omitted field
// keeps whatever is stored, and an invalid one answers 400 with the offending
// field named and nothing written.
func TestUpdateProjectWafPolicy(t *testing.T) {
	m, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("Acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	h := &hub{mgr: m, kits: map[string]*kit{}}

	put := func(body string) (int, map[string]any) {
		r := httptest.NewRequest(http.MethodPut, "/api/projects/"+p.ID, strings.NewReader(body))
		w := httptest.NewRecorder()
		h.updateProject(w, r, p.ID)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	stored := func() *wafpolicy.Config {
		return m.Get(p.ID).WafPolicyRaw()
	}

	// a valid object lands, and the response carries it back
	code, out := put(`{"waf_policy":{"version":1,"blocked_statuses":[403],"rate_limited_statuses":[429],"challenge_features":["请完成安全验证"]}}`)
	if code != http.StatusOK || out["waf_policy"] == nil {
		t.Fatalf("save = %d %v", code, out)
	}
	cfg := stored()
	if cfg == nil || cfg.Version != wafpolicy.ConfigVersion ||
		len(cfg.BlockedStatuses) != 1 || cfg.BlockedStatuses[0] != 403 ||
		len(cfg.RateLimitedStatuses) != 1 || cfg.RateLimitedStatuses[0] != 429 ||
		len(cfg.ChallengeFeatures) != 1 {
		t.Fatalf("stored policy = %+v", cfg)
	}

	// an omitted field keeps the stored policy (a concurrency-only save must
	// not wipe it)
	code, _ = put(`{"max_runs":2}`)
	if code != http.StatusOK || stored() == nil {
		t.Fatalf("concurrency-only save disturbed the policy: %d, %+v", code, stored())
	}

	// null restores configured-off
	code, out = put(`{"waf_policy":null}`)
	if code != http.StatusOK || out["waf_policy"] != nil {
		t.Fatalf("clear = %d %v", code, out)
	}
	if stored() != nil {
		t.Fatalf("cleared policy still in the manifest: %+v", stored())
	}

	// invalid: out of range status, named in the error, nothing written
	code, out = put(`{"waf_policy":{"version":1,"blocked_statuses":[403,600]}}`)
	if code != http.StatusBadRequest {
		t.Fatalf("invalid status = %d %v", code, out)
	}
	if !strings.Contains(out["error"].(string), "blocked_statuses") {
		t.Fatalf("error %v does not name the field", out["error"])
	}
	if stored() != nil {
		t.Fatalf("a rejected save wrote the policy anyway: %+v", stored())
	}

	// invalid: wrong version
	code, _ = put(`{"waf_policy":{"version":9}}`)
	if code != http.StatusBadRequest || stored() != nil {
		t.Fatalf("wrong version = %d, stored %+v", code, stored())
	}

	// invalid: blank feature
	code, _ = put(`{"waf_policy":{"version":1,"challenge_features":["  "]}}`)
	if code != http.StatusBadRequest || stored() != nil {
		t.Fatalf("blank feature = %d, stored %+v", code, stored())
	}
}
