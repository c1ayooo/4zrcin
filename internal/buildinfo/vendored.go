package buildinfo

// Shared vendored-code drift engine.
//
// 4zrcin copies two classes of files from the cyber-harness checkout: generated
// AOP protocol files (see aopproto.go) and hand-written upstream source (see
// vendoredsource.go). Both are copies of a harness file, both may only change
// the package clause, import paths and a local comment header, and both must
// fail the gate when their code drifts. This file holds the comparison and sync
// engine the two tables share; the tables and their wording live in the two
// table files.
//
// The normalization is the same for both classes: comments and blank lines are
// dropped, the package clause is compared name-independently, the documented
// import rewrites are folded back to the harness form, and CRLF is normalized.
// Generated-file noise (protoc versions, local notes) and a vendored source
// header therefore never read as drift, while every code line does.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/scanner"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// VendoredStatus* are the three states of one vendored drift check.
const (
	// VendoredStatusOK: every vendored file equals its normalized harness source.
	VendoredStatusOK = "ok"
	// VendoredStatusMismatch: at least one pair differs (the gate fails).
	VendoredStatusMismatch = "mismatch"
	// VendoredStatusSkipped: there is no harness checkout to compare against.
	// The fingerprint is still recorded; the gate records a skip and does not
	// fail.
	VendoredStatusSkipped = "skipped"
)

// vendoredFilePair is one row of a vendored table: the harness file, the zrcin
// copy, and the rewrites that turn one into the other. The two tables convert
// their own exported rows into this internal shape so the engine has one input.
type vendoredFilePair struct {
	// Name is the logical name used in messages (never in paths).
	Name string
	// HarnessPath is the source file in the cyber-harness checkout.
	HarnessPath string
	// VendoredPath is the copy in the zrcin checkout.
	VendoredPath string
	// VendoredPackage renames the package clause when vendoring moved a file
	// into a differently named package.
	VendoredPackage string
	// Rewrites are the import-path rewrites for this file.
	Rewrites []AOPProtoRewrite
}

// vendoredRules is the subset of a pair that drives normalization.
type vendoredRules struct {
	VendoredPackage string
	Rewrites        []AOPProtoRewrite
}

// rules is the normalization contract of one pair.
func (p vendoredFilePair) rules() vendoredRules {
	return vendoredRules{VendoredPackage: p.VendoredPackage, Rewrites: p.Rewrites}
}

// vendoredFileDigest is the normalized fingerprint of one vendored file, kept
// per file so a mismatch report and the manifest can name the exact copy.
type vendoredFileDigest struct {
	Path        string `json:"path"`
	HarnessPath string `json:"harness_path"`
	SHA256      string `json:"sha256"`
	// Matched is only meaningful when a harness source was available; a skipped
	// check naturally has no comparison result.
	Matched bool `json:"matched"`
}

// AOPProtoFileDigest is the generated-code spelling of vendoredFileDigest.
type AOPProtoFileDigest = vendoredFileDigest

// vendoredMismatch is one file pair that differed. Line numbers point at the
// first normalized code line that differed in each file (0 when one side ended
// before the other).
type vendoredMismatch struct {
	Path        string `json:"path"`
	HarnessPath string `json:"harness_path"`
	SakerLine   int    `json:"saker_line,omitempty"`
	HarnessLine int    `json:"harness_line,omitempty"`
	Detail      string `json:"detail"`
}

// AOPProtoMismatch is the generated-code spelling of vendoredMismatch.
type AOPProtoMismatch = vendoredMismatch

// vendoredCheckInfo is the result of one drift check; the AOP generated-code
// check (manifest field aop_proto) and the vendored source check share it.
type vendoredCheckInfo struct {
	Status string `json:"status"`
	// Reason explains a skipped status (harness source absent).
	Reason *string `json:"reason,omitempty"`
	// HarnessDir is the compared harness checkout, repository-relative when it
	// lives inside the zrcin root (slash-separated either way).
	HarnessDir string `json:"harness_dir,omitempty"`
	// HarnessCommit is the harness commit when the checkout is a git tree; a
	// source tarball legitimately has none.
	HarnessCommit *string `json:"harness_commit,omitempty"`
	// SHA256 is the aggregate normalized fingerprint of the vendored files. It
	// is independent of whether a harness source was available, so a manifest
	// still identifies the bytes that were built.
	SHA256 string `json:"sha256"`
	// Files is one entry per vendored file, in table order.
	Files []vendoredFileDigest `json:"files"`
	// Mismatches is non-empty exactly when Status is VendoredStatusMismatch.
	Mismatches []vendoredMismatch `json:"mismatches,omitempty"`
}

// AOPProtoInfo is the generated-code spelling of vendoredCheckInfo; it is the
// value stored in the build manifest under aop_proto.
type AOPProtoInfo = vendoredCheckInfo

// vendoredCheckSpec binds one vendored table to the wording and sync path that
// its result reports. The engine is table-agnostic so adding a file never adds
// an if-branch.
type vendoredCheckSpec struct {
	// ShortName prefixes one-line summaries ("AOP proto").
	ShortName string
	// TableTitle names the file set in a skip reason.
	TableTitle string
	// MismatchTitle names the file set in a mismatch report.
	MismatchTitle string
	// Noun names one file in missing-file diagnostics ("生成文件").
	Noun string
	// FingerprintSeed separates the aggregate fingerprints of different tables.
	FingerprintSeed string
	// FixHint is the complete "修复：" paragraph printed on a mismatch.
	FixHint string
	// Pairs are the vendored files in table order.
	Pairs []vendoredFilePair
}

// canonicalVendoredLine is one normalized, comparable code line plus its
// 1-based line number in the original file (for diagnostics).
type canonicalVendoredLine struct {
	text      string
	line      int
	inLiteral bool
}

// canonicalVendoredLines reduces a vendored file to the lines that carry the
// code contract. Comments and blank lines are dropped, import paths are folded
// back to the harness form and the package clause is compared name-independently.
// CRLF is normalized first so a Windows checkout and a Linux checkout compare
// equal.
func canonicalVendoredLines(content []byte, rules vendoredRules) []canonicalVendoredLine {
	text := strings.ReplaceAll(string(content), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	literalLines := multilineStringLines(text, len(lines))
	out := make([]canonicalVendoredLine, 0, len(lines))
	inImports := false
	for i, raw := range lines {
		if literalLines[i] {
			out = append(out, canonicalVendoredLine{text: raw, line: i + 1, inLiteral: true})
			continue
		}
		line := strings.TrimRight(raw, " \t\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		if strings.HasPrefix(trimmed, "import (") {
			inImports = true
		}
		// Import paths are the only place the harness module prefix may differ
		// from the vendored copy. Folding the whole file would also rewrite the
		// go_package path inside the generated raw descriptor string literal,
		// which is length-prefixed wire data: the edit corrupts the descriptor
		// and zrcin panics at init. The raw descriptor must stay byte-identical
		// to the harness file.
		if inImports || strings.HasPrefix(trimmed, "import ") {
			for _, rewrite := range rules.Rewrites {
				line = strings.ReplaceAll(line, rewrite.Vendored, rewrite.Harness)
			}
			if inImports && trimmed == ")" {
				inImports = false
			}
		}
		// The vendored layout renames at most the package clause; the code that
		// follows is what the check compares.
		if strings.HasPrefix(line, "package ") {
			line = "package <normalized>"
		}
		out = append(out, canonicalVendoredLine{text: line, line: i + 1})
	}
	// Import order is not part of the code contract. Vendoring rewrites the
	// module prefix (cyber/aop -> zrcin/internal/aop/pb), and that rewrite can
	// change a package's alphabetical position: the harness file is gofmt-sorted
	// before the rewrite, so the vendored copy may be gofmt-sorted differently.
	// Sorting each import block here compares the imports as a set on both sides
	// instead of forcing the sync path to leave a gofmt-invalid file behind.
	sortVendoredImportBlocks(out)
	return out
}

// multilineStringLines identifies physical lines that contain raw string data.
// Formatting normalization must leave their contents intact.
func multilineStringLines(source string, lineCount int) []bool {
	literalLines := make([]bool, lineCount)
	file := token.NewFileSet().AddFile("vendored.go", -1, len(source))
	var lexer scanner.Scanner
	lexer.Init(file, []byte(source), nil, 0)
	for pos, tok, value := lexer.Scan(); tok != token.EOF; pos, tok, value = lexer.Scan() {
		if tok != token.STRING || !strings.Contains(value, "\n") {
			continue
		}
		first := file.PositionFor(pos, false).Line - 1
		last := first + strings.Count(value, "\n")
		for i := first; i <= last; i++ {
			literalLines[i] = true
		}
	}
	return literalLines
}

// sortVendoredImportBlocks sorts the parenthesized import block lines by their
// normalized text. Import paths were folded back to the harness form first, so
// the comparison is order-insensitive without weakening any other line.
func sortVendoredImportBlocks(lines []canonicalVendoredLine) {
	for i := 0; i < len(lines); i++ {
		if lines[i].inLiteral || strings.TrimSpace(lines[i].text) != "import (" {
			continue
		}
		end := i + 1
		for end < len(lines) && (lines[end].inLiteral || strings.TrimSpace(lines[end].text) != ")") {
			end++
		}
		if end >= len(lines) {
			return
		}
		block := lines[i+1 : end]
		sort.SliceStable(block, func(a, b int) bool { return block[a].text < block[b].text })
		i = end
	}
}

// canonicalVendoredBytes renders the normalized form used for hashing.
func canonicalVendoredBytes(content []byte, rules vendoredRules) []byte {
	var b strings.Builder
	for _, line := range canonicalVendoredLines(content, rules) {
		b.WriteString(line.text)
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

// vendoredFileSHA256 is the normalized digest of one vendored file. Two files
// that differ only in comments, blank lines, package clause or the documented
// import rewrites hash the same.
func vendoredFileSHA256(content []byte, rules vendoredRules) string {
	sum := sha256.Sum256(canonicalVendoredBytes(content, rules))
	return hex.EncodeToString(sum[:])
}

// compareVendoredFiles returns the first normalized difference, or nil when the
// vendored copy matches the harness source.
func compareVendoredFiles(vendored, harness []byte, pair vendoredFilePair) *vendoredMismatch {
	rules := pair.rules()
	vendoredLines := canonicalVendoredLines(vendored, rules)
	harnessLines := canonicalVendoredLines(harness, rules)
	mismatch := &vendoredMismatch{Path: pair.VendoredPath, HarnessPath: pair.HarnessPath}
	limit := len(vendoredLines)
	if len(harnessLines) < limit {
		limit = len(harnessLines)
	}
	for i := 0; i < limit; i++ {
		if vendoredLines[i].text == harnessLines[i].text {
			continue
		}
		mismatch.SakerLine = vendoredLines[i].line
		mismatch.HarnessLine = harnessLines[i].line
		mismatch.Detail = fmt.Sprintf("zrcin 第 %d 行 %s 与 harness 第 %d 行 %s 不同",
			vendoredLines[i].line, clipText(vendoredLines[i].text, 160),
			harnessLines[i].line, clipText(harnessLines[i].text, 160))
		return mismatch
	}
	switch {
	case len(vendoredLines) > len(harnessLines):
		mismatch.SakerLine = vendoredLines[limit].line
		mismatch.Detail = fmt.Sprintf("zrcin 从第 %d 行起多出 %d 行规范化代码",
			vendoredLines[limit].line, len(vendoredLines)-len(harnessLines))
	case len(harnessLines) > len(vendoredLines):
		mismatch.HarnessLine = harnessLines[limit].line
		mismatch.Detail = fmt.Sprintf("zrcin 缺少 %d 行规范化代码（harness 从第 %d 行起）",
			len(harnessLines)-len(vendoredLines), harnessLines[limit].line)
	default:
		return nil
	}
	return mismatch
}

// vendoredContent turns one harness file into a vendored copy without a local
// header: line endings are normalized, the documented import rewrites are
// applied, and the package clause is renamed when the vendored file lives in a
// differently named package. Nothing else is edited, so generated output stays a
// verbatim copy.
//
// Only import lines are rewritten. The generated raw descriptor encodes the
// upstream go_package path inside a length-prefixed Go string; a whole-file
// replacement would change the string length without updating the descriptor and
// the protobuf runtime would panic when it parses it.
func vendoredContent(harnessContent []byte, rules vendoredRules) []byte {
	text := strings.ReplaceAll(string(harnessContent), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	inImports := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "import (") {
			inImports = true
		}
		if inImports || strings.HasPrefix(trimmed, "import ") {
			for _, rewrite := range rules.Rewrites {
				lines[i] = strings.ReplaceAll(lines[i], rewrite.Harness, rewrite.Vendored)
			}
			if inImports && trimmed == ")" {
				inImports = false
			}
		}
	}
	text = strings.Join(lines, "\n")
	if pkg := strings.TrimSpace(rules.VendoredPackage); pkg != "" {
		text = renameVendoredPackage(text, pkg)
	}
	return []byte(text)
}

// renameVendoredPackage rewrites the first package clause of a copied file.
func renameVendoredPackage(text, pkg string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if !strings.HasPrefix(strings.TrimSpace(line), "package ") {
			continue
		}
		indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		lines[i] = indent + "package " + pkg
		break
	}
	return strings.Join(lines, "\n")
}

// checkVendoredFiles compares one vendored table with its harness source. It
// never returns an error: a missing harness checkout is VendoredStatusSkipped
// and one or more mismatches are reported in the result; the caller (the gate)
// decides whether a mismatch fails the run. The vendor fingerprint is computed in
// every state, because the manifest must describe the bytes compiled even when
// there was nothing to compare them against.
func checkVendoredFiles(root, harnessDir string, spec vendoredCheckSpec) *vendoredCheckInfo {
	info := &vendoredCheckInfo{Status: VendoredStatusOK}

	fingerprint := sha256.New()
	_, _ = io.WriteString(fingerprint, spec.FingerprintSeed)
	vendored := make(map[string][]byte, len(spec.Pairs))
	for _, pair := range spec.Pairs {
		content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(pair.VendoredPath)))
		digest := "missing"
		if err == nil {
			digest = vendoredFileSHA256(content, pair.rules())
			vendored[pair.VendoredPath] = content
		}
		fmt.Fprintf(fingerprint, "%s\x00%s\n", pair.VendoredPath, digest)
		info.Files = append(info.Files, vendoredFileDigest{
			Path:        pair.VendoredPath,
			HarnessPath: pair.HarnessPath,
			SHA256:      digest,
		})
	}
	info.SHA256 = hex.EncodeToString(fingerprint.Sum(nil))

	resolved := strings.TrimSpace(harnessDir)
	if resolved != "" {
		resolved = absFrom(root, resolved)
		info.HarnessDir = manifestPath(root, resolved)
	}
	if resolved == "" || !isHarnessDir(resolved) {
		info.Status = VendoredStatusSkipped
		info.Reason = ptr(vendoredSkipReason(root, resolved, spec.TableTitle))
		return info
	}
	if commit, err := harnessCommit(resolved); err == nil && commit != "" {
		info.HarnessCommit = ptr(commit)
	}

	for i, pair := range spec.Pairs {
		harnessContent, err := os.ReadFile(filepath.Join(resolved, filepath.FromSlash(pair.HarnessPath)))
		if err != nil {
			info.Mismatches = append(info.Mismatches, vendoredMismatch{
				Path:        pair.VendoredPath,
				HarnessPath: pair.HarnessPath,
				Detail:      "harness 源缺少该" + spec.Noun + "：" + pair.HarnessPath + "（先更新 harness checkout）",
			})
			continue
		}
		vendoredContent, ok := vendored[pair.VendoredPath]
		if !ok {
			info.Mismatches = append(info.Mismatches, vendoredMismatch{
				Path:        pair.VendoredPath,
				HarnessPath: pair.HarnessPath,
				Detail:      "zrcin 缺少 vendored " + spec.Noun + "：" + pair.VendoredPath,
			})
			continue
		}
		if mismatch := compareVendoredFiles(vendoredContent, harnessContent, pair); mismatch != nil {
			info.Mismatches = append(info.Mismatches, *mismatch)
			continue
		}
		info.Files[i].Matched = true
	}
	if len(info.Mismatches) > 0 {
		info.Status = VendoredStatusMismatch
	}
	return info
}

// vendoredSkipReason explains a skipped drift check in gate-readable words.
func vendoredSkipReason(root, harnessDir, tableTitle string) string {
	where := "未指定 harness 源码目录"
	if strings.TrimSpace(harnessDir) != "" {
		where = "harness 源码缺失（" + manifestPath(root, harnessDir) + "）"
	}
	return where + "：无法逐对比较 " + tableTitle + "；可用 -harness-dir、HARNESS_DIR、.build/harness-src 或同父目录 cyber-harness 指向 harness 源"
}

// vendoredMismatchMessage renders a mismatch report with the fix command. It is
// the message the gate prints when the drift check fails.
func vendoredMismatchMessage(info *vendoredCheckInfo, spec vendoredCheckSpec) string {
	if info == nil {
		return spec.MismatchTitle + "与 harness 源不一致"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s与 harness 源不一致（共 %d 对文件，%d 个不同）", spec.MismatchTitle, len(spec.Pairs), len(info.Mismatches))
	if info.HarnessDir != "" {
		fmt.Fprintf(&b, "；harness 源 %s", info.HarnessDir)
		if info.HarnessCommit != nil {
			fmt.Fprintf(&b, "@%s", *info.HarnessCommit)
		}
	}
	b.WriteString("：\n")
	const maxReported = 10
	for i, mismatch := range info.Mismatches {
		if i == maxReported {
			fmt.Fprintf(&b, "  …… 另有 %d 个文件不一致\n", len(info.Mismatches)-maxReported)
			break
		}
		fmt.Fprintf(&b, "  %s ≠ %s：%s\n", mismatch.Path, mismatch.HarnessPath, mismatch.Detail)
	}
	b.WriteString(spec.FixHint)
	return b.String()
}

// vendoredSummary is one terminal line describing a check result.
func vendoredSummary(info *vendoredCheckInfo, spec vendoredCheckSpec) string {
	if info == nil {
		return spec.ShortName + "：未检查"
	}
	switch info.Status {
	case VendoredStatusSkipped:
		return fmt.Sprintf("%s：跳过（%s）", spec.ShortName, dashPtr(info.Reason))
	case VendoredStatusMismatch:
		return fmt.Sprintf("%s：%d/%d 个文件与 harness 源不一致", spec.ShortName, len(info.Mismatches), len(info.Files))
	default:
		return fmt.Sprintf("%s：%d 个文件一致，fingerprint=%s%s", spec.ShortName, len(info.Files), info.SHA256, vendoredCommitSuffix(info))
	}
}

// vendoredCommitSuffix renders "（harness <dir>@<commit>）" for summaries.
func vendoredCommitSuffix(info *vendoredCheckInfo) string {
	if info.HarnessDir == "" {
		return ""
	}
	commit := ""
	if info.HarnessCommit != nil {
		commit = "@" + *info.HarnessCommit
	}
	return "（harness " + info.HarnessDir + commit + "）"
}

// vendoredSyncFile is one copy performed by a sync.
type vendoredSyncFile struct {
	Path        string `json:"path"`
	HarnessPath string `json:"harness_path"`
	Written     bool   `json:"written"`
}

// AOPProtoSyncFile is the generated-code spelling of vendoredSyncFile.
type AOPProtoSyncFile = vendoredSyncFile

// vendoredSyncResult reports what a sync did.
type vendoredSyncResult struct {
	HarnessDir    string             `json:"harness_dir"`
	HarnessCommit *string            `json:"harness_commit,omitempty"`
	DryRun        bool               `json:"dry_run"`
	Files         []vendoredSyncFile `json:"files"`
}

// AOPProtoSyncResult is the generated-code spelling of vendoredSyncResult.
type AOPProtoSyncResult = vendoredSyncResult

// vendoredCopyFunc renders the zrcin copy of one harness file. Generated files
// use the documented import/package rewrites; vendored sources also prepend a
// local source header that records the checkout they came from.
type vendoredCopyFunc func(harnessContent []byte, pair vendoredFilePair, commit string) []byte

// syncVendoredFiles copies one vendored table from the harness checkout into
// zrcin, applying only the documented rewrites. The upgrade path is a table
// entry, never a hand edit.
func syncVendoredFiles(root, harnessDir string, spec vendoredCheckSpec, copyFile vendoredCopyFunc, dryRun bool) (*vendoredSyncResult, error) {
	resolved := strings.TrimSpace(harnessDir)
	if resolved == "" {
		return nil, fmt.Errorf("缺少 harness 源码目录：%s", HarnessCloneHint(root))
	}
	resolved = absFrom(root, resolved)
	if !isHarnessDir(resolved) {
		return nil, fmt.Errorf("找不到 harness 源码（%s）：%s", manifestPath(root, resolved), HarnessCloneHint(root))
	}
	result := &vendoredSyncResult{HarnessDir: manifestPath(root, resolved), DryRun: dryRun}
	commit := ""
	if checkedOut, err := harnessCommit(resolved); err == nil && checkedOut != "" {
		result.HarnessCommit = ptr(checkedOut)
		commit = checkedOut
	}
	for _, pair := range spec.Pairs {
		content, err := os.ReadFile(filepath.Join(resolved, filepath.FromSlash(pair.HarnessPath)))
		if err != nil {
			return nil, fmt.Errorf("harness 源缺少%s %s（先更新 harness checkout）：%w", spec.Noun, pair.HarnessPath, err)
		}
		vendored := copyFile(content, pair, commit)
		dst := filepath.Join(root, filepath.FromSlash(pair.VendoredPath))
		existing, readErr := os.ReadFile(dst)
		written := readErr != nil || !bytes.Equal(existing, vendored)
		if written && !dryRun {
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return nil, fmt.Errorf("创建目录 %s：%w", filepath.Dir(dst), err)
			}
			if err := os.WriteFile(dst, vendored, 0o644); err != nil {
				return nil, fmt.Errorf("写入 %s：%w", pair.VendoredPath, err)
			}
		}
		result.Files = append(result.Files, vendoredSyncFile{
			Path:        pair.VendoredPath,
			HarnessPath: pair.HarnessPath,
			Written:     written,
		})
	}
	return result, nil
}

// copyVendoredProtocolFile is the copy function for generated AOP files: only
// the documented import rewrites and package rename are applied.
func copyVendoredProtocolFile(harnessContent []byte, pair vendoredFilePair, _ string) []byte {
	return vendoredContent(harnessContent, pair.rules())
}
