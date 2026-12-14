package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A notify.json that cannot be read must degrade to no notifications, not panic
// on a nil engine during hub construction. A directory at the file path is a
// deterministic read error on every platform.
func TestNewInstanceNotifierBuildsOnEmptyConfig(t *testing.T) {
	dir := t.TempDir()
	store, engine, sink := newInstanceNotifier(dir, nil, "http://127.0.0.1:8080")
	if store == nil || engine == nil || sink == nil {
		t.Fatalf("empty config returned store=%v engine=%v sink=%v, want all non-nil", store, engine, sink)
	}
}

func TestNewInstanceNotifierDegradesOnUnreadableConfig(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "notify.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	store, engine, sink := newInstanceNotifier(dir, nil, "")
	if store != nil || engine != nil || sink != nil {
		t.Fatalf("unreadable config returned store=%v engine=%v sink=%v, want all nil", store, engine, sink)
	}
}
