package api

// Input seeding for nodes declared without a shared case directory
// (docs/01-architecture.md §11). Such a node never sees the control plane's
// filesystem, so every file the executor reads at the start of its turn is
// packed into one payloads.CaseSeedExtension and travels with the turn; the
// node materializes the files into its workspace before the model runs.
//
// The limits are the wire contract's own (payloads.CaseSeedExtension): 16
// files, 8 MiB per file, 64 MiB per turn. Crossing one fails the dispatch with
// the file and the budget named — a control plane that believes it delivered
// the inputs must not ship a truncated version of them.

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"google.golang.org/protobuf/types/known/anypb"

	"github.com/chainreactors/cyber/aop/payloads"

	"github.com/c1ayooo/4zrcin/internal/executor"
)

// nodeSharesCase resolves the dispatch's node and reads its declaration.
// Anything unresolvable keeps the historical reading: shared.
func nodeSharesCase(ex executor.Executor, requested string) bool {
	aware, ok := ex.(executor.NodeAware)
	if !ok {
		return true
	}
	id := aware.ResolveNode(requested)
	for _, info := range aware.Nodes() {
		if info.ID == id {
			return info.SharedCase == nil || *info.SharedCase
		}
	}
	return true
}

// seedCaseInputs packs the files this turn's executor reads at its start into
// one CaseSeed extension. resume narrows the manifest to the files the control
// plane authors per run (identity, run inputs, brief, access materials,
// skills): a continued session's workspace already holds the accumulating
// files, and the control-plane copies are downstream mirrors of them —
// overwriting facts.jsonl or the worker note mid-trajectory could erase
// node-side lines the evidence channel has not delivered yet. A fresh session
// starts with no conversation memory, so the case itself is the memory and the
// full set travels, including facts.jsonl, the worker note and the knowledge
// base copy.
func seedCaseInputs(workDir, runID string, resume bool) (*anypb.Any, error) {
	files, err := planCaseSeed(workDir, runID, resume)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, nil
	}
	if len(files) > payloads.MaxSeedFiles {
		return nil, fmt.Errorf("输入播种：%d 个文件超过单回合上限 %d 个；概不截断，请减少知识库条目或登录材料，或给这个意图换共享目录的节点",
			len(files), payloads.MaxSeedFiles)
	}
	var total int
	for _, file := range files {
		if len(file.Data) > payloads.MaxSeedFileBytes {
			return nil, fmt.Errorf("输入播种：文件 %s 有 %d 字节，超过单文件上限 %d 字节；概不截断",
				file.Path, len(file.Data), payloads.MaxSeedFileBytes)
		}
		total += len(file.Data)
	}
	if total > payloads.MaxSeedBytes {
		return nil, fmt.Errorf("输入播种：%d 个文件合计 %d 字节，超过单回合上限 %d 字节；概不截断",
			len(files), total, payloads.MaxSeedBytes)
	}
	return payloads.CaseSeedExtension(files)
}

// planCaseSeed collects the seed files in a fixed priority order: the
// collaboration credential first (a turn without it cannot call home), then
// the run inputs the brief points at, the archived brief, the login materials
// and the skills, then the accumulating files, with the knowledge base last
// (it is background, and the first thing to drop when the file budget is
// tight). Within a group the paths sort, so the same case state always packs
// into the same bytes.
func planCaseSeed(workDir, runID string, resume bool) ([]payloads.CaseSeedFile, error) {
	var files []payloads.CaseSeedFile
	add := func(rel string) error {
		data, mode, ok, err := readCaseFile(workDir, rel)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		files = append(files, payloads.CaseSeedFile{Path: rel, Mode: mode, Data: data})
		return nil
	}
	walk := func(relDir string) error {
		root := filepath.Join(workDir, filepath.FromSlash(relDir))
		if _, err := os.Stat(root); err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return fmt.Errorf("输入播种：读取 %s 失败：%w", relDir, err)
		}
		var paths []string
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.Type().IsRegular() {
				return nil
			}
			relPath, err := filepath.Rel(workDir, p)
			if err != nil {
				return err
			}
			paths = append(paths, filepath.ToSlash(relPath))
			return nil
		})
		if err != nil {
			return fmt.Errorf("输入播种：读取 %s 失败：%w", relDir, err)
		}
		sort.Strings(paths)
		for _, relPath := range paths {
			if err := add(relPath); err != nil {
				return err
			}
		}
		return nil
	}

	// 1. the run's collaboration credential (identity + ready-to-use header).
	if err := add(identityFile); err != nil {
		return nil, err
	}
	if err := add(authFile); err != nil {
		return nil, err
	}
	// 2. the run-input manifest and the tree it points at (graph, focus pages,
	// premise catalogue) — the brief's「本轮输入文件」contract.
	if err := add(runInputFile); err != nil {
		return nil, err
	}
	if err := walk(pathJoinRel(".zrcin/inputs", runID)); err != nil {
		return nil, err
	}
	// 3. the brief this run was actually given (handoff references it).
	if err := add(".zrcin/briefs/" + runID + ".md"); err != nil {
		return nil, err
	}
	// 4. login materials the access section names by path.
	if err := walk(".zrcin/access"); err != nil {
		return nil, err
	}
	// 5. staged skills; the prompt references them by case-relative path.
	if err := walk(".zrcin/skills"); err != nil {
		return nil, err
	}
	if resume {
		return files, nil
	}
	// 6. the accumulating files (fresh session only — see seedCaseInputs).
	if err := add(".zrcin/facts.jsonl"); err != nil {
		return nil, err
	}
	if err := add(".zrcin/worker-note.md"); err != nil {
		return nil, err
	}
	// 7. the knowledge-base copy the brief points at.
	if err := walk(".zrcin/kb"); err != nil {
		return nil, err
	}
	return files, nil
}

// pathJoinRel joins slash-relative segments without touching the filesystem.
func pathJoinRel(base, name string) string {
	return strings.TrimSuffix(base, "/") + "/" + name
}

// readCaseFile reads one case-relative file for the seed. A missing file is
// not an error: every entry in the manifest is conditional (a project without
// collaboration has no identity, a run whose input snapshot failed has no
// manifest), and the prompt only promises what this dispatch wrote.
func readCaseFile(workDir, rel string) (data []byte, mode uint32, ok bool, err error) {
	target := filepath.Join(workDir, filepath.FromSlash(rel))
	info, err := os.Stat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, 0, false, nil
		}
		return nil, 0, false, fmt.Errorf("输入播种：读取 %s 失败：%w", rel, err)
	}
	if !info.Mode().IsRegular() {
		return nil, 0, false, nil
	}
	data, err = os.ReadFile(target)
	if err != nil {
		return nil, 0, false, fmt.Errorf("输入播种：读取 %s 失败：%w", rel, err)
	}
	return data, uint32(info.Mode().Perm()), true, nil
}
