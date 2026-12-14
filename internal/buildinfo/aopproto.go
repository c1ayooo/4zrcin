package buildinfo

// Vendored AOP generated-code drift guard.
//
// zrcin does not own the AOP wire protocol: the generated files under
// internal/aop/{pb,pty,traffic,tool,types,operation,guardrail} are copies of
// the cyber-harness generated files, with only the import paths (and the rare
// package clause) rewritten for the internal/aop layout. A silent difference
// between the copy and its upstream would either fail to compile or, worse,
// compile into a different wire format, so the gate compares every pair before
// building and the build manifest records the fingerprint that was compared.
//
// The comparison is on a normalized form, not on raw bytes, because the two
// repositories legitimately differ in generated-file noise:
//
//   - the "// Code generated ... versions: protoc-gen-go vX / protoc vY" header
//     lines move whenever either checkout is regenerated with a different
//     protoc toolchain;
//   - the package clause is renamed for a vendored layout that lives in a
//     differently named package;
//   - imports point at github.com/c1ayooo/4zrcin/internal/aop/... instead of
//     github.com/chainreactors/cyber/aop/...;
//   - zrcin occasionally adds a local comment explaining why a file is
//     vendored.
//
// Comments (including those generator header version lines) and blank lines are
// therefore dropped, the package clause is compared name-independently, and the
// documented import rewrites are folded back to the harness form before the
// SHA-256 is taken. Everything else — message descriptors, field numbers, enum
// values, raw descriptor bytes — is compared, which is exactly the wire
// contract. The engine is shared with the vendored source guard in
// vendored.go/vendoredsource.go. A missing harness checkout is a recorded skip,
// never a failure; the gate already has its own rule for a harness source it
// needs to build.

import (
	"fmt"
	"slices" // 4z
	"strings"
)

// AOPProtoStatus* are the three states of one check run. They are the
// generated-code names of the shared vendored check states.
const (
	// AOPProtoStatusOK: every vendored file equals its normalized harness source.
	AOPProtoStatusOK = VendoredStatusOK
	// AOPProtoStatusMismatch: at least one pair differs (the gate fails).
	AOPProtoStatusMismatch = VendoredStatusMismatch
	// AOPProtoStatusSkipped: there is no harness checkout to compare against.
	// The manifest still records the vendored fingerprint; the gate records a
	// skip and does not fail.
	AOPProtoStatusSkipped = VendoredStatusSkipped
)

// AOPProtoRewrite is one import-path rewrite between the harness generated file
// and the vendored copy. When one harness path is a prefix of another, the
// longer path must be listed first so the base rewrite cannot consume it.
type AOPProtoRewrite struct {
	Harness  string
	Vendored string
}

const (
	harnessAOPProto      = "github.com/chainreactors/cyber/aop"
	harnessAOPOperation  = harnessAOPProto + "/operation"
	harnessCoreTypes     = "github.com/chainreactors/cyber/core/types"
	harnessCoreDecision  = "github.com/chainreactors/cyber/core/decision" // 4z
	vendoredAOPProto     = "github.com/c1ayooo/4zrcin/internal/aop/pb"
	vendoredAOPOperation = "github.com/c1ayooo/4zrcin/internal/aop/operation"
	vendoredCoreTypes    = "github.com/c1ayooo/4zrcin/internal/aop/types"
	vendoredCoreDecision = "github.com/c1ayooo/4zrcin/internal/aop/decision" // 4z
)

// aopProtoImportRewrites is shared by every vendored file: the generated code
// imports the sibling protocol packages, and zrcin's copies must resolve them
// inside internal/aop instead of the harness module.
var aopProtoImportRewrites = []AOPProtoRewrite{
	{Harness: harnessAOPOperation, Vendored: vendoredAOPOperation},
	{Harness: harnessAOPProto, Vendored: vendoredAOPProto},
}

// aopTypesImportRewrites is for the type packages: they import the AOP stream
// types (aop/...) and the shared harness types (core/types), and zrcin's copies
// resolve both inside internal/aop.
var aopTypesImportRewrites = []AOPProtoRewrite{
	{Harness: harnessAOPOperation, Vendored: vendoredAOPOperation},
	{Harness: harnessAOPProto, Vendored: vendoredAOPProto},
	{Harness: harnessCoreTypes, Vendored: vendoredCoreTypes},
}

// AOPProtoFile is one vendored generated file and the harness file it is copied
// from. Paths are slash-separated and relative to the respective repository
// root.
type AOPProtoFile struct {
	// Name is the logical protocol name used in messages (never in paths).
	Name string
	// HarnessPath is the generated file in the cyber-harness checkout.
	HarnessPath string
	// VendoredPath is the copy in the zrcin checkout.
	VendoredPath string
	// VendoredPackage renames the generated package clause when vendoring moved
	// a file into a differently named package. No current AOP row needs it (the
	// core/types files keep their upstream package name); the engine and the
	// vendored-source table share the field.
	VendoredPackage string
	// Rewrites are the import-path rewrites for this file.
	Rewrites []AOPProtoRewrite
}

// AOPProtoFiles is the complete vendored AOP generated-file set. Keep it in sync
// with the directories listed in CONTRIBUTING.md and internal/aop/pb/README.md.
var AOPProtoFiles = []AOPProtoFile{
	{Name: "aop/chat", HarnessPath: "aop/chat.pb.go", VendoredPath: "internal/aop/pb/chat.pb.go"},
	{Name: "aop/content", HarnessPath: "aop/content.pb.go", VendoredPath: "internal/aop/pb/content.pb.go"},
	{Name: "aop/envelope", HarnessPath: "aop/envelope.pb.go", VendoredPath: "internal/aop/pb/envelope.pb.go"},
	{Name: "aop/event", HarnessPath: "aop/event.pb.go", VendoredPath: "internal/aop/pb/event.pb.go"},
	{Name: "aop/protocol", HarnessPath: "aop/protocol.pb.go", VendoredPath: "internal/aop/pb/protocol.pb.go"},
	{Name: "aop/value", HarnessPath: "aop/value.pb.go", VendoredPath: "internal/aop/pb/value.pb.go"},
	{Name: "aop/operation", HarnessPath: "aop/operation/protocol.pb.go", VendoredPath: "internal/aop/operation/protocol.pb.go"},
	{Name: "aop/pty", HarnessPath: "aop/pty/protocol.pb.go", VendoredPath: "internal/aop/pty/protocol.pb.go"},
	{Name: "aop/tool", HarnessPath: "aop/tool/protocol.pb.go", VendoredPath: "internal/aop/tool/protocol.pb.go", Rewrites: aopProtoImportRewrites},
	{Name: "aop/traffic", HarnessPath: "aop/traffic/protocol.pb.go", VendoredPath: "internal/aop/traffic/protocol.pb.go", Rewrites: aopProtoImportRewrites},
	// The type packages upstream generate into core/types; they are vendored
	// together in internal/aop/types so the generated files keep their
	// same-package references (agent.pb.go names CommandSpec unqualified) and
	// zrcin decodes the harness's typed extensions from the generated code
	// instead of a hand-written copy of the field numbers.
	{Name: "types/command", HarnessPath: "core/types/command.pb.go", VendoredPath: "internal/aop/types/command.pb.go", Rewrites: aopTypesImportRewrites},
	{Name: "types/agent", HarnessPath: "core/types/agent.pb.go", VendoredPath: "internal/aop/types/agent.pb.go", Rewrites: aopTypesImportRewrites},
	{Name: "types/chat", HarnessPath: "core/types/chat.pb.go", VendoredPath: "internal/aop/types/chat.pb.go", Rewrites: aopTypesImportRewrites},
	{Name: "types/config", HarnessPath: "core/types/config.pb.go", VendoredPath: "internal/aop/types/config.pb.go"},
	{Name: "exts/guardrail", HarnessPath: "exts/guardrail/guardrail.pb.go", VendoredPath: "internal/aop/guardrail/guardrail.pb.go", Rewrites: aopProtoImportRewrites},
	// 4z: the product's Hub-facing pages read more generated packages — the scan
	// service and artifact sync (scan jobs), the Hub status and the judge-event
	// library — plus the two the latter imports.
	{Name: "types/system", HarnessPath: "core/types/system.pb.go", VendoredPath: "internal/aop/types/system.pb.go", Rewrites: aopTypesImportRewrites},
	{Name: "types/artifact", HarnessPath: "core/types/artifact.pb.go", VendoredPath: "internal/aop/types/artifact.pb.go", Rewrites: aopTypesImportRewrites},
	{Name: "aop/file", HarnessPath: "aop/file/protocol.pb.go", VendoredPath: "internal/aop/file/protocol.pb.go"},
	{Name: "core/decision", HarnessPath: "core/decision/claim.pb.go", VendoredPath: "internal/aop/decision/claim.pb.go"},
	{Name: "exts/jev", HarnessPath: "exts/jev/jev.pb.go", VendoredPath: "internal/aop/jev/jev.pb.go", Rewrites: append(slices.Clone(aopProtoImportRewrites), AOPProtoRewrite{Harness: harnessCoreDecision, Vendored: vendoredCoreDecision})},
	{Name: "web/scan", HarnessPath: "pkg/web/scan/scan.pb.go", VendoredPath: "internal/aop/webscan/scan.pb.go", Rewrites: aopProtoImportRewrites},
}

// aopProtoSpec binds the generated-file table to its gate wording. The pairs are
// rebuilt from AOPProtoFiles so the table stays the single source of paths.
func aopProtoSpec() vendoredCheckSpec {
	pairs := make([]vendoredFilePair, 0, len(AOPProtoFiles))
	for _, file := range AOPProtoFiles {
		pairs = append(pairs, vendoredFilePair{
			Name:            file.Name,
			HarnessPath:     file.HarnessPath,
			VendoredPath:    file.VendoredPath,
			VendoredPackage: file.VendoredPackage,
			Rewrites:        file.Rewrites,
		})
	}
	return vendoredCheckSpec{
		ShortName:       "AOP proto",
		TableTitle:      "vendored AOP 生成文件",
		MismatchTitle:   "AOP 生成代码",
		Noun:            "生成文件",
		FingerprintSeed: "zrcin-aop-proto-v1\n",
		FixHint: "修复：从 harness 源重新同步 vendored 生成文件（只复制上游生成文件，不改语义）：\n" +
			"  Windows:     pwsh -File scripts/sync-aop-protos.ps1\n" +
			"  Linux/macOS: ./scripts/sync-aop-protos.sh\n" +
			"不要手改 vendored 的 .pb.go；升级流程见 CONTRIBUTING.md。",
		Pairs: pairs,
	}
}

// AOPProtoFileSHA256 is the normalized digest of one generated file. Two files
// that differ only in generator version header, local comments, package clause
// or the documented import rewrites hash the same.
func AOPProtoFileSHA256(content []byte, file AOPProtoFile) string {
	return vendoredFileSHA256(content, vendoredRules{VendoredPackage: file.VendoredPackage, Rewrites: file.Rewrites})
}

// AOPProtoVendoredContent turns one harness generated file into the copy zrcin
// keeps: line endings are normalized, the documented import rewrites are
// applied, and the package clause is renamed when the vendored file lives in a
// differently named package. Nothing else is edited, so the output stays a
// verbatim copy of the generated code.
func AOPProtoVendoredContent(harnessContent []byte, file AOPProtoFile) []byte {
	return vendoredContent(harnessContent, vendoredRules{VendoredPackage: file.VendoredPackage, Rewrites: file.Rewrites})
}

// CheckAOPProto compares every vendored AOP generated file with the harness
// source. It never returns an error: a missing harness checkout is
// AOPProtoStatusSkipped and one or more mismatches are reported in the result;
// the caller (the gate) decides whether a mismatch fails the run. The vendor
// fingerprint is computed in every state, because the manifest must describe the
// bytes compiled even when there was nothing to compare them against.
func CheckAOPProto(root, harnessDir string) *AOPProtoInfo {
	return checkVendoredFiles(root, harnessDir, aopProtoSpec())
}

// AOPProtoSkipReason explains a skipped drift check in gate-readable words.
func AOPProtoSkipReason(root, harnessDir string) string {
	return vendoredSkipReason(root, harnessDir, aopProtoSpec().TableTitle)
}

// AOPProtoMismatchMessage renders a mismatch report with the fix command. It is
// the message the gate prints when the drift check fails.
func AOPProtoMismatchMessage(info *AOPProtoInfo) string {
	return vendoredMismatchMessage(info, aopProtoSpec())
}

// AOPProtoSummary is one terminal line describing a check result.
func AOPProtoSummary(info *AOPProtoInfo) string {
	return vendoredSummary(info, aopProtoSpec())
}

// SyncAOPProto copies the generated AOP files from the harness checkout into
// zrcin, applying only the documented import/package rewrites. It is the
// upgrade path behind scripts/sync-aop-protos.*: generated code is never edited
// by hand, it is replaced by the upstream copy. dryRun reports what would be
// written without touching the tree.
func SyncAOPProto(root, harnessDir string, dryRun bool) (*AOPProtoSyncResult, error) {
	return syncVendoredFiles(root, harnessDir, aopProtoSpec(), copyVendoredProtocolFile, dryRun)
}

// harnessCommit returns the checked-out commit of a secondary checkout; "" for
// a source tree that is not a git checkout (a release tarball is legitimate).
func harnessCommit(dir string) (string, error) {
	out, err := gitOutput(dir, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	commit := strings.TrimSpace(out)
	if commit == "" {
		return "", fmt.Errorf("空 commit")
	}
	return commit, nil
}
