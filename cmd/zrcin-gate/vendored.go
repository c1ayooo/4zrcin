package main

// The vendored-source drift check and sync are the hand-written half of the
// gate's vendoring guard: generated AOP files are handled in aop.go, and this
// file handles source files copied from the harness checkout (currently the IOA
// v1 application protocol). The comparison and copy rules live in
// internal/buildinfo (vendoredsource.go + vendored.go); this file only decides
// what a mismatch or a missing harness checkout means for the process.

import (
	"errors"
	"fmt"

	"github.com/c1ayooo/4zrcin/internal/buildinfo"
)

// runVendoredSourceCheck is the single check behind the gate step and
// -check-vendored-sources. A mismatch is an error (the gate fails with the fix
// command); a missing harness checkout is a skipStep (recorded, not a failure).
func runVendoredSourceCheck(root string, harness buildinfo.HarnessSource) (*buildinfo.VendoredSourceInfo, error) {
	info := buildinfo.CheckVendoredSources(root, harness.Dir)
	switch info.Status {
	case buildinfo.VendoredStatusSkipped:
		reason := ""
		if info.Reason != nil {
			reason = *info.Reason
		}
		return info, skipStep{reason: reason}
	case buildinfo.VendoredStatusMismatch:
		return info, errors.New(buildinfo.VendoredSourceMismatchMessage(info))
	}
	return info, nil
}

// runCheckVendoredSources implements -check-vendored-sources: run only the
// vendored-source drift check. Skipping without a harness checkout exits 0,
// matching the gate step and -check-aop-protos.
func runCheckVendoredSources(cfg config) error {
	root, err := repoRoot()
	if err != nil {
		return err
	}
	harness := buildinfo.ResolveHarnessSource(root, cfg.harnessDir)
	info, err := runVendoredSourceCheck(root, harness)
	fmt.Printf("zrcin-gate: %s\n", buildinfo.VendoredSourceSummary(info))
	var skip skipStep
	if errors.As(err, &skip) {
		fmt.Println("zrcin-gate: vendored 源文件检查跳过：harness 源缺失时与 gate 行为一致（记录 skip，不失败）")
		return nil
	}
	return err
}

// runSyncVendoredSources implements -sync-vendored-sources: copy the harness
// source files into internal/ioa/protocol with only the package clause and the
// source header rewritten, then run the same drift check that the gate runs. A
// dry run reports what would change without writing (and does not fail on the
// differences it would fix).
func runSyncVendoredSources(cfg config) error {
	root, err := repoRoot()
	if err != nil {
		return err
	}
	harness := buildinfo.ResolveHarnessSource(root, cfg.harnessDir)
	if !harness.Found {
		return errors.New(buildinfo.HarnessCloneHint(root))
	}
	result, err := buildinfo.SyncVendoredSources(root, harness.Dir, cfg.aopDryRun)
	if err != nil {
		return err
	}
	mode := "同步"
	if result.DryRun {
		mode = "dry-run（不写盘）"
	}
	fmt.Printf("zrcin-gate: %s vendored 源文件 ← %s%s\n", mode, result.HarnessDir, aopCommitSuffix(result.HarnessCommit))
	written := 0
	for _, file := range result.Files {
		if !file.Written {
			continue
		}
		written++
		verb := "写入"
		if result.DryRun {
			verb = "将写入"
		}
		fmt.Printf("  %s %s ← %s\n", verb, file.Path, file.HarnessPath)
	}
	if written == 0 {
		fmt.Printf("  %d 个文件已是最新\n", len(result.Files))
	}

	info, err := runVendoredSourceCheck(root, harness)
	fmt.Printf("zrcin-gate: %s\n", buildinfo.VendoredSourceSummary(info))
	if result.DryRun {
		if err != nil {
			fmt.Println("zrcin-gate: dry-run 未写盘；重新运行不带 -dry-run 即可应用上面的更新")
		}
		return nil
	}
	return err
}
