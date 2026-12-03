package rules

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The node's handoff failures are additive state the shell passes through
// untouched: the console decides how to show them, not the library.
func TestStatusPassesHandoffsThrough(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, NodeDir), 0o755); err != nil {
		t.Fatal(err)
	}
	state := `{"brick":3,"available":true,"handoffs":{"gogo_fingers":{"error":"gogo: fingers rejected","at":"2026-12-01T01:02:03Z"},"zombie":{"error":"zombie: dictionaries failed"}}}`
	if err := os.WriteFile(filepath.Join(dir, NodeDir, "state.json"), []byte(state), 0o644); err != nil {
		t.Fatal(err)
	}
	report, reported, err := New(dir).Status()
	if err != nil || !reported {
		t.Fatalf("status = %v, reported=%v", err, reported)
	}
	handoffs, ok := report["handoffs"].(map[string]any)
	if !ok || len(handoffs) != 2 {
		t.Fatalf("handoffs = %#v, want the two engine entries", report["handoffs"])
	}
	first, _ := handoffs["gogo_fingers"].(map[string]any)
	if first["error"] != "gogo: fingers rejected" || first["at"] != "2026-12-01T01:02:03Z" {
		t.Fatalf("gogo_fingers = %#v", first)
	}
}

// A cleared report is simply a report without the key; the shell invents no
// empty handoffs map.
func TestStatusDoesNotInventClearedHandoffs(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, NodeDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, NodeDir, "state.json"), []byte(`{"brick":3,"available":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	report, _, err := New(dir).Status()
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := report["handoffs"]; exists {
		raw, _ := json.Marshal(report["handoffs"])
		t.Fatalf("handoffs appeared after the node cleared them: %s", raw)
	}
}
