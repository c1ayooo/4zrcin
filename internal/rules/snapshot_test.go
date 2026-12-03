package rules

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/chainreactors/cyber/aop/payloads"
)

// The digest covers every regular file under the library directory in sorted
// path order, ".node/" excluded — sidecars and .provenance.json travel too,
// because the node mirrors the directory byte for byte.
func TestSnapshotDigestCoversTheInstanceLibrary(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("dicts/gen/a.txt", "alpha\n")
	write("dicts/gen/a.txt.json", `{"node":"n1"}`+"\n")
	write(".provenance.json", `{"promotions":[]}`+"\n")
	write(".node/state.json", `{"brick":3}`)

	store := New(dir)
	digest, files, err := store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]byte{
		".provenance.json":     []byte(`{"promotions":[]}` + "\n"),
		"dicts/gen/a.txt":      []byte("alpha\n"),
		"dicts/gen/a.txt.json": []byte(`{"node":"n1"}` + "\n"),
	}
	if got := payloads.RulesDigest(want); digest != got {
		t.Fatalf("digest = %q, want %q", digest, got)
	}
	if len(files) != len(want) {
		t.Fatalf("files = %v, want the three non-.node files", files)
	}
	for i, file := range files {
		if string(file.Data) != string(want[file.Path]) {
			t.Fatalf("file %d = %q, want %q", i, file.Data, want[file.Path])
		}
	}
}

// The digest is stable across calls and changes with a byte.
func TestSnapshotDigestTracksContent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dicts", "gen", "words.txt")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := New(dir)
	first, _, err := store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	again, _, err := store.Snapshot()
	if err != nil || again != first {
		t.Fatalf("digest not stable: %q then %q (%v)", first, again, err)
	}
	if err := os.WriteFile(path, []byte("beta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	second, _, err := store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if second == first {
		t.Fatal("a content change did not move the digest")
	}
}

// A library over the sync limits is refused, never truncated.
func TestSnapshotRefusesTheWholeLibraryOverTheLimit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "dicts", "gen", "big.txt")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	old := MaxArchiveSize
	MaxArchiveSize = 3
	t.Cleanup(func() { MaxArchiveSize = old })
	if err := os.WriteFile(path, []byte("four"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := New(dir).Snapshot(); err == nil {
		t.Fatal("an oversize library produced a snapshot")
	}
}
