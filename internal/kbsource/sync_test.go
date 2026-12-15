package kbsource

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/kb"
)

// entryJSON is a valid world-knowledge entry: title/description/detail and a
// source are the same fields an operator-published candidate must fill.
func entryJSON(id, marker string) string {
	e := kb.Entry{
		ID:          id,
		Title:       "条目 " + id,
		Description: "摘要 " + id,
		Detail:      "事实正文 " + marker,
		Source:      "测试来源",
		Tags:        []string{"test"},
	}
	b, _ := json.MarshalIndent(e, "", "  ")
	return string(b) + "\n"
}

func buildTarball(tree map[string]string) []byte {
	names := make([]string, 0, len(tree))
	for name := range tree {
		names = append(names, name)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range names {
		body := []byte(tree[name])
		_ = tw.WriteHeader(&tar.Header{
			Name: "acme-kb-abc123/" + name, Mode: 0o644,
			Size: int64(len(body)), Typeflag: tar.TypeReg,
		})
		_, _ = tw.Write(body)
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

type gate struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

type fakeGitHub struct {
	t                 *testing.T
	mu                sync.Mutex
	commits           []string
	trees             map[string]map[string]string
	gate              *gate
	rateLimitTarballs int
	commitCalls       int
	tarballCalls      int
	server            *httptest.Server
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	t.Helper()
	f := &fakeGitHub{t: t, trees: map[string]map[string]string{}}
	f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeGitHub) addCommit(sha string, tree map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.commits = append(f.commits, sha)
	f.trees[sha] = tree
}

func (f *fakeGitHub) counts() (commits, tarballs int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.commitCalls, f.tarballCalls
}

func (f *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/commits"):
		f.mu.Lock()
		f.commitCalls++
		latest := ""
		if len(f.commits) > 0 {
			latest = f.commits[len(f.commits)-1]
		}
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode([]map[string]string{{"sha": latest}})
	case strings.Contains(r.URL.Path, "/tarball/"):
		sha := path.Base(r.URL.Path)
		f.mu.Lock()
		f.tarballCalls++
		gate := f.gate
		limited := f.rateLimitTarballs > 0
		if limited {
			f.rateLimitTarballs--
		}
		tree := f.trees[sha]
		f.mu.Unlock()
		if limited {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if gate != nil {
			gate.once.Do(func() { close(gate.started) })
			select {
			case <-gate.release:
			case <-r.Context().Done():
				return
			}
		}
		if tree == nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/x-gzip")
		_, _ = w.Write(buildTarball(tree))
	default:
		http.NotFound(w, r)
	}
}

type testSync struct {
	m      *Manager
	lib    *kb.Library
	dir    string
	audits []string
}

func newTestSync(t *testing.T, api string) *testSync {
	t.Helper()
	ts := &testSync{dir: t.TempDir()}
	kbRoot := filepath.Join(ts.dir, "kb")
	if _, err := kb.Ensure(kbRoot); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	lib, err := kb.Open(kbRoot)
	if err != nil {
		t.Fatal(err)
	}
	ts.lib = lib
	m, err := New(context.Background(), lib, filepath.Join(ts.dir, "kb-source"), func(action, note string) error {
		ts.audits = append(ts.audits, action+" "+note)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	m.APIBase = api
	m.sleep = func(context.Context, time.Duration) error { return nil }
	ts.m = m
	return ts
}

func (ts *testSync) sync(t *testing.T, cfg Config) *Result {
	t.Helper()
	if err := ts.m.Sync(cfg, ""); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	ts.m.Wait()
	status := ts.m.Status()
	if status.Running {
		t.Fatal("the pass is still running after Wait")
	}
	if status.State.LastResult == nil {
		t.Fatal("no result after the pass")
	}
	return status.State.LastResult
}

func (ts *testSync) remoteFile(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(ts.lib.RemoteDirPath(), name))
	if err != nil {
		t.Fatalf("read remote %s: %v", name, err)
	}
	return string(data)
}

func sourceConfig(repo string) Config {
	return Config{Repo: repo, Ref: "main", Interval: 6 * time.Hour}
}

func TestSyncAddsEntriesIntoRemoteLayer(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{
		"entries/kb001.json": entryJSON("kb001", "first"),
		"README.md":          "not a knowledge entry",
	})
	ts := newTestSync(t, f.server.URL)
	res := ts.sync(t, sourceConfig("acme/kb"))
	if res.Status != StatusSynced || res.Added != 1 {
		t.Fatalf("result = %+v", res)
	}
	if !strings.Contains(ts.remoteFile(t, "kb001.json"), "first") {
		t.Fatal("remote entry content not applied")
	}
	// The entry is visible through the merged library, with the remote origin.
	var found bool
	for _, e := range ts.lib.Entries() {
		if e.ID == "kb001" {
			found = true
			if e.Origin() != kb.OriginRemote {
				t.Fatalf("origin = %s, want remote", e.Origin())
			}
		}
	}
	if !found {
		t.Fatal("synced entry not visible in the library")
	}
	if len(ts.audits) != 1 || !strings.Contains(ts.audits[0], Action) {
		t.Fatalf("audits = %v", ts.audits)
	}
}

func TestSyncUnchangedCommitOnlyMovesTheCheckTime(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"entries/kb001.json": entryJSON("kb001", "first")})
	ts := newTestSync(t, f.server.URL)
	ts.sync(t, sourceConfig("acme/kb"))
	_, tarballsAfterFirst := f.counts()
	res := ts.sync(t, sourceConfig("acme/kb"))
	if res.Status != StatusUnchanged {
		t.Fatalf("second pass = %+v", res)
	}
	_, tarballsAfterSecond := f.counts()
	if tarballsAfterSecond != tarballsAfterFirst {
		t.Fatal("unchanged head downloaded a second tarball")
	}
}

func TestSyncAppliesUpdatesAndUpstreamDeletions(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{
		"entries/kb001.json": entryJSON("kb001", "first"),
		"entries/kb002.json": entryJSON("kb002", "first"),
	})
	ts := newTestSync(t, f.server.URL)
	ts.sync(t, sourceConfig("acme/kb"))
	f.addCommit("c2", map[string]string{
		"entries/kb001.json": entryJSON("kb001", "second"),
	})
	res := ts.sync(t, sourceConfig("acme/kb"))
	if res.Updated != 1 || res.Deleted != 1 {
		t.Fatalf("result = %+v", res)
	}
	if !strings.Contains(ts.remoteFile(t, "kb001.json"), "second") {
		t.Fatal("update not applied")
	}
	if _, err := os.Stat(filepath.Join(ts.lib.RemoteDirPath(), "kb002.json")); !os.IsNotExist(err) {
		t.Fatal("upstream-deleted entry still on disk")
	}
}

func TestSyncNeverOverwritesOperatorEditedRemoteFile(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"entries/kb001.json": entryJSON("kb001", "first")})
	ts := newTestSync(t, f.server.URL)
	ts.sync(t, sourceConfig("acme/kb"))
	// An operator hand-edits the synced file on disk.
	edited := entryJSON("kb001", "hand-edited")
	if err := os.WriteFile(filepath.Join(ts.lib.RemoteDirPath(), "kb001.json"), []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	f.addCommit("c2", map[string]string{"entries/kb001.json": entryJSON("kb001", "second")})
	res := ts.sync(t, sourceConfig("acme/kb"))
	if res.Skipped != 1 {
		t.Fatalf("edited file was not skipped: %+v", res)
	}
	if got := ts.remoteFile(t, "kb001.json"); !strings.Contains(got, "hand-edited") {
		t.Fatal("operator edit was overwritten")
	}
}

func TestSyncValidationFailureLeavesRemoteUntouched(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"entries/kb001.json": entryJSON("kb001", "first")})
	ts := newTestSync(t, f.server.URL)
	ts.sync(t, sourceConfig("acme/kb"))
	// A later commit carries an entry missing the required detail field: the
	// whole batch must fail, leaving the previously synced set intact.
	f.addCommit("c2", map[string]string{
		"entries/kb001.json": entryJSON("kb001", "second"),
		"entries/bad.json":   `{"id":"bad","title":"t","description":"d"}`,
	})
	res := ts.sync(t, sourceConfig("acme/kb"))
	if res.Status != StatusFailed {
		t.Fatalf("result = %+v", res)
	}
	if !strings.Contains(ts.remoteFile(t, "kb001.json"), "first") {
		t.Fatal("failed batch changed the remote layer")
	}
}

func TestInstanceOverrideBeatsSyncedEntry(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"entries/kb001.json": entryJSON("kb001", "remote")})
	ts := newTestSync(t, f.server.URL)
	ts.sync(t, sourceConfig("acme/kb"))
	// Publish an instance override of the same id directly into entries/.
	override := entryJSON("kb001", "instance")
	if err := os.WriteFile(filepath.Join(filepath.Dir(ts.lib.RemoteDirPath()), "entries", "kb001.json"), []byte(override), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ts.lib.Reload(); err != nil {
		t.Fatal(err)
	}
	for _, e := range ts.lib.Entries() {
		if e.ID == "kb001" {
			if e.Origin() != kb.OriginInstance || !strings.Contains(e.Detail, "instance") {
				t.Fatalf("override did not win: origin=%s detail=%s", e.Origin(), e.Detail)
			}
			return
		}
	}
	t.Fatal("kb001 not found")
}

func TestRollbackAppliesPreviousCommit(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"entries/kb001.json": entryJSON("kb001", "first")})
	ts := newTestSync(t, f.server.URL)
	ts.sync(t, sourceConfig("acme/kb"))
	f.addCommit("c2", map[string]string{"entries/kb001.json": entryJSON("kb001", "second")})
	ts.sync(t, sourceConfig("acme/kb"))
	previous, err := ts.m.Rollback(sourceConfig("acme/kb"))
	if err != nil {
		t.Fatal(err)
	}
	ts.m.Wait()
	if previous != "c1" {
		t.Fatalf("rollback target = %s, want c1", previous)
	}
	if !strings.Contains(ts.remoteFile(t, "kb001.json"), "first") {
		t.Fatal("rollback did not restore the previous commit")
	}
	// The head is still c2, so the next automatic check does not undo it.
	res := ts.sync(t, sourceConfig("acme/kb"))
	if res.Status != StatusUnchanged {
		t.Fatalf("check after rollback = %+v", res)
	}
}

func TestConcurrentSyncIsRefused(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"entries/kb001.json": entryJSON("kb001", "first")})
	f.gate = &gate{started: make(chan struct{}), release: make(chan struct{})}
	ts := newTestSync(t, f.server.URL)
	cfg := sourceConfig("acme/kb")
	if err := ts.m.Sync(cfg, ""); err != nil {
		t.Fatal(err)
	}
	<-f.gate.started
	if err := ts.m.Sync(cfg, ""); err != ErrRunning {
		t.Fatalf("second sync = %v, want ErrRunning", err)
	}
	close(f.gate.release)
	ts.m.Wait()
}

func TestCancelStopsThePassAndNothingLands(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"entries/kb001.json": entryJSON("kb001", "first")})
	f.gate = &gate{started: make(chan struct{}), release: make(chan struct{})}
	ts := newTestSync(t, f.server.URL)
	if err := ts.m.Sync(sourceConfig("acme/kb"), ""); err != nil {
		t.Fatal(err)
	}
	<-f.gate.started
	if !ts.m.Cancel() {
		t.Fatal("Cancel returned false")
	}
	close(f.gate.release)
	ts.m.Wait()
	if _, err := os.Stat(filepath.Join(ts.lib.RemoteDirPath(), "kb001.json")); !os.IsNotExist(err) {
		t.Fatal("canceled pass still wrote an entry")
	}
}

func TestCorruptManifestRefusesSync(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"entries/kb001.json": entryJSON("kb001", "first")})
	ts := newTestSync(t, f.server.URL)
	if err := os.MkdirAll(filepath.Join(ts.dir, "kb-source"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ts.dir, "kb-source", "state.json"), []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A fresh manager loads the corrupt manifest on construction: it returns a
	// usable manager and the error, so every pass refuses until the file is
	// repaired rather than treating owned files as unowned.
	m, err := New(context.Background(), ts.lib, filepath.Join(ts.dir, "kb-source"), nil)
	if err == nil || m == nil {
		t.Fatalf("New: err=%v m=%v", err, m)
	}
	m.APIBase = f.server.URL
	if err := m.Sync(sourceConfig("acme/kb"), ""); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if m.Status().State.LastResult.Status != StatusFailed {
		t.Fatalf("result = %+v", m.Status().State.LastResult)
	}
	if _, err := os.Stat(filepath.Join(ts.lib.RemoteDirPath(), "kb001.json")); !os.IsNotExist(err) {
		t.Fatal("sync with a corrupt manifest touched the library")
	}
}

func TestDue(t *testing.T) {
	now := time.Now()
	if due(State{LastCheckAt: now}, 0, now.Add(time.Hour)) {
		t.Fatal("interval 0 must disable the timer")
	}
	if !due(State{}, time.Hour, now) {
		t.Fatal("a zero last-check must be due")
	}
	if due(State{LastCheckAt: now}, time.Hour, now.Add(30*time.Minute)) {
		t.Fatal("not due before the interval")
	}
	if !due(State{LastCheckAt: now}, time.Hour, now.Add(2*time.Hour)) {
		t.Fatal("due after the interval")
	}
	// A failed pass retries on the backoff schedule, not the interval.
	failed := State{LastCheckAt: now, ConsecutiveFailures: 1, LastResult: &Result{Status: StatusFailed}}
	if due(failed, time.Hour, now.Add(30*time.Second)) || !due(failed, time.Hour, now.Add(time.Minute)) {
		t.Fatal("first failure retries after one minute")
	}
}

func TestMapArchiveRejectsTraversalAndMapsFlatEntries(t *testing.T) {
	// A path with ../ must be rejected outright.
	bad := buildTarball(map[string]string{"entries/../evil.json": entryJSON("evil", "x")})
	if _, err := MapArchive(bad); err == nil {
		t.Fatal("traversal path was accepted")
	}
	// A valid flat entry maps; a nested path is ignored.
	good := buildTarball(map[string]string{
		"entries/kb001.json":    entryJSON("kb001", "x"),
		"entries/nested/x.json": entryJSON("nested", "x"),
		"README.md":             "x",
	})
	targets, err := MapArchive(good)
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 1 || targets[0].Path != "kb001.json" {
		t.Fatalf("targets = %+v", targets)
	}
}

func TestFetchCanonicalMapMatchesRuntimeBytes(t *testing.T) {
	archive := buildTarball(map[string]string{"entries/kb001.json": entryJSON("kb001", "x")})
	entries, err := CanonicalMap(archive)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d", len(entries))
	}
	var e kb.Entry
	if err := json.Unmarshal(entries["kb001.json"], &e); err != nil {
		t.Fatal(err)
	}
	if e.ID != "kb001" || !strings.Contains(e.Detail, "x") {
		t.Fatalf("entry = %+v", e)
	}
}

func ExampleConfig() {
	_ = Config{Repo: "acme/kb", Ref: "main", Interval: time.Hour}
	fmt.Println("ok")
	// Output: ok
}
