package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/chainreactors/cyber/exts/4zfence/scoperules"
)

func sampleAPISet() map[string]any {
	return map[string]any{
		"enabled":        true,
		"default_action": "block",
		"shadow":         true,
		"rules": []map[string]any{{
			"id": "in-range", "action": "record", "method": "*", "host": "10.0.0.0/8", "path_prefix": "/",
		}},
	}
}

func getScopeRules(t *testing.T, s *Server) (bool, uint64, map[string]any) {
	t.Helper()
	rec := call(t, s, http.MethodGet, "/api/scope-rules", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET scope-rules = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Configured bool           `json:"configured"`
		Revision   uint64         `json:"revision"`
		Set        map[string]any `json:"set"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Configured, out.Revision, out.Set
}

// The unconfigured project answers "not configured": the UI renders that as
// nothing to judge, and the dispatch side sends no extension.
func TestScopeRulesUnconfigured(t *testing.T) {
	s, _ := newBindingServer(t)
	configured, revision, set := getScopeRules(t, s)
	if configured || revision != 0 || set != nil {
		t.Fatalf("unconfigured read = configured=%v revision=%d set=%v", configured, revision, set)
	}
}

// A save lands whole, bumps the revision, and a stale revision is a conflict
// with the current one named — the documents' editing contract.
func TestScopeRulesSaveAndConflict(t *testing.T) {
	s, _ := newBindingServer(t)

	rec := call(t, s, http.MethodPut, "/api/scope-rules", map[string]any{
		"revision": 0, "set": sampleAPISet(),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT scope-rules = %d %s", rec.Code, rec.Body.String())
	}
	var saved struct {
		Revision uint64 `json:"revision"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil || saved.Revision != 1 {
		t.Fatalf("save receipt = %s (%v)", rec.Body.String(), err)
	}

	configured, revision, set := getScopeRules(t, s)
	if !configured || revision != 1 || set == nil {
		t.Fatalf("after save: configured=%v revision=%d set=%v", configured, revision, set)
	}

	stale := call(t, s, http.MethodPut, "/api/scope-rules", map[string]any{
		"revision": 0, "set": sampleAPISet(),
	})
	if stale.Code != http.StatusConflict || !strings.Contains(stale.Body.String(), "document_conflict") {
		t.Fatalf("stale save = %d %s", stale.Code, stale.Body.String())
	}
}

// Any invalid field refuses the whole save and names every offending field —
// the node drops bad rows with a warning and judges a narrowed table, so the
// write path must refuse them instead.
func TestScopeRulesSaveRejectsFieldByField(t *testing.T) {
	s, _ := newBindingServer(t)

	bad := sampleAPISet()
	bad["default_action"] = "deny"
	bad["rules"] = []map[string]any{
		{"id": "r1", "action": "drop", "method": "*", "host": "10.0.0.0/8", "path_prefix": "admin"},
		{"id": "r1", "action": "block", "method": "get,post", "host": "not a host", "path_prefix": "/"},
		{"id": "", "action": "review", "method": "*", "host": "10.0.0.0/8", "path_prefix": "/"},
	}
	bad["command"] = map[string]any{
		"enabled": true, "default_action": "review",
		"rules": []map[string]any{
			{"id": "c1", "action": "block", "target": "*", "content": "nmap (["},
		},
	}
	rec := call(t, s, http.MethodPut, "/api/scope-rules", map[string]any{
		"revision": 0, "set": bad,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid save = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Errors []struct {
			Field   string `json:"field"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	fields := map[string]bool{}
	for _, e := range out.Errors {
		fields[e.Field] = true
	}
	for _, want := range []string{
		"default_action",
		"rules[0].action", "rules[0].path_prefix",
		"rules[1].id", "rules[1].method", "rules[1].host",
		"rules[2].id",
		"command.rules[0].content",
	} {
		if !fields[want] {
			t.Fatalf("missing field error %q in %s", want, rec.Body.String())
		}
	}
	// Nothing landed: the refused save leaves the project unconfigured.
	if configured, _, _ := getScopeRules(t, s); configured {
		t.Fatal("refused save left a table behind")
	}
}

func getEgressProxy(t *testing.T, s *Server) (bool, uint64, bool, string) {
	t.Helper()
	rec := call(t, s, http.MethodGet, "/api/egress-proxy", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET egress-proxy = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Configured bool   `json:"configured"`
		Revision   uint64 `json:"revision"`
		Enabled    bool   `json:"enabled"`
		URL        string `json:"url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Configured, out.Revision, out.Enabled, out.URL
}

func TestEgressProxyUnconfigured(t *testing.T) {
	s, _ := newBindingServer(t)
	if configured, revision, enabled, url := getEgressProxy(t, s); configured || revision != 0 || enabled || url != "" {
		t.Fatalf("unconfigured read = configured=%v revision=%d enabled=%v url=%q", configured, revision, enabled, url)
	}
}

// Credentials never echo: the read returns the masked URL, and a save that
// sends the mask back keeps the stored secret while the host can change.
func TestEgressProxyMaskedCredentialsRoundTrip(t *testing.T) {
	s, _ := newBindingServer(t)

	rec := call(t, s, http.MethodPut, "/api/egress-proxy", map[string]any{
		"revision": 0, "enabled": true, "url": "socks5://user:secret@proxy.example.com:1080",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT egress = %d %s", rec.Code, rec.Body.String())
	}

	configured, revision, enabled, url := getEgressProxy(t, s)
	if !configured || revision != 1 || !enabled {
		t.Fatalf("after save: configured=%v revision=%d enabled=%v", configured, revision, enabled)
	}
	if url != "socks5://***@proxy.example.com:1080" {
		t.Fatalf("read-back leaks credentials: %q", url)
	}

	// The mask round-trips: host changes, credentials stay.
	rec = call(t, s, http.MethodPut, "/api/egress-proxy", map[string]any{
		"revision": 1, "enabled": true, "url": "socks5://***@proxy2.example.com:1080",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("masked PUT = %d %s", rec.Code, rec.Body.String())
	}
	_, _, _, url = getEgressProxy(t, s)
	if url != "socks5://***@proxy2.example.com:1080" {
		t.Fatalf("after masked save: %q", url)
	}

	// A mask with nothing stored behind it is refused, not silently stripped:
	// dropping the userinfo would point the proxy at an open endpoint.
	s2, _ := newBindingServer(t)
	rec = call(t, s2, http.MethodPut, "/api/egress-proxy", map[string]any{
		"revision": 0, "enabled": true, "url": "http://***@open.example.com:3128",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bare-mask PUT = %d %s", rec.Code, rec.Body.String())
	}
	// A bad URL names its field.
	rec = call(t, s2, http.MethodPut, "/api/egress-proxy", map[string]any{
		"revision": 0, "enabled": true, "url": "ftp://x.example.com",
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"field":"url"`) {
		t.Fatalf("bad scheme = %d %s", rec.Code, rec.Body.String())
	}
	if configured, _, _, _ := getEgressProxy(t, s2); configured {
		t.Fatal("refused save left a binding behind")
	}
}

// The wire the dispatch side will read: the saved set round-trips through the
// node's own parser without dropping a row.
func TestSavedSetMatchesNodeSchema(t *testing.T) {
	s, _ := newBindingServer(t)
	if rec := call(t, s, http.MethodPut, "/api/scope-rules", map[string]any{
		"revision": 0, "set": sampleAPISet(),
	}); rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body.String())
	}
	_, _, set := getScopeRules(t, s)
	raw, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := scoperules.Parse(raw)
	if err != nil {
		t.Fatalf("node parser refused the saved set: %v", err)
	}
	if len(parsed.Warnings) != 0 {
		t.Fatalf("node dropped rows the API accepted: %v", parsed.Warnings)
	}
	if parsed.DefaultAction != "block" || len(parsed.Rules) != 1 {
		t.Fatalf("parsed set drifted: %+v", parsed)
	}
}
