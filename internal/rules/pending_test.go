package rules

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pendingReadFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func pendingBase(t *testing.T, store *Store) map[string]string {
	t.Helper()
	_, files, err := store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	base := map[string]string{}
	for _, file := range files {
		base[file.Path] = file.Revision
	}
	return base
}

func readSidecarNode(t *testing.T, dir, path string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(path+".json")))
	if err != nil {
		t.Fatal(err)
	}
	var side struct {
		Node string `json:"node"`
	}
	if err := json.Unmarshal(data, &side); err != nil {
		t.Fatal(err)
	}
	return side.Node
}

// A remote rule lands with its sidecar and the returning node in the source
// block; the landing runs the change callback like any console write.
func TestLandingAPendingRuleWritesItsSidecarAndNode(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	changes := 0
	store.SetOnChange(func() { changes++ })
	base := pendingBase(t, store)
	result, err := store.LandGenerated("node-a", []PendingFile{
		{Path: "dicts/gen/remote.txt", Data: []byte("alpha\n")},
		{Path: "dicts/gen/remote.txt.json", Data: []byte(`{"project":"p1","node":"stale"}` + "\n")},
	}, base)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Conflicts) != 0 || len(result.Landed) != 2 {
		t.Fatalf("result = %+v", result)
	}
	if got := pendingReadFile(t, filepath.Join(dir, "dicts", "gen", "remote.txt")); got != "alpha\n" {
		t.Fatalf("rule = %q", got)
	}
	if node := readSidecarNode(t, dir, "dicts/gen/remote.txt"); node != "node-a" {
		t.Fatalf("sidecar node = %q, want the returning node", node)
	}
	if changes != 1 {
		t.Fatalf("changes = %d, want the push trigger once", changes)
	}
}

// A rule without a sidecar gets one naming the returning node.
func TestLandingCreatesAMissingSidecar(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	result, err := store.LandGenerated("node-a", []PendingFile{{Path: "dicts/gen/plain.txt", Data: []byte("alpha\n")}}, pendingBase(t, store))
	if err != nil || len(result.Conflicts) != 0 {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if node := readSidecarNode(t, dir, "dicts/gen/plain.txt"); node != "node-a" {
		t.Fatalf("sidecar node = %q", node)
	}
}

// The operator's version wins when it changed after the snapshot.
func TestLandingRefusesAnOperatorEdit(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	rows, err := store.Put("dicts/gen/shared.txt", "operator\n", "")
	if err != nil {
		t.Fatal(err)
	}
	base := pendingBase(t, store)
	if _, err := store.Put("dicts/gen/shared.txt", "operator changed\n", rows[0].Revision); err != nil {
		t.Fatal(err)
	}
	result, err := store.LandGenerated("node-a", []PendingFile{{Path: "dicts/gen/shared.txt", Data: []byte("remote\n")}}, base)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Conflicts) != 1 || !strings.Contains(result.Conflicts[0].Reason, "控制面版本") {
		t.Fatalf("conflicts = %+v, want the operator-edit refusal", result.Conflicts)
	}
	if got := pendingReadFile(t, filepath.Join(dir, "dicts", "gen", "shared.txt")); got != "operator changed\n" {
		t.Fatalf("operator version = %q", got)
	}
}

// Two nodes rewriting one generated path: the first landing owns it, the
// second is a named conflict even when its base revision is current.
func TestASecondNodeCannotOverwriteTheFirstNodesRule(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	if _, err := store.LandGenerated("node-a", []PendingFile{
		{Path: "dicts/gen/shared.txt", Data: []byte("node a\n")},
	}, pendingBase(t, store)); err != nil {
		t.Fatal(err)
	}
	base := pendingBase(t, store)
	result, err := store.LandGenerated("node-b", []PendingFile{
		{Path: "dicts/gen/shared.txt", Data: []byte("node b\n")},
	}, base)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Conflicts) != 1 || !strings.Contains(result.Conflicts[0].Reason, "node-a") {
		t.Fatalf("conflicts = %+v, want the other-node refusal", result.Conflicts)
	}
	if got := pendingReadFile(t, filepath.Join(dir, "dicts", "gen", "shared.txt")); got != "node a\n" {
		t.Fatalf("first node's version = %q", got)
	}
}

// The same node may update its own entry again.
func TestTheSameNodeMayUpdateItsOwnRule(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	if _, err := store.LandGenerated("node-a", []PendingFile{{Path: "dicts/gen/shared.txt", Data: []byte("v1\n")}}, pendingBase(t, store)); err != nil {
		t.Fatal(err)
	}
	result, err := store.LandGenerated("node-a", []PendingFile{{Path: "dicts/gen/shared.txt", Data: []byte("v2\n")}}, pendingBase(t, store))
	if err != nil || len(result.Conflicts) != 0 {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if got := pendingReadFile(t, filepath.Join(dir, "dicts", "gen", "shared.txt")); got != "v2\n" {
		t.Fatalf("same-node update = %q", got)
	}
}

// A landed path clears its tombstone: nodes must not delete what the control
// plane now carries again.
func TestLandingClearsTheTombstone(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	rows, err := store.Put("dicts/gen/back.txt", "old\n", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Delete("dicts/gen/back.txt", rows[0].Revision); err != nil {
		t.Fatal(err)
	}
	if removed, _ := store.Tombstones(); len(removed) != 1 {
		t.Fatalf("tombstones = %v", removed)
	}
	if _, err := store.LandGenerated("node-a", []PendingFile{{Path: "dicts/gen/back.txt", Data: []byte("back\n")}}, pendingBase(t, store)); err != nil {
		t.Fatal(err)
	}
	if removed, _ := store.Tombstones(); len(removed) != 0 {
		t.Fatalf("tombstones after landing = %v", removed)
	}
}

// Only <kind>/gen/ paths may be landed.
func TestLandingRefusesOperatorPaths(t *testing.T) {
	store := New(t.TempDir())
	result, err := store.LandGenerated("node-a", []PendingFile{{Path: "pocs/operator.yaml", Data: []byte("x")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Conflicts) != 1 || !strings.Contains(result.Conflicts[0].Reason, "gen/") {
		t.Fatalf("conflicts = %+v", result.Conflicts)
	}
}

// A remote node must not be able to land a per-call kind either: the control
// plane is the validator, even when the node's own `rules put` would refuse
// the path. The conflict names the per-invocation spelling and nothing lands.
func TestLandingRefusesPerCallPaths(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	result, err := store.LandGenerated("node-a", []PendingFile{
		{Path: "port/gen/remote.yaml", Data: []byte("- name: remote\n")},
		{Path: "zombie-rules/gen/remote.rule", Data: []byte("l\n")},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Conflicts) != 2 {
		t.Fatalf("conflicts = %+v, want one per per-call path", result.Conflicts)
	}
	wantHints := map[string]string{
		"port/gen/remote.yaml":         "gogo --port-config",
		"zombie-rules/gen/remote.rule": "zombie --pwdrule/--userrule",
	}
	for _, conflict := range result.Conflicts {
		hint, ok := wantHints[conflict.Path]
		if !ok || !strings.Contains(conflict.Reason, "按次") || !strings.Contains(conflict.Reason, hint) {
			t.Fatalf("conflict = %+v, want the per-call refusal naming %q", conflict, hint)
		}
		delete(wantHints, conflict.Path)
	}
	if len(wantHints) != 0 {
		t.Fatalf("conflicts = %+v, missing %v", result.Conflicts, wantHints)
	}
	for _, path := range []string{"port/gen/remote.yaml", "zombie-rules/gen/remote.rule"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(path))); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s landed: %v", path, err)
		}
	}
}
