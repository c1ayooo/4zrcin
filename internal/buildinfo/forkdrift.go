package buildinfo

// 4z fork-owned. The kernel drift check.
//
// The control plane's kernel is the upstream checkout named at the top of
// fork/kernel-hooks.txt, at the commit it pins, identity-renamed. This file
// compares every file that came from it with that checkout and keeps the
// deliberate differences honest:
//
//   - a kernel file differs from its upstream only as a registered hook, and a
//     registered hook still differs (an entry whose file went back to the
//     upstream text is stale and must go);
//   - a hook's digest is the exact state it was registered at, so one more
//     edited line inside an existing hook is a mismatch too;
//   - every changed hunk of a hooked Go file carries the marker comment, so a
//     reader of the kernel source sees which lines are the product's;
//   - an upstream file the fork did not carry is named, with its reason.
//
// The comparison is not a byte diff: the upstream bytes get the identity
// rename first (the three wire type URLs keep the upstream spelling), CRLF
// becomes LF, and Go sources are gofmt-normalised on both sides.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ForkRegistryPath is the registry of the kernel's hooks, relative to the
// repository root. One line per entry:
//
//	upstream <owner/repo> <commit>
//	hook <path> <digest> <reason>
//	absent <path> <reason>
//
// Lines starting with # are comments.
const ForkRegistryPath = "fork/kernel-hooks.txt"

// kernelModule is the upstream module path: it is how a directory proves it is
// the kernel's checkout, whatever remote it was cloned from.
const kernelModule = "github.com/kksty/saker"

// ForkMarker is the comment every changed hunk of a hooked Go file carries.
const ForkMarker = "4z"

// ForkHunkGap is the number of unchanged lines that keeps two changes apart.
// Changes separated by fewer are read as one hunk, as a reader would.
const ForkHunkGap = 3

// kernelRootFiles are the kernel-sourced files outside the walked trees.
var kernelRootFiles = []string{
	"go.mod", "Makefile", "package.json", "pnpm-workspace.yaml", "run.sh",
	"run.ps1", ".gitignore", ".gitattributes", ".gitleaks.toml", "LICENSE",
}

// kernelTrees are walked in the upstream checkout and in this repository.
var kernelTrees = []string{"cmd", "internal", "scripts"}

// kernelWebStatic is the upstream's built frontend: not compared, because this
// repository ships its own.
const kernelWebStatic = "internal/web/static"

// kernelSkipDirs are never compared: dependencies, build output and run data.
var kernelSkipDirs = map[string]bool{"node_modules": true, "static": true, ".git": true, "data": true, "bin": true}

// ForkDriftStatus is the outcome of one kernel drift check.
type ForkDriftStatus string

const (
	// ForkDriftOK: every kernel file is accounted for by the registry.
	ForkDriftOK ForkDriftStatus = "ok"
	// ForkDriftMismatch: at least one problem; the registry and the tree
	// disagree, or the upstream checkout is not the pinned commit.
	ForkDriftMismatch ForkDriftStatus = "mismatch"
	// ForkDriftSkipped: there is no upstream checkout to compare with.
	ForkDriftSkipped ForkDriftStatus = "skipped"
)

// KernelHook is one registered difference between a kernel file and its
// upstream.
type KernelHook struct {
	// Path is the file in this repository, slash-separated.
	Path string
	// Digest is KernelDigest of the upstream and the fork's copy at
	// registration.
	Digest string
	// Reason says what the hook attaches and where the body lives when it is
	// a call into a fork-owned file.
	Reason string
}

// ForkRegistry is fork/kernel-hooks.txt.
type ForkRegistry struct {
	// Repo is the upstream repository (owner/name).
	Repo string
	// Commit is the upstream commit the kernel was taken at, full hash.
	Commit string
	// Hooks are the files that differ from upstream, by path.
	Hooks map[string]KernelHook
	// Absent are the upstream files this repository does not carry, by path,
	// each with its reason.
	Absent map[string]string
}

// LoadForkRegistry reads and validates the registry.
func LoadForkRegistry(root string) (*ForkRegistry, error) {
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(ForkRegistryPath)))
	if err != nil {
		return nil, fmt.Errorf("读取内核钩子登记 %s：%w", ForkRegistryPath, err)
	}
	reg := &ForkRegistry{Hooks: map[string]KernelHook{}, Absent: map[string]string{}}
	haveUpstream := false
	for i, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		bad := func(what string) error {
			return fmt.Errorf("%s 第 %d 行：%s", ForkRegistryPath, i+1, what)
		}
		switch fields[0] {
		case "upstream":
			if len(fields) != 3 {
				return nil, bad("应为 upstream <owner/repo> <commit>")
			}
			if !strings.Contains(fields[1], "/") || len(fields[2]) != 40 || !isLowerHex(fields[2]) {
				return nil, bad("仓库应为 owner/repo，commit 应为 40 位小写十六进制")
			}
			if haveUpstream {
				return nil, bad("upstream 只能写一行")
			}
			reg.Repo, reg.Commit, haveUpstream = fields[1], fields[2], true
		case "hook":
			if len(fields) < 4 {
				return nil, bad("应为 hook <path> <digest> <reason>")
			}
			path, digest := fields[1], fields[2]
			if len(digest) != kernelDigestLen || !isLowerHex(digest) {
				return nil, bad(fmt.Sprintf("digest 应为 %d 位小写十六进制：%s", kernelDigestLen, digest))
			}
			if _, dup := reg.Hooks[path]; dup {
				return nil, bad("同一个文件登记了两次：" + path)
			}
			at := strings.Index(line, digest)
			reg.Hooks[path] = KernelHook{Path: path, Digest: digest, Reason: strings.TrimSpace(line[at+len(digest):])}
		case "absent":
			if len(fields) < 3 {
				return nil, bad("应为 absent <path> <reason>")
			}
			reg.Absent[fields[1]] = strings.TrimSpace(line[len("absent ")+len(fields[1]):])
		default:
			return nil, bad("无法识别的条目 " + fields[0] + "（应为 upstream / hook / absent）")
		}
	}
	if !haveUpstream {
		return nil, fmt.Errorf("%s 缺少 upstream 行", ForkRegistryPath)
	}
	return reg, nil
}

func isLowerHex(s string) bool {
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return s != ""
}

// KernelSource is the located upstream kernel checkout.
type KernelSource struct {
	Dir    string
	Origin string
	Found  bool
}

// ResolveKernelSource locates the upstream kernel checkout, in the same order
// everywhere: the flag, the environment, the in-repo scratch directory, then
// the sibling checkout.
func ResolveKernelSource(root, explicit string) KernelSource {
	if p := strings.TrimSpace(explicit); p != "" {
		dir := absFrom(root, p)
		return KernelSource{Dir: dir, Origin: "flag -upstream-dir", Found: isKernelDir(dir)}
	}
	if p := strings.TrimSpace(os.Getenv("KERNEL_UPSTREAM_DIR")); p != "" {
		dir := absFrom(root, p)
		return KernelSource{Dir: dir, Origin: "environment KERNEL_UPSTREAM_DIR", Found: isKernelDir(dir)}
	}
	for _, candidate := range []struct{ path, origin string }{
		{filepath.Join(root, ".build", "upstream-src"), "default .build/upstream-src"},
		{filepath.Join(root, "..", "saker"), "sibling ../saker"},
	} {
		if isKernelDir(candidate.path) {
			abs, err := filepath.Abs(candidate.path)
			if err != nil {
				abs = candidate.path
			}
			return KernelSource{Dir: abs, Origin: candidate.origin, Found: true}
		}
	}
	return KernelSource{Dir: filepath.Join(root, ".build", "upstream-src"), Origin: "default .build/upstream-src"}
}

// isKernelDir recognises the kernel's checkout by its module line, so a stale
// unrelated directory is never taken for it.
func isKernelDir(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	return err == nil && bytes.Contains(raw, []byte("module "+kernelModule))
}

// KernelCheckoutHint is the guidance for a missing upstream checkout.
func KernelCheckoutHint(root string, reg *ForkRegistry) string {
	dir := filepath.Join(root, "..", "saker")
	return "没有上游内核检出：内核漂移检查对照 " + reg.Repo + "@" + kernelShort(reg.Commit) + "。构建与运行不需要它。" +
		"\n  git clone https://github.com/" + reg.Repo + ".git " + dir +
		"\n  git -C " + dir + " checkout " + kernelShort(reg.Commit) +
		"\n或把已有 checkout 用 -upstream-dir（Go 参数）、KERNEL_UPSTREAM_DIR 环境变量或 .build/upstream-src 指过来。"
}

// ForkDrift is the result of one kernel drift check.
type ForkDrift struct {
	Status ForkDriftStatus
	// Reason explains a skip.
	Reason string
	// UpstreamDir and UpstreamOrigin name the checkout that was compared.
	UpstreamDir    string
	UpstreamOrigin string
	// Repo and Pinned are the registry's upstream; Checked is the commit the
	// checkout is at (empty when it could not be read).
	Repo    string
	Pinned  string
	Checked string
	// Comparable is true when the checkout was read at the pinned commit and
	// the files were compared; before that a mismatch is about the checkout.
	Comparable bool
	// Files counts the upstream files; Identical needs no registry entry,
	// Hooks were found registered, Absent are the upstream files not carried.
	Files     int
	Identical int
	Hooks     int
	Absent    int
	// ForkOwned counts the files under the walked trees with no upstream
	// counterpart: the product's own code.
	ForkOwned int
	// Problems is empty unless the status is a mismatch.
	Problems []string
	// Entries are the files that need a registry line, in path order: every
	// file that differs from upstream and every upstream file not carried.
	Entries []ForkEntry
}

// ForkEntry is one file the registry has to account for.
type ForkEntry struct {
	// Path is the file in this repository.
	Path string
	// Absent is true for an upstream file this repository does not carry.
	Absent bool
	// Digest is the hook's digest (empty when Absent).
	Digest string
	// Added and Removed are the changed line counts (zero when Absent).
	Added, Removed int
	// Unmarked are the changed hunks of a Go file that carry no marker.
	Unmarked []ForkHunk
	// Reason is the registry's current reason for the file, if any.
	Reason string
}

// RegistryLine renders an entry as the line fork/kernel-hooks.txt holds.
func (e ForkEntry) RegistryLine() string {
	if e.Absent {
		reason := e.Reason
		if reason == "" {
			reason = "（待填原因）"
		}
		return "absent " + e.Path + " " + reason
	}
	reason := e.Reason
	if reason == "" {
		reason = fmt.Sprintf("（待填原因；+%d −%d）", e.Added, e.Removed)
	}
	return fmt.Sprintf("hook %s %s %s", e.Path, e.Digest, reason)
}

// CheckForkDrift compares this repository's kernel files with the upstream
// checkout. It never returns an error: a missing checkout is
// ForkDriftSkipped, and everything else is reported in the result.
func CheckForkDrift(root string, source KernelSource) *ForkDrift {
	reg, err := LoadForkRegistry(root)
	if err != nil {
		return &ForkDrift{Status: ForkDriftMismatch, Problems: []string{err.Error()}}
	}
	d := &ForkDrift{
		Repo: reg.Repo, Pinned: reg.Commit,
		UpstreamDir: source.Dir, UpstreamOrigin: source.Origin,
	}
	if !source.Found {
		d.Status = ForkDriftSkipped
		d.Reason = "没有上游内核检出（" + reg.Repo + "@" + kernelShort(reg.Commit) + "）"
		return d
	}
	head, err := gitOutput(source.Dir, "rev-parse", "HEAD")
	if err != nil {
		d.Status = ForkDriftMismatch
		d.Problems = append(d.Problems, "读不到上游检出 "+source.Dir+" 的提交："+err.Error())
		return d
	}
	d.Checked = strings.TrimSpace(head)
	if d.Checked != reg.Commit {
		d.Status = ForkDriftMismatch
		d.Problems = append(d.Problems, fmt.Sprintf(
			"上游检出 %s 在 %s，登记钉的是 %s：换一份钉住的检出，或按 FORK.md 走升级流程后重新登记",
			source.Dir, kernelShort(d.Checked), kernelShort(reg.Commit)))
		return d
	}
	if dirty := kernelDirty(source.Dir); len(dirty) > 0 {
		d.Status = ForkDriftMismatch
		d.Problems = append(d.Problems, "上游检出 "+source.Dir+" 的内核文件有本地改动，不能当基准：\n    "+strings.Join(dirty, "\n    "))
		return d
	}

	d.Comparable = true
	files, err := kernelFiles(source.Dir)
	if err != nil {
		d.Status = ForkDriftMismatch
		d.Problems = append(d.Problems, err.Error())
		return d
	}
	seen := map[string]bool{}
	for _, rel := range files {
		path := kernelPath(rel)
		seen[path] = true
		d.Files++
		upRaw, err := os.ReadFile(filepath.Join(source.Dir, filepath.FromSlash(rel)))
		if err != nil {
			d.Problems = append(d.Problems, err.Error())
			continue
		}
		up := kernelIdentity(upRaw)
		forkRaw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		if errors.Is(err, fs.ErrNotExist) {
			d.Entries = append(d.Entries, ForkEntry{Path: path, Absent: true, Reason: reg.Absent[path]})
			if _, ok := reg.Absent[path]; ok {
				d.Absent++
			} else {
				d.Problems = append(d.Problems, path+"：上游有、本仓库没有，也没有登记为 absent")
			}
			continue
		}
		if err != nil {
			d.Problems = append(d.Problems, err.Error())
			continue
		}
		if _, gone := reg.Absent[path]; gone {
			d.Problems = append(d.Problems, path+"：已随带，删除它的 absent 登记")
		}
		hook, registered := reg.Hooks[path]
		if bytes.Equal(up, forkRaw) {
			if registered {
				d.Problems = append(d.Problems, path+"：已与上游一致，删除它的 hook 登记")
			}
			d.Identical++
			continue
		}
		up, fork := kernelNormalize(rel, up), kernelNormalize(rel, forkRaw)
		if bytes.Equal(up, fork) {
			// The same text up to line endings and formatting.
			if registered {
				d.Problems = append(d.Problems, path+"：已与上游一致，删除它的 hook 登记")
			}
			d.Identical++
			continue
		}
		digest := KernelDigest(up, fork)
		var unmarked []ForkHunk
		if strings.HasSuffix(path, ".go") {
			unmarked = unmarkedHunks(up, fork)
		}
		entry := ForkEntry{Path: path, Digest: digest, Unmarked: unmarked, Reason: hook.Reason}
		entry.Added, entry.Removed = changeSizes(up, fork)
		d.Entries = append(d.Entries, entry)
		if !registered {
			d.Problems = append(d.Problems, fmt.Sprintf(
				"%s：内核文件与上游不同（+%d −%d），但没有登记钩子", path, entry.Added, entry.Removed))
		} else {
			if digest != hook.Digest {
				d.Problems = append(d.Problems, fmt.Sprintf(
					"%s：钩子内容与登记不一致（现在是 %s，登记 %s）", path, digest, hook.Digest))
			}
			d.Hooks++
		}
		for _, h := range unmarked {
			d.Problems = append(d.Problems, fmt.Sprintf("%s：%s的改动没有 %s 标记", path, h.Where(), ForkMarker))
		}
	}
	seen[filepath.ToSlash(ForkRegistryPath)] = true
	for path := range reg.Hooks {
		if !seen[path] {
			d.Problems = append(d.Problems, path+"：登记了 hook，但上游没有这个文件")
		}
	}
	for path := range reg.Absent {
		if !seen[path] {
			d.Problems = append(d.Problems, path+"：登记了 absent，但上游没有这个文件")
		}
	}
	owned, err := forkOwnedFiles(root, seen)
	if err != nil {
		d.Problems = append(d.Problems, err.Error())
	}
	d.ForkOwned = len(owned)
	if len(d.Problems) > 0 {
		d.Status = ForkDriftMismatch
		return d
	}
	d.Status = ForkDriftOK
	return d
}

// kernelDirty lists the modified kernel files of the upstream checkout.
func kernelDirty(dir string) []string {
	// The built frontend of the upstream checkout is not compared, so its
	// state is not the baseline's either.
	args := append([]string{"-c", "core.fileMode=false", "status", "--porcelain", "--"}, kernelTrees...)
	args = append(args, kernelRootFiles...)
	args = append(args, ":(exclude)"+kernelWebStatic)
	out, err := gitOutput(dir, args...)
	if err != nil {
		return []string{"读不到 git status：" + err.Error()}
	}
	return splitLines(out)
}

// kernelFiles lists the upstream's kernel files, slash-separated and sorted.
func kernelFiles(upstream string) ([]string, error) {
	var files []string
	for _, tree := range kernelTrees {
		err := filepath.WalkDir(filepath.Join(upstream, tree), func(path string, e os.DirEntry, err error) error {
			if err != nil {
				// A tree the upstream does not have holds no files.
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if e.IsDir() {
				if kernelSkipDirs[e.Name()] {
					return filepath.SkipDir
				}
				return nil
			}
			rel, err := filepath.Rel(upstream, path)
			if err != nil {
				return err
			}
			files = append(files, filepath.ToSlash(rel))
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("遍历上游内核 %s：%w", filepath.Join(upstream, tree), err)
		}
	}
	for _, name := range kernelRootFiles {
		path := filepath.Join(upstream, name)
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			files = append(files, name)
		}
	}
	sort.Strings(files)
	return files, nil
}

// forkOwnedFiles lists the files under the walked trees of this repository
// that the upstream does not have.
func forkOwnedFiles(root string, upstream map[string]bool) ([]string, error) {
	var owned []string
	for _, tree := range kernelTrees {
		err := filepath.WalkDir(filepath.Join(root, tree), func(path string, e os.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if e.IsDir() {
				if kernelSkipDirs[e.Name()] || strings.HasPrefix(e.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			if p := filepath.ToSlash(rel); !upstream[p] {
				owned = append(owned, p)
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("遍历本仓库 %s：%w", filepath.Join(root, tree), err)
		}
	}
	sort.Strings(owned)
	return owned, nil
}

// kernelPath maps an upstream path to this repository's: the directory and
// file names took the same identity rename as the content.
func kernelPath(rel string) string {
	return strings.ReplaceAll(rel, "saker", "zrcin")
}

// kernelIdentity renames the upstream identity to this product's, the
// replacement set the tree was copied with. The three wire type URLs keep the
// upstream spelling: another process matches them literally.
func kernelIdentity(data []byte) []byte {
	data = bytes.ReplaceAll(data, []byte("github.com/kksty/saker"), []byte("github.com/c1ayooo/4zrcin"))
	data = bytes.ReplaceAll(data, []byte("SAKER_"), []byte("ZRCIN_"))
	data = bytes.ReplaceAll(data, []byte("SAKER-"), []byte("ZRCIN-"))
	data = kernelReplaceWord(data, true, []byte("Zrcin"))
	data = kernelReplaceWord(data, false, []byte("4zrcin"))
	data = bytes.ReplaceAll(data, []byte("Saker"), []byte("Zrcin"))
	data = bytes.ReplaceAll(data, []byte("saker"), []byte("zrcin"))
	for _, name := range []string{"WorkDir", "RunGoal", "ToolEnv"} {
		data = bytes.ReplaceAll(data, []byte("type.googleapis.com/zrcin."+name), []byte("type.googleapis.com/saker."+name))
	}
	return data
}

// kernelReplaceWord replaces "Saker" at a word start (the previous byte is not
// an ASCII word character). joined=true takes the occurrences whose last byte
// is followed by a name character; joined=false takes the whole words. They
// are the sed forms \bSaker([A-Za-z0-9_-]) and \bSaker\b in the C locale.
func kernelReplaceWord(data []byte, joined bool, with []byte) []byte {
	out := make([]byte, 0, len(data)+16)
	for i := 0; i < len(data); {
		if bytes.HasPrefix(data[i:], []byte("Saker")) && (i == 0 || !isKernelWord(data[i-1])) {
			end := i + len("Saker")
			hasNext, next := end < len(data), byte(0)
			if hasNext {
				next = data[end]
			}
			nameByte := hasNext && isKernelNameByte(next)
			wordByte := hasNext && isKernelWord(next)
			if joined == nameByte && (joined || !wordByte) {
				out = append(out, with...)
				i = end
				continue
			}
		}
		out = append(out, data[i])
		i++
	}
	return out
}

// kernelShort is the first seven characters of a commit hash.
func kernelShort(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}

func isKernelWord(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_'
}

func isKernelNameByte(b byte) bool {
	return isKernelWord(b) || b == '-'
}

// kernelNormalize makes two copies of one file comparable: CRLF becomes LF
// and Go sources are gofmt-normalised. A file gofmt cannot parse is compared
// as it is, so the difference is reported rather than hidden.
func kernelNormalize(rel string, data []byte) []byte {
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	if strings.HasSuffix(rel, ".go") {
		if formatted, err := format.Source(data); err == nil {
			return formatted
		}
	}
	return data
}

// kernelDigestLen is the length of a hook digest.
const kernelDigestLen = 12

// KernelDigest identifies the exact content of one hooked file pair: the
// normalised upstream and the normalised fork's copy. Any change on either
// side moves it, so a registry digest is a statement about one state.
func KernelDigest(upstream, fork []byte) string {
	h := sha256.New()
	fmt.Fprintf(h, "%d\n", len(upstream))
	h.Write(upstream)
	fmt.Fprintf(h, "%d\n", len(fork))
	h.Write(fork)
	return hex.EncodeToString(h.Sum(nil))[:kernelDigestLen]
}

// ForkDriftShort is the one-line count printed by the gate and the manifest.
func ForkDriftShort(d *ForkDrift) string {
	if d.Status != ForkDriftOK {
		return string(d.Status)
	}
	return fmt.Sprintf("ok（比较 %d：一致 %d，钩子 %d，未随带 %d；自有 %d）",
		d.Files, d.Identical, d.Hooks, d.Absent, d.ForkOwned)
}

// ForkDriftSummary is one terminal line describing a check result.
func ForkDriftSummary(d *ForkDrift) string {
	target := d.Repo + "@" + kernelShort(d.Pinned)
	switch d.Status {
	case ForkDriftSkipped:
		return "内核漂移 skip：" + d.Reason
	case ForkDriftMismatch:
		return fmt.Sprintf("内核漂移 mismatch：%d 个问题（对照 %s，比较 %d）", len(d.Problems), target, d.Files)
	}
	return fmt.Sprintf("内核漂移 %s（对照 %s，来自 %s）", ForkDriftShort(d), target, d.UpstreamOrigin)
}

// ForkDriftMismatchMessage renders a mismatch report with the fix.
func ForkDriftMismatchMessage(d *ForkDrift) string {
	var b strings.Builder
	fmt.Fprintf(&b, "内核文件与登记不一致（%s）：%s", d.Repo+"@"+kernelShort(d.Pinned), ForkDriftShort(d))
	for _, p := range d.Problems {
		b.WriteString("\n  • ")
		b.WriteString(p)
	}
	b.WriteString("\n修复：内核文件只带 " + ForkRegistryPath + " 登记过的改动。" +
		"\n  • 改了一个钩子：确认改动是产品要的，给改动的每一处加 " + ForkMarker + " 注释，" +
		"再把上面打印的摘要写进登记并更新原因。" +
		"\n  • 改了一个没登记的内核文件：把产品逻辑挪进自有文件，内核文件里只留一行调用；确实需要改内核文本时按 FORK.md 登记新钩子。" +
		"\n  • 文件回到了上游原文：删除它的登记。" +
		"\n  • 更新上游内核：按 FORK.md 的升级流程重新生成登记。")
	return b.String()
}
