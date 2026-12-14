package buildinfo

// Vendored hand-written source drift guard.
//
// cyber-harness defines the IOA v1 application protocol in
// core/collaboration/message.go. 4zrcin must understand those records but does
// not take a Go module dependency on the harness, so it keeps a copy under
// internal/ioa/protocol. The copy is plain Go source that only imports the
// standard library; the only edits are the package clause (collaboration ->
// protocol) and a local header that records the checkout it came from.
//
// The copy must not drift: a new event or validation rule in the harness would
// otherwise be silently ignored or wrongly rejected by the observer. The gate
// compares it with the harness file using the shared normalization in
// vendored.go (comments/blank lines dropped, package compared name-
// independently, documented import rewrites folded back, CRLF normalized), so
// the header and the vendored commit never read as drift while every code line
// does.
//
// Keep VendoredSources in sync with CONTRIBUTING.md and
// internal/ioa/protocol/README.md.

import (
	"strings"
)

// VendoredSourceFile is one vendored hand-written Go source file and the
// harness file it is copied from. Paths are slash-separated and relative to the
// respective repository root.
type VendoredSourceFile struct {
	// Name is the logical source name used in messages (never in paths).
	Name string
	// HarnessPath is the source file in the cyber-harness checkout.
	HarnessPath string
	// VendoredPath is the copy in the zrcin checkout.
	VendoredPath string
	// VendoredPackage renames the source file's package clause.
	VendoredPackage string
	// Rewrites are the import-path rewrites for this file.
	Rewrites []AOPProtoRewrite
	// HeaderTemplate is prepended to the copied source. {{commit}} is replaced
	// with the copied harness commit (or "unknown" for a non-git source tree).
	HeaderTemplate string
}

// VendoredSources is the complete vendored source set.
var VendoredSources = []VendoredSourceFile{
	{
		Name:            "ioa/protocol",
		HarnessPath:     "core/collaboration/message.go",
		VendoredPath:    "internal/ioa/protocol/message.go",
		VendoredPackage: "protocol",
		HeaderTemplate: "// Vendored from cyber-harness (github.com/chainreactors/cyber).\n" +
			"//\n" +
			"// Source: core/collaboration/message.go\n" +
			"// Checkout: c1ayooo/cyber-harness @ {{commit}} (4z: the project's harness fork)\n" +
			"//\n" +
			"// Only the package clause and this header differ from the upstream file.\n" +
			"// Do not hand-edit: sync with `go run ./cmd/zrcin-gate -sync-vendored-sources`\n" +
			"// and see internal/ioa/protocol/README.md.",
	},
}

// vendoredSourceFixHint is printed when the vendored source drifted from the
// harness definition.
const vendoredSourceFixHint = "修复：从 harness 源重新同步 vendored Go 源文件（只复制上游源文件，只改 package 与来源头）：\n" +
	"  go run ./cmd/zrcin-gate -sync-vendored-sources\n" +
	"不要手改 vendored 源文件；升级流程见 CONTRIBUTING.md 与 internal/ioa/protocol/README.md。"

// VendoredSourceInfo is the result of one vendored source drift check.
type VendoredSourceInfo = vendoredCheckInfo

// VendoredSourceSyncFile is one copy performed by SyncVendoredSources.
type VendoredSourceSyncFile = vendoredSyncFile

// VendoredSourceSyncResult reports what SyncVendoredSources did.
type VendoredSourceSyncResult = vendoredSyncResult

// pair converts the exported table row into the shared engine shape.
func (f VendoredSourceFile) pair() vendoredFilePair {
	return vendoredFilePair{
		Name:            f.Name,
		HarnessPath:     f.HarnessPath,
		VendoredPath:    f.VendoredPath,
		VendoredPackage: f.VendoredPackage,
		Rewrites:        f.Rewrites,
	}
}

// vendoredSourceSpec binds the source table to its gate wording.
func vendoredSourceSpec() vendoredCheckSpec {
	pairs := make([]vendoredFilePair, 0, len(VendoredSources))
	for _, file := range VendoredSources {
		pairs = append(pairs, file.pair())
	}
	return vendoredCheckSpec{
		ShortName:       "vendored 源",
		TableTitle:      "vendored Go 源文件",
		MismatchTitle:   "vendored Go 源文件",
		Noun:            "源文件",
		FingerprintSeed: "zrcin-vendored-source-v1\n",
		FixHint:         vendoredSourceFixHint,
		Pairs:           pairs,
	}
}

// VendoredSourceSHA256 is the normalized digest of one vendored source file. A
// file that differs only in header comments, blank lines or the package clause
// hashes the same.
func VendoredSourceSHA256(content []byte, file VendoredSourceFile) string {
	return vendoredFileSHA256(content, vendoredRules{VendoredPackage: file.VendoredPackage, Rewrites: file.Rewrites})
}

// VendoredSourceContent turns one harness source file into the vendored copy:
// the header is prepended, the package clause is renamed, and the body after the
// package clause is copied verbatim. commit is recorded in the header.
func VendoredSourceContent(harnessContent []byte, file VendoredSourceFile, commit string) []byte {
	return vendoredSourceCopy(harnessContent, file.pair(), file.HeaderTemplate, commit)
}

// vendoredSourceCopy is the table-agnostic copy body used by the sync path. The
// upstream package doc comment is replaced by the vendored header; everything
// from the package clause down is copied verbatim.
func vendoredSourceCopy(harnessContent []byte, pair vendoredFilePair, header, commit string) []byte {
	text := strings.ReplaceAll(string(harnessContent), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	packageAt := -1
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "package ") {
			packageAt = i
			break
		}
	}
	if packageAt < 0 {
		// Not a Go source file we can vendor. Copy it whole so the drift check
		// reports the difference instead of writing a truncated file.
		packageAt = 0
	}
	body := append([]string(nil), lines[packageAt:]...)
	if pkg := strings.TrimSpace(pair.VendoredPackage); pkg != "" && len(body) > 0 {
		body[0] = "package " + pkg
	}
	var b strings.Builder
	b.WriteString(strings.ReplaceAll(header, "{{commit}}", vendoredHeaderCommit(commit)))
	b.WriteString("\n")
	for _, line := range body {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return []byte(strings.TrimRight(b.String(), "\n") + "\n")
}

// vendoredHeaderCommit renders the commit recorded in a vendored header.
func vendoredHeaderCommit(commit string) string {
	commit = strings.TrimSpace(commit)
	if commit == "" {
		return "unknown"
	}
	return commit
}

// CheckVendoredSources compares every vendored source file with the harness
// source. Like CheckAOPProto it never returns an error: a missing harness
// checkout is VendoredStatusSkipped and mismatches are reported in the result.
func CheckVendoredSources(root, harnessDir string) *VendoredSourceInfo {
	return checkVendoredFiles(root, harnessDir, vendoredSourceSpec())
}

// VendoredSourceSkipReason explains a skipped source check in gate-readable
// words.
func VendoredSourceSkipReason(root, harnessDir string) string {
	return vendoredSkipReason(root, harnessDir, vendoredSourceSpec().TableTitle)
}

// VendoredSourceMismatchMessage renders a source mismatch report with the fix
// command.
func VendoredSourceMismatchMessage(info *VendoredSourceInfo) string {
	return vendoredMismatchMessage(info, vendoredSourceSpec())
}

// VendoredSourceSummary is one terminal line describing a source check result.
func VendoredSourceSummary(info *VendoredSourceInfo) string {
	return vendoredSummary(info, vendoredSourceSpec())
}

// SyncVendoredSources copies the vendored source files from the harness
// checkout, recording the checked-out commit in the vendored header. dryRun
// reports what would be written without touching the tree.
func SyncVendoredSources(root, harnessDir string, dryRun bool) (*VendoredSourceSyncResult, error) {
	headers := make(map[string]string, len(VendoredSources))
	for _, file := range VendoredSources {
		headers[file.VendoredPath] = file.HeaderTemplate
	}
	return syncVendoredFiles(root, harnessDir, vendoredSourceSpec(), func(harnessContent []byte, pair vendoredFilePair, commit string) []byte {
		return vendoredSourceCopy(harnessContent, pair, headers[pair.VendoredPath], commit)
	}, dryRun)
}
