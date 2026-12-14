package kb

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func validRemoteJSON(id, marker string) []byte {
	e := Entry{ID: id, Title: "标题 " + id, Description: "摘要", Detail: "正文 " + marker, Source: "远端"}
	b, _ := json.MarshalIndent(e, "", "  ")
	return append(b, '\n')
}

func TestParseEntryHoldsRemoteToPublishRules(t *testing.T) {
	if _, err := ParseEntry(validRemoteJSON("kb900", "x")); err != nil {
		t.Fatalf("valid entry rejected: %v", err)
	}
	if _, err := ParseEntry([]byte(`{"id":"bad","title":"t","description":"d"}`)); err == nil {
		t.Fatal("entry without detail/source was accepted")
	}
	promoted := []byte(`{"id":"kb900","title":"t","description":"d","detail":"x","source":"s","promotion":"candidate:1"}`)
	if _, err := ParseEntry(promoted); err == nil {
		t.Fatal("instance promotion token from a source file was accepted")
	}
}

func TestApplyRemoteWritesValidatedBatchAndReloadsSnapshot(t *testing.T) {
	dir := t.TempDir()
	if _, err := Ensure(dir); err != nil {
		t.Fatal(err)
	}
	lib, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	writes := map[string][]byte{
		"kb900.json": validRemoteJSON("kb900", "remote"),
		"kb901.json": validRemoteJSON("kb901", "remote"),
	}
	if err := lib.ApplyRemote(writes, nil); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"kb900", "kb901"} {
		if _, err := os.Stat(filepath.Join(lib.RemoteDirPath(), id+".json")); err != nil {
			t.Fatalf("%s not on disk: %v", id, err)
		}
		found := false
		for _, e := range lib.Entries() {
			if e.ID == id && e.Origin() == OriginRemote {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s not visible in the snapshot as remote", id)
		}
	}
	// Removing one entry drops it from both disk and the snapshot.
	if err := lib.ApplyRemote(nil, []string{"kb900.json"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(lib.RemoteDirPath(), "kb900.json")); !os.IsNotExist(err) {
		t.Fatal("removed entry still on disk")
	}
	for _, e := range lib.Entries() {
		if e.ID == "kb900" {
			t.Fatal("removed entry still in the snapshot")
		}
	}
}

func TestApplyRemoteRefusesInvalidBatchBeforeWritingAnything(t *testing.T) {
	dir := t.TempDir()
	if _, err := Ensure(dir); err != nil {
		t.Fatal(err)
	}
	lib, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	writes := map[string][]byte{
		"kb900.json": validRemoteJSON("kb900", "remote"),
		"bad.json":   []byte(`{"id":"bad","title":"t"}`),
	}
	if err := lib.ApplyRemote(writes, nil); err == nil {
		t.Fatal("invalid batch was accepted")
	}
	if _, err := os.Stat(filepath.Join(lib.RemoteDirPath(), "kb900.json")); !os.IsNotExist(err) {
		t.Fatal("a failed batch left a partial write")
	}
}

func TestApplyRemoteRefusesIDMismatchAndBadPaths(t *testing.T) {
	dir := t.TempDir()
	if _, err := Ensure(dir); err != nil {
		t.Fatal(err)
	}
	lib, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := lib.ApplyRemote(map[string][]byte{"kb900.json": validRemoteJSON("kb901", "x")}, nil); err == nil {
		t.Fatal("filename/id mismatch was accepted")
	}
	if err := lib.ApplyRemote(map[string][]byte{"nested/kb900.json": validRemoteJSON("kb900", "x")}, nil); err == nil {
		t.Fatal("nested path was accepted")
	}
	if err := lib.ApplyRemote(nil, []string{"../escape.json"}); err == nil {
		t.Fatal("traversal remove path was accepted")
	}
}

func TestLayerPriorityInstanceBeatsRemoteBeatsBuiltin(t *testing.T) {
	dir := t.TempDir()
	if _, err := Ensure(dir); err != nil {
		t.Fatal(err)
	}
	// The repository no longer ships a builtin entry to shadow, so seed one
	// after Ensure. A remote entry shadows it; an instance entry shadows both.
	// Override markers make the winner unambiguous.
	if err := os.WriteFile(filepath.Join(dir, BuiltinDir, "kb001.json"), validRemoteJSON("kb001", "builtin-wins"), 0o644); err != nil {
		t.Fatal(err)
	}
	remote := validRemoteJSON("kb001", "remote-wins")
	if err := os.WriteFile(filepath.Join(dir, RemoteDir, "kb001.json"), remote, 0o644); err != nil {
		t.Fatal(err)
	}
	lib, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range lib.Entries() {
		if e.ID == "kb001" {
			if e.Origin() != OriginRemote || !strings.Contains(e.Detail, "remote-wins") || !e.CoversBuiltin() {
				t.Fatalf("remote did not shadow builtin: origin=%s covers=%v", e.Origin(), e.CoversBuiltin())
			}
		}
	}
	instance := validRemoteJSON("kb001", "instance-wins")
	if err := os.WriteFile(filepath.Join(dir, LocalDir, "kb001.json"), instance, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := lib.Reload(); err != nil {
		t.Fatal(err)
	}
	for _, e := range lib.Entries() {
		if e.ID == "kb001" {
			if e.Origin() != OriginInstance || !strings.Contains(e.Detail, "instance-wins") {
				t.Fatalf("instance did not win: origin=%s detail=%s", e.Origin(), e.Detail)
			}
			return
		}
	}
	t.Fatal("kb001 not found")
}

func TestTombstoneHidesRemoteEntry(t *testing.T) {
	dir := t.TempDir()
	if _, err := Ensure(dir); err != nil {
		t.Fatal(err)
	}
	remote := validRemoteJSON("kb902", "remote")
	if err := os.WriteFile(filepath.Join(dir, RemoteDir, "kb902.json"), remote, 0o644); err != nil {
		t.Fatal(err)
	}
	lib, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	var revision string
	for _, e := range lib.Entries() {
		if e.ID == "kb902" {
			revision = Revision(e)
		}
	}
	if revision == "" {
		t.Fatal("remote entry has no revision")
	}
	if err := lib.Delete("kb902", revision); err != nil {
		t.Fatal(err)
	}
	for _, e := range lib.Entries() {
		if e.ID == "kb902" {
			t.Fatal("deleted remote entry still visible")
		}
	}
	// The remote file itself is untouched; the tombstone lives in entries/.
	if _, err := os.Stat(filepath.Join(dir, RemoteDir, "kb902.json")); err != nil {
		t.Fatal("delete removed the synced remote file")
	}
}
