package main

import (
	"context"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/project"
)

// The headroom a commander round sees must be the same number admission
// enforces. The hub is the only place that can join the runner to the project's
// lifecycle: without this wiring every round goes out with no line, and the
// commander keeps probing the cap with 409s.
func TestAttachStateWiresRoundCapacityToAdmission(t *testing.T) {
	dir := t.TempDir()
	mgr, err := project.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := newBootHub(ctx, mgr)
	h.cfg.MaxRuns = 4
	h.start()
	t.Cleanup(func() { shutdownKits(h) })

	k := h.kits[p.ID]
	if k == nil || k.dec == nil || k.dec.Capacity == nil {
		t.Fatal("attach left the commander runner without a capacity callback")
	}
	running, limit := k.dec.Capacity()
	if running != k.srv.RunningIntentCount() || limit != 4 {
		t.Fatalf("round capacity = (%d, %d), want (%d, 4): the prompt must report what admission enforces",
			running, limit, k.srv.RunningIntentCount())
	}
}
