package main

// The kernel drift check behind the gate step and -check-fork-drift. The
// comparison, the registry and their wording live in internal/buildinfo
// (forkdrift.go); this file only decides what a result means for the process.

import (
	"errors"
	"fmt"

	"github.com/c1ayooo/4zrcin/internal/buildinfo"
)

// forkDriftVerdict turns a result into the gate step's outcome: a mismatch
// fails with the fix, a missing upstream checkout is a skipStep.
func forkDriftVerdict(d *buildinfo.ForkDrift) error {
	switch d.Status {
	case buildinfo.ForkDriftSkipped:
		return skipStep{reason: d.Reason}
	case buildinfo.ForkDriftMismatch:
		return errors.New(buildinfo.ForkDriftMismatchMessage(d))
	}
	return nil
}

// runCheckForkDrift implements -check-fork-drift: run only the kernel drift
// check. Skipping without an upstream checkout exits 0, matching the gate step.
// With -list it prints the registry lines the current tree implies — the
// digest of every file that differs, every upstream file not carried, and the
// hunks that still lack their marker — and does not fail on those.
func runCheckForkDrift(cfg config) error {
	root, err := repoRoot()
	if err != nil {
		return err
	}
	kernel := buildinfo.ResolveKernelSource(root, cfg.upstreamDir)
	if cfg.forkList {
		return listForkDrift(root, kernel)
	}
	d := buildinfo.CheckForkDrift(root, kernel)
	fmt.Printf("zrcin-gate: %s\n", buildinfo.ForkDriftSummary(d))
	if d.Status == buildinfo.ForkDriftSkipped {
		reg, err := buildinfo.LoadForkRegistry(root)
		if err != nil {
			return err
		}
		fmt.Println("zrcin-gate: 内核漂移检查跳过：没有上游检出时与 gate 行为一致（记录 skip，不失败）")
		fmt.Println(buildinfo.KernelCheckoutHint(root, reg))
		return nil
	}
	return forkDriftVerdict(d)
}

// listForkDrift prints what fork/kernel-hooks.txt would hold for the current
// tree, so a changed hook or an upstream upgrade can be re-registered after a
// review instead of by hand.
func listForkDrift(root string, kernel buildinfo.KernelSource) error {
	reg, err := buildinfo.LoadForkRegistry(root)
	if err != nil {
		return err
	}
	if !kernel.Found {
		return errors.New(buildinfo.KernelCheckoutHint(root, reg))
	}
	d := buildinfo.CheckForkDrift(root, kernel)
	fmt.Printf("zrcin-gate: %s\n", buildinfo.ForkDriftSummary(d))
	if !d.Comparable {
		return errors.New(buildinfo.ForkDriftMismatchMessage(d))
	}
	for _, e := range d.Entries {
		fmt.Println("  " + e.RegistryLine())
	}
	unmarked := 0
	for _, e := range d.Entries {
		for _, h := range e.Unmarked {
			unmarked++
			fmt.Printf("  未标记  %s：%s\n", e.Path, h.Where())
		}
	}
	fmt.Printf("zrcin-gate: %d 个文件需要登记（已登记且一致的 %d 个）；%d 处改动还没有 %s 标记。\n",
		len(d.Entries), d.Hooks, unmarked, buildinfo.ForkMarker)
	return nil
}
