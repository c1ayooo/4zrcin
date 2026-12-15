package rulesource

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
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

	"github.com/c1ayooo/4zrcin/internal/rules"
)

func fingerFile(name string) string {
	return fingerRule(name, name)
}

// fingerRule keeps the fingerprint's name while changing its content, which is
// how a real upstream update looks (the identity stays, the rule moves).
func fingerRule(name, marker string) string {
	return fmt.Sprintf("- name: %s\n  rule:\n    - regexps:\n        body:\n          - %s-marker\n", name, marker)
}

func pocFile(id, finger string) string {
	return fmt.Sprintf("id: %s\ninfo:\n  name: %s\n  severity: info\nfinger:\n  - %s\nhttp:\n  - method: GET\n    path:\n      - \"{{BaseURL}}/\"\n", id, id, finger)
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
			Name: "acme-rules-abc123/" + name, Mode: 0o644,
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
	t  *testing.T
	mu sync.Mutex
	// commits is oldest first; the newest is the ref's head.
	commits []string
	trees   map[string]map[string]string
	gate    *gate
	// rateLimitTarballs makes the next N tarball requests answer 429 with a
	// one-second Retry-After.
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

func (f *fakeGitHub) latest() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.commits) == 0 {
		return ""
	}
	return f.commits[len(f.commits)-1]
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
	lib    *rules.Store
	dir    string
	audits []string
}

func newTestSync(t *testing.T, api string) *testSync {
	t.Helper()
	ts := &testSync{dir: t.TempDir()}
	ts.lib = rules.New(filepath.Join(ts.dir, "rules"))
	m, err := New(context.Background(), ts.lib, filepath.Join(ts.dir, "rules-source"), func(action, note string) error {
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

func (ts *testSync) sync(t *testing.T, cfg Config, target string) *Result {
	t.Helper()
	if err := ts.m.Sync(cfg, target); err != nil {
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

func (ts *testSync) read(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(ts.lib.Dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}

func (ts *testSync) exists(rel string) bool {
	_, err := os.Stat(filepath.Join(ts.lib.Dir, filepath.FromSlash(rel)))
	return err == nil
}

func (ts *testSync) write(t *testing.T, rel, content string) {
	t.Helper()
	full := filepath.Join(ts.lib.Dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func sourceConfig(repo string) Config {
	return Config{Repo: repo, Ref: "main", Interval: 6 * time.Hour}
}

func TestSyncAddsMappedFingersAndPOCs(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{
		"fingers/http/web.yaml": fingerFile("remote-finger"),
		"neutron/web/poc.yml":   pocFile("remote-poc", "remote-finger"),
		"README.md":             "not a rule",
		"port.yaml":             "not a rule",
		"fingers.json":          "{}",
	})
	ts := newTestSync(t, f.server.URL)
	res := ts.sync(t, sourceConfig("acme/rules"), "")
	if res.Status != "synced" || res.Added != 2 || res.Updated != 0 || res.Deleted != 0 || res.Skipped != 0 {
		t.Fatalf("result = %+v", res)
	}
	if got := ts.read(t, "fingers/http/web.yaml"); got != fingerFile("remote-finger") {
		t.Fatalf("finger content = %q", got)
	}
	if got := ts.read(t, "pocs/remote-poc.yaml"); got != pocFile("remote-poc", "remote-finger") {
		t.Fatalf("poc content = %q", got)
	}
	state := ts.m.Status().State
	if state.Commit != "c1" || state.PreviousCommit != "" || state.Repo != "acme/rules" {
		t.Fatalf("state = %+v", state)
	}
	if len(ts.audits) != 1 || !strings.Contains(ts.audits[0], "新增 2") {
		t.Fatalf("audits = %v", ts.audits)
	}
}

func TestSyncUnchangedCommitOnlyMovesTheCheckTime(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"fingers/http/web.yaml": fingerFile("remote-finger")})
	ts := newTestSync(t, f.server.URL)
	cfg := sourceConfig("acme/rules")
	if res := ts.sync(t, cfg, ""); res.Status != "synced" {
		t.Fatalf("first result = %+v", res)
	}
	before := ts.m.Status().State.LastCheckAt
	time.Sleep(2 * time.Millisecond)
	res := ts.sync(t, cfg, "")
	if res.Status != "unchanged" {
		t.Fatalf("second result = %+v", res)
	}
	if _, tarballs := f.counts(); tarballs != 1 {
		t.Fatalf("tarball calls = %d, want 1", tarballs)
	}
	if !ts.m.Status().State.LastCheckAt.After(before) {
		t.Fatal("the check time did not move")
	}
}

func TestSyncAppliesUpdatesAndUpstreamDeletions(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{
		"fingers/http/web.yaml": fingerFile("remote-finger"),
		"neutron/web/poc.yml":   pocFile("remote-poc", "remote-finger"),
	})
	ts := newTestSync(t, f.server.URL)
	cfg := sourceConfig("acme/rules")
	ts.sync(t, cfg, "")

	f.addCommit("c2", map[string]string{
		"fingers/http/web.yaml": fingerFile("remote-finger-v2"),
		"neutron/web/poc2.yml":  pocFile("remote-poc2", "remote-finger-v2"),
	})
	res := ts.sync(t, cfg, "")
	if res.Status != "synced" || res.Added != 1 || res.Updated != 1 || res.Deleted != 1 {
		t.Fatalf("result = %+v", res)
	}
	if ts.exists("pocs/remote-poc.yaml") {
		t.Fatal("the upstream-deleted POC still exists")
	}
	if !ts.exists("pocs/remote-poc2.yaml") {
		t.Fatal("the new POC did not land")
	}
	if got := ts.read(t, "fingers/http/web.yaml"); got != fingerFile("remote-finger-v2") {
		t.Fatalf("updated finger = %q", got)
	}
	state := ts.m.Status().State
	if state.Commit != "c2" || state.PreviousCommit != "c1" {
		t.Fatalf("state = %+v", state)
	}
}

func TestSyncNeverOverwritesOrDeletesHandwrittenRules(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{
		"fingers/http/web.yaml": fingerFile("remote-finger"),
		"neutron/web/poc.yml":   pocFile("remote-poc", "remote-finger"),
	})
	ts := newTestSync(t, f.server.URL)
	handFinger := fingerFile("remote-finger")
	handPOC := pocFile("remote-poc", "remote-finger")
	ts.write(t, "fingers/custom/hand.yaml", handFinger)
	ts.write(t, "pocs/hand.yaml", handPOC)

	res := ts.sync(t, sourceConfig("acme/rules"), "")
	if res.Status != "synced" || res.Skipped != 2 || res.Added != 0 {
		t.Fatalf("result = %+v", res)
	}
	if ts.exists("fingers/http/web.yaml") || ts.exists("pocs/remote-poc.yaml") {
		t.Fatal("a conflicting target landed")
	}
	if got := ts.read(t, "fingers/custom/hand.yaml"); got != handFinger {
		t.Fatalf("handwritten fingerprint changed: %q", got)
	}
	if got := ts.read(t, "pocs/hand.yaml"); got != handPOC {
		t.Fatalf("handwritten POC changed: %q", got)
	}
	if len(res.SkippedFiles) != 2 {
		t.Fatalf("skipped files = %+v", res.SkippedFiles)
	}
	for _, skip := range res.SkippedFiles {
		if !strings.Contains(skip.Reason, "hand") {
			t.Fatalf("skip %+v does not name the owner", skip)
		}
	}
}

func TestSyncSkipsAHandwrittenFileAtTheExactDestination(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"fingers/http/web.yaml": fingerFile("remote-finger")})
	ts := newTestSync(t, f.server.URL)
	hand := fingerFile("operator-finger")
	ts.write(t, "fingers/http/web.yaml", hand)
	res := ts.sync(t, sourceConfig("acme/rules"), "")
	if res.Status != "synced" || res.Skipped != 1 {
		t.Fatalf("result = %+v", res)
	}
	if got := ts.read(t, "fingers/http/web.yaml"); got != hand {
		t.Fatalf("the handwritten file was overwritten: %q", got)
	}
}

// One invalid file fails the whole batch: no new file lands, and no deletion
// from the same commit is applied either.
func TestSyncValidationFailureLeavesTheLibraryUntouched(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{
		"fingers/http/web.yaml": fingerFile("remote-finger"),
		"neutron/web/poc.yml":   pocFile("remote-poc", "remote-finger"),
	})
	ts := newTestSync(t, f.server.URL)
	cfg := sourceConfig("acme/rules")
	ts.sync(t, cfg, "")

	f.addCommit("c2", map[string]string{
		"fingers/http/web.yaml": fingerFile("remote-finger-v2"),
		"fingers/http/bad.yaml": "- name: no-rule\n",
	})
	res := ts.sync(t, cfg, "")
	if res.Status != "failed" || !strings.Contains(res.Error, "fingers/http/bad.yaml") {
		t.Fatalf("result = %+v", res)
	}
	if res.Added != 0 || res.Updated != 0 || res.Deleted != 0 {
		t.Fatalf("a failed batch reported changes: %+v", res)
	}
	if ts.exists("fingers/http/bad.yaml") {
		t.Fatal("the invalid file landed")
	}
	if got := ts.read(t, "fingers/http/web.yaml"); got != fingerFile("remote-finger") {
		t.Fatalf("the valid file changed in a failed batch: %q", got)
	}
	if !ts.exists("pocs/remote-poc.yaml") {
		t.Fatal("the failed batch deleted the previous commit's POC")
	}
	if state := ts.m.Status().State; state.Commit != "c1" {
		t.Fatalf("commit moved on a failed batch: %+v", state)
	}
}

// A synced file the operator edited is released: never overwritten, never
// deleted, even when upstream changes or removes it.
func TestSyncReleasesOperatorEditedFiles(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"fingers/http/web.yaml": fingerFile("remote-finger")})
	ts := newTestSync(t, f.server.URL)
	cfg := sourceConfig("acme/rules")
	ts.sync(t, cfg, "")

	edited := fingerFile("operator-edit")
	ts.write(t, "fingers/http/web.yaml", edited)

	f.addCommit("c2", map[string]string{
		"fingers/http/web.yaml": fingerFile("remote-finger-v2"),
		"neutron/web/poc.yml":   pocFile("remote-poc", "remote-finger-v2"),
	})
	res := ts.sync(t, cfg, "")
	if res.Status != "synced" || res.Skipped != 1 || res.Added != 1 {
		t.Fatalf("result = %+v", res)
	}
	if got := ts.read(t, "fingers/http/web.yaml"); got != edited {
		t.Fatalf("the operator's edit was overwritten: %q", got)
	}
	state := ts.m.Status().State
	for _, file := range state.Files {
		if file.Path == "fingers/http/web.yaml" {
			t.Fatalf("the released file is still in the manifest: %+v", state.Files)
		}
	}

	f.addCommit("c3", map[string]string{
		"neutron/web/poc.yml": pocFile("remote-poc", "remote-finger-v2"),
	})
	ts.sync(t, cfg, "")
	if got := ts.read(t, "fingers/http/web.yaml"); got != edited {
		t.Fatalf("a later sync deleted or changed the released file: %q", got)
	}
}

// A target that conflicts with a handwritten file is skipped, but the file
// stays in the manifest. Otherwise it would look handwritten forever and a
// later upstream update would never reach it, even after the conflict is gone.
func TestConflictKeepsOwnershipForLaterUpdates(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"fingers/http/a.yaml": fingerFile("shared")})
	ts := newTestSync(t, f.server.URL)
	cfg := sourceConfig("acme/rules")
	ts.sync(t, cfg, "")

	// The operator adds a handwritten rule with the same fingerprint name.
	ts.write(t, "fingers/custom/hand.yaml", fingerFile("shared"))
	f.addCommit("c2", map[string]string{"fingers/http/a.yaml": fingerRule("shared", "v2")})
	res := ts.sync(t, cfg, "")
	if res.Status != "synced" || res.Skipped != 1 {
		t.Fatalf("conflict result = %+v", res)
	}
	if got := ts.read(t, "fingers/http/a.yaml"); got != fingerFile("shared") {
		t.Fatalf("the conflicted file was overwritten: %q", got)
	}
	manifest := false
	for _, file := range ts.m.Status().State.Files {
		if file.Path == "fingers/http/a.yaml" {
			manifest = true
		}
	}
	if !manifest {
		t.Fatalf("the conflicted file lost ownership: %+v", ts.m.Status().State.Files)
	}

	// The operator removes the conflicting handwritten file; a new upstream
	// commit now reaches the still-owned file.
	if err := os.Remove(filepath.Join(ts.lib.Dir, "fingers", "custom", "hand.yaml")); err != nil {
		t.Fatal(err)
	}
	f.addCommit("c3", map[string]string{"fingers/http/a.yaml": fingerRule("shared", "v3")})
	res = ts.sync(t, cfg, "")
	if res.Status != "synced" || res.Updated != 1 {
		t.Fatalf("recovery result = %+v", res)
	}
	if got := ts.read(t, "fingers/http/a.yaml"); got != fingerRule("shared", "v3") {
		t.Fatalf("the recovered file = %q", got)
	}
}

func TestSyncRollbackAppliesThePreviousCommit(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"fingers/http/web.yaml": fingerFile("one")})
	ts := newTestSync(t, f.server.URL)
	cfg := sourceConfig("acme/rules")
	ts.sync(t, cfg, "")

	f.addCommit("c2", map[string]string{"fingers/http/web.yaml": fingerFile("two")})
	ts.sync(t, cfg, "")
	if got := ts.read(t, "fingers/http/web.yaml"); got != fingerFile("two") {
		t.Fatalf("content before rollback = %q", got)
	}

	previous := ts.m.Status().State.PreviousCommit
	if previous != "c1" {
		t.Fatalf("previous commit = %q", previous)
	}
	res := ts.sync(t, cfg, previous)
	if res.Status != "synced" || res.Rollback != "c1" {
		t.Fatalf("rollback result = %+v", res)
	}
	if got := ts.read(t, "fingers/http/web.yaml"); got != fingerFile("one") {
		t.Fatalf("content after rollback = %q", got)
	}
	state := ts.m.Status().State
	if state.Commit != "c1" || state.PreviousCommit != "c2" {
		t.Fatalf("state after rollback = %+v", state)
	}
}

// A rollback returns to the previous commit, but the remote head is still the
// newer one. The next automatic check must compare against the head it last
// saw, not the applied commit, or the rollback would be undone immediately.
func TestRollbackIsNotUndoneByTheNextCheck(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"fingers/http/web.yaml": fingerFile("one")})
	ts := newTestSync(t, f.server.URL)
	cfg := sourceConfig("acme/rules")
	ts.sync(t, cfg, "")
	f.addCommit("c2", map[string]string{"fingers/http/web.yaml": fingerFile("two")})
	ts.sync(t, cfg, "")
	previous := ts.m.Status().State.PreviousCommit
	if previous != "c1" {
		t.Fatalf("previous commit = %q", previous)
	}
	if res := ts.sync(t, cfg, previous); res.Status != "synced" {
		t.Fatalf("rollback = %+v", res)
	}

	// The remote head is still c2. A check sees no new head and leaves the
	// rolled-back tree alone.
	res := ts.sync(t, cfg, "")
	if res.Status != "unchanged" {
		t.Fatalf("check after rollback = %+v", res)
	}
	if got := ts.read(t, "fingers/http/web.yaml"); got != fingerFile("one") {
		t.Fatalf("the rollback was undone: %q", got)
	}

	// A genuinely new head applies normally and the previous applied commit
	// (the rolled-back one) becomes the rollback target.
	f.addCommit("c3", map[string]string{"fingers/http/web.yaml": fingerFile("three")})
	res = ts.sync(t, cfg, "")
	if res.Status != "synced" {
		t.Fatalf("new head = %+v", res)
	}
	if got := ts.read(t, "fingers/http/web.yaml"); got != fingerFile("three") {
		t.Fatalf("content after the new head = %q", got)
	}
	state := ts.m.Status().State
	if state.Commit != "c3" || state.PreviousCommit != "c1" || state.Head != "c3" {
		t.Fatalf("state = %+v", state)
	}
}

func TestConcurrentSyncIsRefused(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"fingers/http/web.yaml": fingerFile("remote-finger")})
	f.gate = &gate{started: make(chan struct{}), release: make(chan struct{})}
	ts := newTestSync(t, f.server.URL)
	cfg := sourceConfig("acme/rules")
	if err := ts.m.Sync(cfg, ""); err != nil {
		t.Fatal(err)
	}
	<-f.gate.started
	if err := ts.m.Sync(cfg, ""); !errors.Is(err, ErrRunning) {
		t.Fatalf("second Sync = %v, want ErrRunning", err)
	}
	close(f.gate.release)
	ts.m.Wait()
	if res := ts.m.Status().State.LastResult; res == nil || res.Status != "synced" {
		t.Fatalf("result = %+v", res)
	}
}

func TestCancelStopsThePassAndNothingLands(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"fingers/http/web.yaml": fingerFile("remote-finger")})
	f.gate = &gate{started: make(chan struct{}), release: make(chan struct{})}
	ts := newTestSync(t, f.server.URL)
	if err := ts.m.Sync(sourceConfig("acme/rules"), ""); err != nil {
		t.Fatal(err)
	}
	<-f.gate.started
	if !ts.m.Cancel() {
		t.Fatal("Cancel reported no running pass")
	}
	ts.m.Wait()
	res := ts.m.Status().State.LastResult
	if res == nil || res.Status != "canceled" || res.Error != "已取消" {
		t.Fatalf("result = %+v", res)
	}
	if ts.exists("fingers/http/web.yaml") {
		t.Fatal("a canceled pass wrote a file")
	}
	if ts.m.Cancel() {
		t.Fatal("Cancel after the pass reported success")
	}
}

func TestRateLimitIsVisibleInTheResult(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"fingers/http/web.yaml": fingerFile("remote-finger")})
	f.rateLimitTarballs = 1
	ts := newTestSync(t, f.server.URL)
	res := ts.sync(t, sourceConfig("acme/rules"), "")
	if res.Status != "synced" {
		t.Fatalf("result = %+v", res)
	}
	if !strings.Contains(res.Note, "限速") || !strings.Contains(res.Note, "1 秒") {
		t.Fatalf("note = %q", res.Note)
	}
	if _, tarballs := f.counts(); tarballs != 2 {
		t.Fatalf("tarball calls = %d, want 2", tarballs)
	}
}

func TestRepoChangeReleasesOldFilesInsteadOfDeletingThem(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"fingers/http/web.yaml": fingerFile("from-a")})
	ts := newTestSync(t, f.server.URL)
	ts.sync(t, sourceConfig("acme/rules"), "")

	f.addCommit("c2", map[string]string{"fingers/http/other.yaml": fingerFile("from-b")})
	res := ts.sync(t, sourceConfig("acme/other"), "")
	if res.Status != "synced" || res.Added != 1 || res.Skipped != 1 {
		t.Fatalf("result = %+v", res)
	}
	if !strings.Contains(res.Note, "仓库已更换") {
		t.Fatalf("note = %q", res.Note)
	}
	if got := ts.read(t, "fingers/http/web.yaml"); got != fingerFile("from-a") {
		t.Fatalf("the old repository's file was deleted or changed: %q", got)
	}
	if got := ts.read(t, "fingers/http/other.yaml"); got != fingerFile("from-b") {
		t.Fatalf("content = %q", got)
	}
	if state := ts.m.Status().State; state.Repo != "acme/other" || len(state.Files) != 1 ||
		state.Files[0].Path != "fingers/http/other.yaml" {
		t.Fatalf("state = %+v", state)
	}
}

func TestCorruptManifestRefusesSyncWithoutTouchingAnything(t *testing.T) {
	dir := t.TempDir()
	lib := rules.New(filepath.Join(dir, "rules"))
	stateDir := filepath.Join(dir, "rules-source")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, stateFileName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := New(context.Background(), lib, stateDir, nil)
	if err == nil || !strings.Contains(err.Error(), "同步清单无法读取") {
		t.Fatalf("New error = %v", err)
	}
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"fingers/http/web.yaml": fingerFile("remote-finger")})
	m.APIBase = f.server.URL
	if err := m.Sync(sourceConfig("acme/rules"), ""); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	res := m.Status().State.LastResult
	if res == nil || res.Status != "failed" || !strings.Contains(res.Error, "同步清单无法读取") {
		t.Fatalf("result = %+v", res)
	}
	if commits, _ := f.counts(); commits != 0 {
		t.Fatalf("a corrupt manifest still called GitHub: %d commit requests", commits)
	}
}

// A private repository answers 404 to an unauthenticated request; the same
// request with the saved token gets the tree. The failure names the token.
func TestSyncPrivateRepoNeedsTheSavedToken(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"fingers/http/web.yaml": fingerFile("private")})
	wrapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			http.NotFound(w, r)
			return
		}
		f.serve(w, r)
	}))
	defer wrapped.Close()

	ts := newTestSync(t, wrapped.URL)
	cfg := sourceConfig("acme/private")
	res := ts.sync(t, cfg, "")
	if res.Status != "failed" || !strings.Contains(res.Error, "私有仓需要令牌") {
		t.Fatalf("without a token: %+v", res)
	}
	if ts.exists("fingers/http/web.yaml") {
		t.Fatal("an unauthenticated sync wrote a file")
	}

	cfg.Token = "secret"
	res = ts.sync(t, cfg, "")
	if res.Status != "synced" || res.Added != 1 {
		t.Fatalf("with the token: %+v", res)
	}
	if !ts.exists("fingers/http/web.yaml") {
		t.Fatal("the authenticated sync did not write the tree")
	}
}

func TestDue(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if !due(State{}, 6*time.Hour, now) {
		t.Fatal("a never-checked source is due")
	}
	if due(State{LastCheckAt: now.Add(-5 * time.Hour)}, 6*time.Hour, now) {
		t.Fatal("a five-hour-old check is not due at six hours")
	}
	if !due(State{LastCheckAt: now.Add(-6 * time.Hour)}, 6*time.Hour, now) {
		t.Fatal("a six-hour-old check is due")
	}
	if due(State{LastCheckAt: now.Add(-1000 * time.Hour)}, 0, now) {
		t.Fatal("interval 0 disables the automatic check")
	}
}

// 复现：失败后不再等满一个间隔；按 1、2、5、10、15 分钟退避重试，连续失败次数
// 记在状态里。成功一次清零。
func TestFailureBackoffRetriesBeforeTheInterval(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	failed := func(failures int) State {
		return State{LastCheckAt: now, ConsecutiveFailures: failures, LastResult: &Result{Status: StatusFailed}}
	}
	if due(failed(1), 6*time.Hour, now.Add(30*time.Second)) {
		t.Fatal("第一次失败后不到 1 分钟不该重试")
	}
	if !due(failed(1), 6*time.Hour, now.Add(time.Minute)) {
		t.Fatal("第一次失败后 1 分钟应当重试")
	}
	if due(failed(3), 6*time.Hour, now.Add(4*time.Minute)) || !due(failed(3), 6*time.Hour, now.Add(5*time.Minute)) {
		t.Fatal("第三次失败后 5 分钟应当重试")
	}
	if due(failed(9), 6*time.Hour, now.Add(14*time.Minute)) || !due(failed(9), 6*time.Hour, now.Add(15*time.Minute)) {
		t.Fatal("连续失败最多退到 15 分钟")
	}
	ok := State{LastCheckAt: now, LastResult: &Result{Status: StatusUnchanged}}
	if due(ok, 10*time.Minute, now.Add(9*time.Minute)) || !due(ok, 10*time.Minute, now.Add(10*time.Minute)) {
		t.Fatal("成功的一轮仍按间隔走")
	}
}

func TestConsecutiveFailuresCountUpAndReset(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{"fingers/http/web.yaml": fingerFile("remote-finger")})
	wrapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" {
			http.NotFound(w, r)
			return
		}
		f.serve(w, r)
	}))
	defer wrapped.Close()
	ts := newTestSync(t, wrapped.URL)
	for i := 1; i <= 2; i++ {
		res := ts.sync(t, sourceConfig("acme/private"), "")
		if res.Status != StatusFailed {
			t.Fatalf("pass %d: %+v", i, res)
		}
		if got := ts.m.Status().State.ConsecutiveFailures; got != i {
			t.Fatalf("after %d failures the count = %d", i, got)
		}
	}
	ok := sourceConfig("acme/private")
	ok.Token = "secret"
	res := ts.sync(t, ok, "")
	if res.Status != StatusSynced || ts.m.Status().State.ConsecutiveFailures != 0 {
		t.Fatalf("success should reset the count: %+v count=%d", res, ts.m.Status().State.ConsecutiveFailures)
	}
}

// The templates repository repeats aggregate entries in a split directory
// beside them. The instance layout has one category level, so the split files
// are ignored; duplicate names across the aggregate files are the repository's
// own data and must not fail the batch.
func TestMapTreeIgnoresSplitDirectoriesAndAllowsUpstreamDuplicates(t *testing.T) {
	files, err := mapTree(buildTarball(map[string]string{
		"fingers/http/a.yaml":        fingerFile("same"),
		"fingers/web/b.yaml":         fingerFile("same"),
		"fingers/http/supply/x.yaml": fingerFile("split-only"),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("files = %+v, want the two aggregate files", files)
	}
	for _, file := range files {
		if strings.Contains(file.Source, "supply/") {
			t.Fatalf("a split-directory file was mapped: %+v", file)
		}
	}
}

func TestSyncAppliesUpstreamDuplicateNamesAndKeepsThemOnRepeatedSyncs(t *testing.T) {
	f := newFakeGitHub(t)
	f.addCommit("c1", map[string]string{
		"fingers/http/a.yaml": fingerFile("dup"),
		"fingers/web/b.yaml":  fingerFile("dup"),
	})
	ts := newTestSync(t, f.server.URL)
	cfg := sourceConfig("acme/rules")
	res := ts.sync(t, cfg, "")
	if res.Status != "synced" || res.Added != 2 || res.Skipped != 0 {
		t.Fatalf("first result = %+v", res)
	}
	// On the next commit both are owned and still share the name; the sync must
	// not start treating its own files as conflicts.
	f.addCommit("c2", map[string]string{
		"fingers/http/a.yaml": fingerFile("dup-v2"),
		"fingers/web/b.yaml":  fingerFile("dup-v2"),
	})
	res = ts.sync(t, cfg, "")
	if res.Status != "synced" || res.Updated != 2 || res.Skipped != 0 {
		t.Fatalf("second result = %+v", res)
	}
	if ts.m.Status().State.Commit != "c2" {
		t.Fatalf("state = %+v", ts.m.Status().State)
	}
}
