package main

import "testing"

// The console must not invent a context window before the harness reports one:
// pressure percentages and handoff thresholds read 0 as "unknown". The old
// modelContext returned a hard-coded 128000 for a profile without a window,
// which drew pressure that was never measured (the run's own reported window
// wins once it arrives).
func TestModelContextUnknownIsZeroNotAGuess(t *testing.T) {
	h := &hub{}
	if got := h.modelContext(); got != 0 {
		t.Fatalf("modelContext without settings = %d, want 0 (unknown)", got)
	}
}
