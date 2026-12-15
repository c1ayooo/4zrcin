package rules

import (
	"os"
	"path/filepath"
	"testing"
)

// Every successful library write runs the change callback, which is the only
// trigger the node sync registers: a console write that never calls it would
// leave remote nodes behind until the next dispatch.
func TestEveryLibraryWriteRunsTheChangeCallback(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	changes := 0
	store.SetOnChange(func(string) { changes++ })

	poc := "id: change-poc\ninfo:\n  name: Change\n  severity: info\n"
	rows, err := store.Put("pocs/change.yaml", poc, "")
	if err != nil {
		t.Fatal(err)
	}
	if changes != 1 {
		t.Fatalf("after put changes = %d, want 1", changes)
	}
	rewrite := "id: change-poc\ninfo:\n  name: Change two\n  severity: low\n"
	rows, err = store.Put("pocs/change.yaml", rewrite, rows[0].Revision)
	if err != nil {
		t.Fatal(err)
	}
	if changes != 2 {
		t.Fatalf("after rewrite changes = %d, want 2", changes)
	}
	if _, err := store.Put("dicts/gen/generated.txt", "alpha\n", ""); err != nil {
		t.Fatal(err)
	}
	if changes != 3 {
		t.Fatalf("after generated put changes = %d, want 3", changes)
	}
	genRev, _, err := revisionOf(filepath.Join(dir, "dicts", "gen", "generated.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Promote("dicts/gen/generated.txt", genRev); err != nil {
		t.Fatal(err)
	}
	if changes != 4 {
		t.Fatalf("after promote changes = %d, want 4", changes)
	}
	uploaded := "id: upload-poc\ninfo:\n  name: Upload\n  severity: info\n"
	if _, err := store.Upload(UploadOptions{Name: "uploaded.yaml", Kind: "pocs", Data: []byte(uploaded)}); err != nil {
		t.Fatal(err)
	}
	if changes != 5 {
		t.Fatalf("after upload changes = %d, want 5", changes)
	}
	src := filepath.Join(t.TempDir(), "imported.yaml")
	imported := "id: import-poc\ninfo:\n  name: Import\n  severity: info\n"
	if err := os.WriteFile(src, []byte(imported), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Import(src, "pocs"); err != nil {
		t.Fatal(err)
	}
	if changes != 6 {
		t.Fatalf("after import changes = %d, want 6", changes)
	}
	rev, _, err := revisionOf(filepath.Join(dir, "pocs", "change.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Delete("pocs/change.yaml", rev); err != nil {
		t.Fatal(err)
	}
	if changes != 7 {
		t.Fatalf("after delete changes = %d, want 7", changes)
	}
}

// A refused write does not run the callback.
func TestARefusedWriteDoesNotRunTheChangeCallback(t *testing.T) {
	dir := t.TempDir()
	store := New(dir)
	changes := 0
	store.SetOnChange(func(string) { changes++ })
	if _, err := store.Put("pocs/empty.yaml", "", ""); err == nil {
		t.Fatal("an empty rule was accepted")
	}
	if changes != 0 {
		t.Fatalf("a refused write ran the callback %d times", changes)
	}
}
