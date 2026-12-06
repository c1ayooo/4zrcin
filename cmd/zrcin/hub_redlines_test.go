package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/settings"
)

// redlinesHub builds the smallest hub that serves /api/settings/redlines: a
// temp legacy store, no harness file. The route runs through the hub's own
// root switch, which is what makes it an instance face.
func redlinesHub(t *testing.T) (*hub, string) {
	t.Helper()
	dir := t.TempDir()
	legacy := filepath.Join(dir, "settings.json")
	st, err := settings.LoadAt(legacy, "")
	if err != nil {
		t.Fatal(err)
	}
	return &hub{settings: st, kits: map[string]*kit{}}, legacy
}

func callRedlines(t *testing.T, h *hub, method, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, "/api/settings/redlines", nil)
	if body != "" {
		req = httptest.NewRequest(method, "/api/settings/redlines", strings.NewReader(body))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

// The unconfigured instance answers "not configured"; the dispatch side reads
// the same store and rides no GlobalFence extension.
func TestRedlinesUnconfigured(t *testing.T) {
	h, _ := redlinesHub(t)
	code, body := callRedlines(t, h, http.MethodGet, "")
	if code != http.StatusOK {
		t.Fatalf("GET = %d %s", code, body)
	}
	if !strings.Contains(body, `"configured":false`) {
		t.Fatalf("GET body = %s", body)
	}
}

// A save persists and reads back verbatim; the fence is plain data (patterns
// and domains), nothing masked in either direction.
func TestRedlinesSaveAndReadBack(t *testing.T) {
	h, legacy := redlinesHub(t)
	put := `{
	  "enabled_commands": true,
	  "commands": [{"id":"g1","pattern":"rm\\s+-rf\\s+/","action":"deny","desc":"删根"}],
	  "enabled_domains": true,
	  "domains": [{"id":"d1","host":"10.9.0.0/16"}],
	  "enabled_allow_domains": true,
	  "allow_domains": [{"id":"a1","host":"dns.alidns.com"}]
	}`
	code, body := callRedlines(t, h, http.MethodPut, put)
	if code != http.StatusOK {
		t.Fatalf("PUT = %d %s", code, body)
	}
	if !strings.Contains(body, `"configured":true`) || !strings.Contains(body, `rm\\s+-rf`) {
		t.Fatalf("PUT response = %s", body)
	}

	h2, _ := redlinesHub(t)
	// Reload from the file a fresh store would see: persistence is the point.
	st, err := settings.LoadAt(legacy, "")
	if err != nil {
		t.Fatal(err)
	}
	fence, ok := st.Fence()
	if !ok || len(fence.Commands) != 1 || fence.Commands[0].Action != "deny" {
		t.Fatalf("fence after save = %+v ok=%v", fence, ok)
	}
	_ = h2
}

// Any invalid row refuses the whole save with the field named; nothing lands.
func TestRedlinesRejectsInvalid(t *testing.T) {
	h, _ := redlinesHub(t)
	put := `{"enabled_commands": true, "commands": [{"id":"g1","pattern":"rm -rf (","action":"deny"}]}`
	code, body := callRedlines(t, h, http.MethodPut, put)
	if code != http.StatusBadRequest {
		t.Fatalf("PUT invalid = %d %s", code, body)
	}
	if !strings.Contains(body, "commands[0].pattern") {
		t.Fatalf("error lost the field path: %s", body)
	}
	if _, ok := h.settings.Fence(); ok {
		t.Fatal("refused save left a config behind")
	}
}
