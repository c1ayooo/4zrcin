package aopexec

// Evidence return for nodes without a shared case directory (docs/01 §15).
// A node started with --evidence ships every changed case-directory file to
// the control plane as a 4zrcin.Artifact sidecar riding an AOP event. This
// file lands those bytes into the control plane's case directory: the path is
// cleaned and confined, the digest and size are verified against the sidecar,
// an identical file is skipped rather than rewritten, and the write is atomic.
// Every failure becomes a journal event; nothing is dropped quietly.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	pb "github.com/chainreactors/cyber/aop"
	"github.com/chainreactors/cyber/aop/payloads"

	"github.com/c1ayooo/4zrcin/internal/executor"
)

// evidenceEvents lands one AOP event's evidence sidecars and returns the
// journal events describing what landed. A landed file is one kind=evidence
// row (path, size, digest; identical marks a byte-for-byte skip); a failed
// landing is a kind=error row that names the file and the reason. The rows are
// bookkeeping: they are emitted beside the carrier event and never absorbed
// into the run result, so a landing problem does not fail a turn that did its
// work — the gap stays explicit instead.
func evidenceEvents(workDir string, ev *pb.Event) []executor.Event {
	// The URL check is cheap and runs first: a full event translation costs a
	// protojson marshal, and almost no event carries sidecars.
	saw := false
	for _, sidecar := range ev.GetExtensions() {
		if _, ok := payloads.ParseArtifact(sidecar); ok {
			saw = true
			break
		}
	}
	if !saw {
		return nil
	}
	decoded := event(ev)
	if len(decoded.Evidence) == 0 {
		return nil
	}
	out := make([]executor.Event, 0, len(decoded.Evidence))
	for _, artifact := range decoded.Evidence {
		row := executor.Event{
			Kind:           executor.KindEvidence,
			ID:             decoded.ID,
			TurnID:         decoded.TurnID,
			SessionID:      decoded.SessionID,
			At:             time.Now(),
			EvidencePath:   artifact.Path,
			EvidenceBytes:  len(artifact.Data),
			EvidenceSHA256: artifact.SHA256,
		}
		identical, err := landEvidence(workDir, artifact)
		if err != nil {
			row.Kind = executor.KindError
			row.Text = truncate("证据落盘失败 "+artifact.Path+"："+err.Error(), 400)
			out = append(out, row)
			continue
		}
		row.EvidenceSame = identical
		if identical {
			row.Text = truncate("证据与案例目录现有文件一致，跳过写入："+artifact.Path, 400)
		} else {
			row.Text = truncate("证据落盘："+artifact.Path, 400)
		}
		out = append(out, row)
	}
	return out
}

// landEvidence writes one evidence sidecar into the case directory. identical
// is true when the case already held the same bytes: nothing was rewritten.
func landEvidence(workDir string, artifact *payloads.Artifact) (identical bool, err error) {
	if artifact == nil || !artifact.Valid() {
		return false, fmt.Errorf("证据边车缺少路径或内容（path=%q bytes=%d）", artifactPathOf(artifact), lenOf(artifact))
	}
	// The node's artifactsync fills the digest and the size on every sidecar
	// it builds; a sidecar without them is malformed, and landing it would put
	// bytes nobody can vouch for into the case directory.
	if artifact.SHA256 == "" {
		return false, fmt.Errorf("证据边车 %s 缺 SHA256 摘要：拒绝落盘", artifact.Path)
	}
	if artifact.Size <= 0 {
		return false, fmt.Errorf("证据边车 %s 缺大小：拒绝落盘", artifact.Path)
	}
	target, err := caseFilePath(workDir, artifact.Path)
	if err != nil {
		return false, err
	}
	digest := digestOf(artifact)
	if !strings.EqualFold(artifact.SHA256, digest) {
		return false, fmt.Errorf("SHA256 不匹配：边车声明 %s，实际 %s", artifact.SHA256, digest)
	}
	if artifact.Size != int64(len(artifact.Data)) {
		return false, fmt.Errorf("大小不匹配：边车声明 %d 字节，实际 %d 字节", artifact.Size, len(artifact.Data))
	}
	if existing, err := os.ReadFile(target); err == nil {
		sum := sha256.Sum256(existing)
		if hex.EncodeToString(sum[:]) == digest {
			return true, nil // byte for byte the same: nothing to rewrite
		}
	}
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(dir, ".evidence-*.tmp")
	if err != nil {
		return false, err
	}
	name := tmp.Name()
	defer os.Remove(name) //nolint:errcheck
	if _, err := tmp.Write(artifact.Data); err != nil {
		tmp.Close() //nolint:errcheck
		return false, err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close() //nolint:errcheck
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	return false, os.Rename(name, target)
}

// caseFilePath resolves one case-relative artifact path and refuses anything
// that could land outside the case directory: absolute paths, "..", empty and
// "." resolve to the directory itself, and a symlinked component is not
// followed out of the case.
func caseFilePath(workDir, rel string) (string, error) {
	rel = strings.TrimSpace(rel)
	if rel == "" {
		return "", fmt.Errorf("证据边车路径为空")
	}
	if path.IsAbs(rel) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("证据路径 %q 是绝对路径", rel)
	}
	clean := path.Clean(filepath.ToSlash(rel))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("证据路径 %q 落在案例目录之外", rel)
	}
	root, err := filepath.Abs(workDir)
	if err != nil {
		return "", fmt.Errorf("案例目录解析失败：%w", err)
	}
	target := filepath.Join(root, filepath.FromSlash(clean))
	if relPath, err := filepath.Rel(root, target); err != nil ||
		relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("证据路径 %q 落在案例目录之外", rel)
	}
	// A symlinked ancestor could carry the write outside the case even though
	// the cleaned path looks contained; refuse the landing instead.
	for p := filepath.Dir(target); ; p = filepath.Dir(p) {
		if info, lerr := os.Lstat(p); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("证据路径 %q 经过符号链接 %s", rel, p)
		}
		if p == root || filepath.Dir(p) == p {
			break
		}
	}
	return target, nil
}

func artifactPathOf(artifact *payloads.Artifact) string {
	if artifact == nil {
		return ""
	}
	return artifact.Path
}

func lenOf(artifact *payloads.Artifact) int {
	if artifact == nil {
		return 0
	}
	return len(artifact.Data)
}

func digestOf(artifact *payloads.Artifact) string {
	sum := sha256.Sum256(artifact.Data)
	return hex.EncodeToString(sum[:])
}
