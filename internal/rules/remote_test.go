package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testFinger = `- name: remote-finger
  rule:
    - regexps:
        body:
          - remote-marker
`

const testPOC = `id: remote-poc
info:
  name: Remote POC
  severity: info
finger:
  - remote-finger
http:
  - method: GET
    path:
      - "{{BaseURL}}/"
`

func TestParseFileHoldsSyncedFilesToTheImportRules(t *testing.T) {
	if _, err := ParseFile("fingers/web/a.yaml", []byte(testFinger)); err != nil {
		t.Fatalf("valid fingerprint file rejected: %v", err)
	}
	if _, err := ParseFile("pocs/remote-poc.yaml", []byte(testPOC)); err != nil {
		t.Fatalf("valid POC rejected: %v", err)
	}
	if _, err := ParseFile("fingers/web/a.yaml", []byte("- name: x\n")); err == nil {
		t.Fatal("a fingerprint without a rule must be rejected")
	}
	if _, err := ParseFile("pocs/bad.yaml", []byte("id: has spaces\n")); err == nil {
		t.Fatal("a POC without a usable id must be rejected")
	}
	if _, err := ParseFile("../outside.yaml", []byte(testFinger)); err == nil {
		t.Fatal("a path outside the library must be rejected")
	}
}

func TestApplyRemoteWritesAndRemovesAsOneBatch(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	if err := store.ApplyRemote(map[string][]byte{
		"fingers/web/remote.yaml": []byte(testFinger),
		"pocs/remote-poc.yaml":    []byte(testPOC),
	}, nil); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"fingers/web/remote.yaml", "pocs/remote-poc.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(path))); err != nil {
			t.Fatalf("%s not written: %v", path, err)
		}
	}

	rows, err := store.InstanceFiles()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2 (%+v)", len(rows), rows)
	}

	if err := store.ApplyRemote(nil, []string{"fingers/web/remote.yaml"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "fingers", "web", "remote.yaml")); !os.IsNotExist(err) {
		t.Fatalf("removed file still exists: %v", err)
	}
}

// A path the library would reject fails the whole call before any file is
// touched: the caller's validated batch is all-or-nothing on the way in.
func TestApplyRemoteValidatesEveryPathBeforeWriting(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	err := store.ApplyRemote(map[string][]byte{
		"fingers/web/ok.yaml": []byte(testFinger),
		"../escape.yaml":      []byte(testFinger),
	}, nil)
	if err == nil {
		t.Fatal("an escaping path must be rejected")
	}
	if _, statErr := os.Stat(filepath.Join(dir, "fingers", "web", "ok.yaml")); !os.IsNotExist(statErr) {
		t.Fatalf("the valid file landed despite the invalid batch: %v", statErr)
	}
}

func TestApplyRemoteDoesNotTouchTheNodeReport(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	state := filepath.Join(dir, NodeDir, nodeState)
	if err := os.MkdirAll(filepath.Dir(state), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state, []byte(`{"brick":2}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.ApplyRemote(map[string][]byte{"fingers/web/a.yaml": []byte(testFinger)}, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(state)
	if err != nil || !strings.Contains(string(data), `"brick":2`) {
		t.Fatalf("node state changed: %q, %v", data, err)
	}
}
