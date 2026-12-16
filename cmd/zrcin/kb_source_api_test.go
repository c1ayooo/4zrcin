package main

// The knowledge source's API surface. The tests drive the same handlers hub
// mounts at /api/kb/source, with a local GitHub stand-in, so the assertions
// cover the operator-visible contract: settings never echo the token, a
// concurrent trigger is a 409, and the manifest gates rollback/cancel.

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/kb"
	"github.com/c1ayooo/4zrcin/internal/kbsource"
	"github.com/c1ayooo/4zrcin/internal/settings"
)

const kbAPITestEntry = `{
  "id": "kb001",
  "title": "API 知识",
  "description": "由 API 测试同步的条目",
  "detail": "远端知识正文",
  "source": "测试来源"
}
`

type kbAPIFakeGitHub struct {
	mu      sync.Mutex
	release chan struct{}
	started chan struct{}
	once    sync.Once
}

func (f *kbAPIFakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/commits"):
		_ = json.NewEncoder(w).Encode([]map[string]string{{"sha": "c1"}})
	case strings.Contains(r.URL.Path, "/tarball/"):
		if f.release != nil {
			f.once.Do(func() { close(f.started) })
			select {
			case <-f.release:
			case <-r.Context().Done():
				return
			}
		}
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		body := []byte(kbAPITestEntry)
		_ = tw.WriteHeader(&tar.Header{Name: "acme-kb-abc/entries/kb001.json", Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write(body)
		_ = tw.Close()
		_ = gz.Close()
		_, _ = w.Write(buf.Bytes())
	default:
		http.NotFound(w, r)
	}
}

func kbSourceTestHub(t *testing.T) (*hub, *settings.Store, *kb.Library, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := settings.LoadAt(filepath.Join(dir, "settings.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	kbRoot := filepath.Join(dir, "kb")
	if _, err := kb.Ensure(kbRoot); err != nil {
		t.Fatal(err)
	}
	lib, err := kb.Open(kbRoot)
	if err != nil {
		t.Fatal(err)
	}
	m, err := kbsource.New(context.Background(), lib, filepath.Join(dir, "kb-source"), nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc((&kbAPIFakeGitHub{}).serve))
	t.Cleanup(server.Close)
	m.APIBase = server.URL
	h := &hub{settings: store, kbSource: m, cfg: hubConfig{DataDir: dir}}
	t.Cleanup(m.Wait)
	return h, store, lib, dir
}

func kbCall(t *testing.T, h *hub, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	switch path {
	case "/api/kb/source":
		h.serveKBSource(rec, req)
	case "/api/kb/source/sync", "/api/kb/source/check":
		h.syncKBSource(rec, req)
	case "/api/kb/source/cancel":
		h.cancelKBSource(rec, req)
	case "/api/kb/source/rollback":
		h.rollbackKBSource(rec, req)
	default:
		t.Fatalf("unknown path %s", path)
	}
	return rec
}

func TestKBSourceAPISavesSettingsWithoutEchoingTheToken(t *testing.T) {
	h, store, _, _ := kbSourceTestHub(t)

	rec := kbCall(t, h, http.MethodGet, "/api/kb/source", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d: %s", rec.Code, rec.Body.String())
	}
	var view struct {
		Settings settings.KBSourceView `json:"settings"`
		Status   kbsource.Status       `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Settings.Repo != settings.DefaultKBSourceRepo || view.Settings.Ref != settings.DefaultKBSourceRef ||
		view.Settings.IntervalMinutes != settings.DefaultKBSourceIntervalMinutes {
		t.Fatalf("defaults = %+v", view.Settings)
	}

	rec = kbCall(t, h, http.MethodPut, "/api/kb/source",
		`{"repo":"acme/kb","ref":"main","token":"ghp_secret","interval_minutes":0}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "ghp_secret") {
		t.Fatal("the response echoed the token")
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if !view.Settings.TokenSet || view.Settings.IntervalMinutes != 0 || view.Settings.Repo != "acme/kb" {
		t.Fatalf("saved view = %+v", view.Settings)
	}
	if got := store.KBSource(); got.Token != "ghp_secret" || got.IntervalMinutes != 0 {
		t.Fatalf("stored = %+v", got)
	}
}

func TestKBSourceAPIRejectsAnInvalidSave(t *testing.T) {
	h, _, _, _ := kbSourceTestHub(t)
	rec := kbCall(t, h, http.MethodPut, "/api/kb/source", `{"repo":"not-a-repo","ref":"main"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT = %d: %s", rec.Code, rec.Body.String())
	}
	// An invalid save must not change the stored source.
	if got := h.settings.KBSource(); got.Repo != settings.DefaultKBSourceRepo {
		t.Fatalf("stored after invalid save = %+v", got)
	}
}

func TestKBSourceAPISyncRunsOnePassAndRefusesAConcurrentOne(t *testing.T) {
	h, store, lib, _ := kbSourceTestHub(t)
	if err := store.SetKBSource(settings.KBSourceInput{Repo: "acme/kb", Ref: "main", IntervalMinutes: 0}); err != nil {
		t.Fatal(err)
	}
	gate := &kbAPIFakeGitHub{release: make(chan struct{}), started: make(chan struct{})}
	server := httptest.NewServer(http.HandlerFunc(gate.serve))
	defer server.Close()
	h.kbSource.APIBase = server.URL

	rec := kbCall(t, h, http.MethodPost, "/api/kb/source/sync", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("first sync = %d: %s", rec.Code, rec.Body.String())
	}
	<-gate.started
	rec = kbCall(t, h, http.MethodPost, "/api/kb/source/check", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "正在同步") {
		t.Fatalf("concurrent check = %d: %s", rec.Code, rec.Body.String())
	}
	close(gate.release)
	h.kbSource.Wait()
	if result := h.kbSource.Status().State.LastResult; result == nil || result.Status != "synced" {
		t.Fatalf("result = %+v", result)
	}
	data, err := os.ReadFile(filepath.Join(lib.RemoteDirPath(), "kb001.json"))
	if err != nil {
		t.Fatalf("remote entry: %v", err)
	}
	if !strings.Contains(string(data), "远端知识正文") {
		t.Fatalf("remote entry = %s", data)
	}
}

func TestKBSourceAPIRollbackNeedsAPreviousCommit(t *testing.T) {
	h, _, _, _ := kbSourceTestHub(t)
	rec := kbCall(t, h, http.MethodPost, "/api/kb/source/rollback", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "没有可回退") {
		t.Fatalf("rollback = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestKBSourceAPICancelNeedsARunningPass(t *testing.T) {
	h, _, _, _ := kbSourceTestHub(t)
	rec := kbCall(t, h, http.MethodPost, "/api/kb/source/cancel", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "没有在跑的同步") {
		t.Fatalf("cancel = %d: %s", rec.Code, rec.Body.String())
	}
}
