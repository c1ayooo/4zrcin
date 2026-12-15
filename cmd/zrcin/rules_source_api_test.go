package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/rules"
	"github.com/c1ayooo/4zrcin/internal/rulesource"
	"github.com/c1ayooo/4zrcin/internal/settings"
)

const apiTestFinger = `- name: api-finger
  rule:
    - regexps:
        body:
          - api-marker
`

type apiFakeGitHub struct {
	mu      sync.Mutex
	tarball chan struct{}
	started chan struct{}
	once    sync.Once
}

func (f *apiFakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/commits"):
		_ = json.NewEncoder(w).Encode([]map[string]string{{"sha": "c1"}})
	case strings.Contains(r.URL.Path, "/tarball/"):
		if f.tarball != nil {
			f.once.Do(func() { close(f.started) })
			select {
			case <-f.tarball:
			case <-r.Context().Done():
				return
			}
		}
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		body := []byte(apiTestFinger)
		_ = tw.WriteHeader(&tar.Header{Name: "acme-rules-abc/fingers/http/api.yaml", Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write(body)
		_ = tw.Close()
		_ = gz.Close()
		_, _ = w.Write(buf.Bytes())
	default:
		http.NotFound(w, r)
	}
}

func ruleSourceTestHub(t *testing.T) (*hub, *settings.Store, *rules.Store) {
	t.Helper()
	dir := t.TempDir()
	store, err := settings.LoadAt(filepath.Join(dir, "settings.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	lib := rules.New(filepath.Join(dir, "rules"))
	m, err := rulesource.New(context.Background(), lib, filepath.Join(dir, "rules-source"), nil)
	if err != nil {
		t.Fatal(err)
	}
	fake := &apiFakeGitHub{}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	m.APIBase = server.URL
	h := &hub{settings: store, rules: lib, ruleSource: m, cfg: hubConfig{DataDir: dir}}
	t.Cleanup(m.Wait)
	return h, store, lib
}

func call(t *testing.T, h *hub, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	switch path {
	case "/api/rules/source":
		h.serveRuleSource(rec, req)
	case "/api/rules/source/sync":
		h.syncRuleSource(rec, req)
	case "/api/rules/source/cancel":
		h.cancelRuleSource(rec, req)
	case "/api/rules/source/rollback":
		h.rollbackRuleSource(rec, req)
	default:
		t.Fatalf("unknown path %s", path)
	}
	return rec
}

func TestRuleSourceAPISavesSettingsWithoutEchoingTheToken(t *testing.T) {
	h, store, _ := ruleSourceTestHub(t)

	rec := call(t, h, http.MethodGet, "/api/rules/source", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d: %s", rec.Code, rec.Body.String())
	}
	var view struct {
		Settings settings.RuleSourceView `json:"settings"`
		Status   rulesource.Status       `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Settings.Repo != settings.DefaultRuleSourceRepo || view.Settings.IntervalMinutes != settings.DefaultRuleSourceIntervalMinutes {
		t.Fatalf("defaults = %+v", view.Settings)
	}

	rec = call(t, h, http.MethodPut, "/api/rules/source",
		// No ref: the console has no branch field, so the default branch is stored.
		`{"repo":"acme/rules","token":"ghp_secret","interval_minutes":0}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "ghp_secret") {
		t.Fatal("the response echoed the token")
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if !view.Settings.TokenSet || view.Settings.IntervalMinutes != 0 || view.Settings.Repo != "acme/rules" {
		t.Fatalf("saved view = %+v", view.Settings)
	}
	if got := store.RuleSource(); got.Token != "ghp_secret" || got.IntervalMinutes != 0 || got.Ref != settings.DefaultRuleSourceRef {
		t.Fatalf("stored = %+v", got)
	}
}

func TestRuleSourceAPIRejectsAnInvalidSave(t *testing.T) {
	h, _, _ := ruleSourceTestHub(t)
	rec := call(t, h, http.MethodPut, "/api/rules/source", `{"repo":"not-a-repo","ref":"main"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestRuleSourceAPISyncRunsOnePassAndRefusesAConcurrentOne(t *testing.T) {
	h, store, lib := ruleSourceTestHub(t)
	if err := store.SetRuleSource(settings.RuleSourceInput{Repo: "acme/rules", Ref: "main", IntervalMinutes: 0}); err != nil {
		t.Fatal(err)
	}
	// The test server replaces the production API root, so the manager's own
	// client reaches the gate.
	gate := &apiFakeGitHub{tarball: make(chan struct{}), started: make(chan struct{})}
	server := httptest.NewServer(http.HandlerFunc(gate.serve))
	defer server.Close()
	h.ruleSource.APIBase = server.URL

	rec := call(t, h, http.MethodPost, "/api/rules/source/sync", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("first sync = %d: %s", rec.Code, rec.Body.String())
	}
	<-gate.started
	rec = call(t, h, http.MethodPost, "/api/rules/source/sync", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "正在同步") {
		t.Fatalf("second sync = %d: %s", rec.Code, rec.Body.String())
	}
	close(gate.tarball)
	h.ruleSource.Wait()
	if result := h.ruleSource.Status().State.LastResult; result == nil || result.Status != "synced" {
		t.Fatalf("result = %+v", result)
	}
	if _, err := lib.InstanceFiles(); err != nil {
		t.Fatal(err)
	}
}

func TestRuleSourceAPIRollbackNeedsAPreviousCommit(t *testing.T) {
	h, _, _ := ruleSourceTestHub(t)
	rec := call(t, h, http.MethodPost, "/api/rules/source/rollback", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "没有可回退") {
		t.Fatalf("rollback = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestRuleSourceAPICancelNeedsARunningPass(t *testing.T) {
	h, _, _ := ruleSourceTestHub(t)
	rec := call(t, h, http.MethodPost, "/api/rules/source/cancel", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "没有在跑的同步") {
		t.Fatalf("cancel = %d: %s", rec.Code, rec.Body.String())
	}
}
