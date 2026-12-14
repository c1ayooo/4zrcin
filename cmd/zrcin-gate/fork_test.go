package main

// The kernel drift step is a thin policy layer over buildinfo.CheckForkDrift:
// an accounted tree continues, a mismatch fails with the fix, and a missing
// upstream checkout becomes a recorded skip. The comparison itself is covered
// by the buildinfo tests.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/buildinfo"
)

func TestForkDriftVerdictMapsStatusToOutcome(t *testing.T) {
	if err := forkDriftVerdict(&buildinfo.ForkDrift{Status: buildinfo.ForkDriftOK}); err != nil {
		t.Fatalf("an accounted tree = %v", err)
	}
	err := forkDriftVerdict(&buildinfo.ForkDrift{Status: buildinfo.ForkDriftSkipped, Reason: "没有上游内核检出"})
	var skip skipStep
	if !errors.As(err, &skip) || skip.reason != "没有上游内核检出" {
		t.Fatalf("a missing checkout = %v, want a recorded skip", err)
	}
	err = forkDriftVerdict(&buildinfo.ForkDrift{
		Status:   buildinfo.ForkDriftMismatch,
		Repo:     "kksty/saker",
		Pinned:   "1682e195ca454441b51456edd5433f978f8e297d",
		Problems: []string{"cmd/zrcin/x.go：内核文件与上游不同（+1 −1），但没有登记钩子"},
	})
	if err == nil || !strings.Contains(err.Error(), "cmd/zrcin/x.go") || !strings.Contains(err.Error(), buildinfo.ForkRegistryPath) {
		t.Fatalf("a mismatch = %v, want the problem and the fix", err)
	}
	var notSkip skipStep
	if errors.As(err, &notSkip) {
		t.Fatal("a mismatch was reported as a skip")
	}
}

// -list needs a checkout to inventory: without one it names where to get it
// instead of printing an empty registry.
func TestListForkDriftWithoutUpstreamNamesTheCheckout(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, filepath.FromSlash(buildinfo.ForkRegistryPath))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("upstream kksty/saker 1682e195ca454441b51456edd5433f978f8e297d\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := listForkDrift(root, buildinfo.KernelSource{Dir: filepath.Join(root, "nowhere"), Found: false})
	if err == nil || !strings.Contains(err.Error(), "kksty/saker@1682e19") {
		t.Fatalf("listing without a checkout = %v, want the checkout hint", err)
	}
}
