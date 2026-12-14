package rules

import (
	"os"
	"path/filepath"
	"testing"
)

// Deleting a generated rule records a tombstone outside the rules directory
// (the directory itself is mirrored to nodes) and a rewrite clears it.
func TestDeletingAGeneratedRuleRecordsATombstone(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	path := "dicts/gen/paths.txt"
	if _, err := store.Put(path, "alpha\n", ""); err != nil {
		t.Fatal(err)
	}
	rev, _, err := revisionOf(filepath.Join(dir, filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(path, rev); err != nil {
		t.Fatal(err)
	}
	removed, err := store.Tombstones()
	if err != nil || len(removed) != 1 || removed[0] != path {
		t.Fatalf("tombstones = %v, %v; want [%s]", removed, err, path)
	}
	if _, err := os.Stat(filepath.Join(dir, tombstoneFile)); !os.IsNotExist(err) {
		t.Fatalf("the tombstone file landed inside the mirrored directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), tombstoneFile)); err != nil {
		t.Fatalf("the tombstone file is not next to the rules directory: %v", err)
	}
	// Writing the identity again clears it: the control plane now knows the
	// path, so nodes must not delete it.
	if _, err := store.Put(path, "beta\n", ""); err != nil {
		t.Fatal(err)
	}
	if removed, _ := store.Tombstones(); len(removed) != 0 {
		t.Fatalf("tombstones after rewrite = %v, want empty", removed)
	}
}

// A non-generated deletion is handled by the operator mirror and needs no
// tombstone.
func TestDeletingAnOperatorRuleLeavesNoTombstone(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	if _, err := store.Put("pocs/operator.yaml", "id: op\ninfo:\n  name: Op\n  severity: info\n", ""); err != nil {
		t.Fatal(err)
	}
	rev, _, err := revisionOf(filepath.Join(dir, "pocs", "operator.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Delete("pocs/operator.yaml", rev); err != nil {
		t.Fatal(err)
	}
	if removed, _ := store.Tombstones(); len(removed) != 0 {
		t.Fatalf("tombstones = %v, want empty", removed)
	}
}

// Promoting a generated rule removes it from gen/; the tombstone makes remote
// nodes drop their copy.
func TestPromotingAgeneratedRuleRecordsATombstone(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	path := "dicts/gen/generated.txt"
	if _, err := store.Put(path, "alpha\n", ""); err != nil {
		t.Fatal(err)
	}
	rev, _, err := revisionOf(filepath.Join(dir, filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Promote(path, rev); err != nil {
		t.Fatal(err)
	}
	removed, err := store.Tombstones()
	if err != nil || len(removed) != 1 || removed[0] != path {
		t.Fatalf("tombstones = %v, %v; want [%s]", removed, err, path)
	}
}

// A new Store over the same data directory sees the persisted tombstones.
func TestTombstonesPersistAcrossStores(t *testing.T) {
	dir := t.TempDir()
	first := New(dir)
	if _, err := first.Put("dicts/gen/persisted.txt", "alpha\n", ""); err != nil {
		t.Fatal(err)
	}
	rev, _, err := revisionOf(filepath.Join(dir, "dicts", "gen", "persisted.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Delete("dicts/gen/persisted.txt", rev); err != nil {
		t.Fatal(err)
	}
	removed, err := New(dir).Tombstones()
	if err != nil || len(removed) != 1 || removed[0] != "dicts/gen/persisted.txt" {
		t.Fatalf("reloaded tombstones = %v, %v", removed, err)
	}
}
