package aopexec

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/anypb"

	pb "github.com/chainreactors/cyber/aop"
	operationpb "github.com/chainreactors/cyber/aop/operation"
	"github.com/chainreactors/cyber/aop/payloads"

	"github.com/c1ayooo/4zrcin/internal/executor"
)

// newFakeExecutor builds the executor against the fake host with an explicit
// SeparateCase flag; newFake in executor_test.go keeps the shared default.
func newFakeExecutor(t *testing.T, h *fakeHost, separate bool) (*Executor, func()) {
	t.Helper()
	srv := httptest.NewServer(h.handler(t))
	return &Executor{BaseURL: srv.URL, Token: "tok", Agent: "local", Timeout: 10 * time.Second, SeparateCase: separate}, srv.Close
}

// evidenceSidecar builds one 4zrcin.Artifact sidecar with its digest filled
// in, exactly what the node's artifactsync ships.
func evidenceSidecar(t *testing.T, path string, data []byte) *anypb.Any {
	t.Helper()
	sum := sha256.Sum256(data)
	sidecar := payloads.ArtifactExtension(payloads.Artifact{
		Path: path, Kind: "process", Size: int64(len(data)),
		SHA256: hex.EncodeToString(sum[:]), Data: data,
	})
	if sidecar == nil {
		t.Fatal("artifact sidecar missing")
	}
	return sidecar
}

// A node without a shared case directory ships its changed files as evidence
// sidecars; the control plane must have them in the case directory by the time
// Run returns, because settlement reads exactly that directory next. The
// carrier here shares its turn with the terminal to pin the ordering.
func TestEvidenceLandsBeforeRunReturns(t *testing.T) {
	work := t.TempDir()
	h := &fakeHost{
		sessions:         map[string]bool{},
		hostDir:          filepath.Dir(work),
		evidenceSidecars: []*anypb.Any{evidenceSidecar(t, "raw/proof.txt", []byte("KX-8842 confirmed"))},
	}
	ex, done := newFake(t, h)
	defer done()

	var events []executor.Event
	res, err := ex.Run(context.Background(), executor.Request{
		IntentID: "i1", Prompt: "collect the proof", WorkDir: work,
	}, func(ev executor.Event) { events = append(events, ev) })
	if err != nil {
		t.Fatal(err)
	}
	if res.StopReason != "completed" || res.IsError {
		t.Fatalf("turn must finish clean: %+v", res)
	}
	landed, err := os.ReadFile(filepath.Join(work, "raw", "proof.txt"))
	if err != nil {
		t.Fatalf("evidence did not land in the case directory before Run returned: %v", err)
	}
	if string(landed) != "KX-8842 confirmed" {
		t.Fatalf("landed bytes = %q", landed)
	}
	var evidenceRows []executor.Event
	for _, ev := range events {
		if ev.Kind == executor.KindEvidence {
			evidenceRows = append(evidenceRows, ev)
		}
	}
	if len(evidenceRows) != 1 {
		t.Fatalf("kind=evidence rows = %d, want 1", len(evidenceRows))
	}
	row := evidenceRows[0]
	if row.EvidencePath != "raw/proof.txt" || row.EvidenceBytes != len("KX-8842 confirmed") || row.EvidenceSame {
		t.Fatalf("evidence row = %+v", row)
	}
	if row.EvidenceSHA256 == "" {
		t.Fatal("the journal row must carry the digest")
	}
}

// A digest that does not match the bytes is a failed landing, not a silent
// one: the journal names the file and the reason, and the case directory is
// left without the file rather than holding bytes nobody can vouch for.
func TestEvidenceDigestMismatchIsVisibleAndNotFatal(t *testing.T) {
	work := t.TempDir()
	data := []byte("payload")
	sidecar := payloads.ArtifactExtension(payloads.Artifact{
		Path: "raw/tampered.txt", Size: int64(len(data)),
		SHA256: strings.Repeat("0", 64), Data: data,
	})
	if sidecar == nil {
		t.Fatal("sidecar missing")
	}
	h := &fakeHost{
		sessions:         map[string]bool{},
		hostDir:          filepath.Dir(work),
		evidenceSidecars: []*anypb.Any{sidecar},
	}
	ex, done := newFake(t, h)
	defer done()

	var events []executor.Event
	res, err := ex.Run(context.Background(), executor.Request{
		IntentID: "i1", Prompt: "collect", WorkDir: work,
	}, func(ev executor.Event) { events = append(events, ev) })
	if err != nil {
		t.Fatalf("a failed landing must not fail the turn: %v", err)
	}
	if res.StopReason != "completed" {
		t.Fatalf("stop reason = %s", res.StopReason)
	}
	if _, err := os.Stat(filepath.Join(work, "raw", "tampered.txt")); !os.IsNotExist(err) {
		t.Fatalf("mismatched bytes must not land: %v", err)
	}
	found := false
	for _, ev := range events {
		if ev.Kind == executor.KindError && strings.Contains(ev.Text, "raw/tampered.txt") && strings.Contains(ev.Text, "SHA256") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no visible error names the file and the digest mismatch; events = %v", kindsOf(events))
	}
}

// A file the case already holds byte for byte is skipped, not rewritten: the
// row says so and the file keeps its identity.
func TestEvidenceIdenticalFileIsSkipped(t *testing.T) {
	work := t.TempDir()
	path := filepath.Join(work, "notes.md")
	if err := os.WriteFile(path, []byte("same bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("same bytes"))
	identical, err := landEvidence(work, &payloads.Artifact{
		Path: "notes.md", Size: int64(len("same bytes")), SHA256: hex.EncodeToString(sum[:]),
		Data: []byte("same bytes"),
	})
	if err != nil {
		t.Fatalf("landEvidence: %v", err)
	}
	if !identical {
		t.Fatal("identical bytes must be reported as a skip")
	}
}

// The landing is confined to the case directory: absolute paths, ".." and
// symlinked ancestors are refused with a named reason.
func TestEvidencePathsAreConfinedToTheCase(t *testing.T) {
	work := t.TempDir()
	outside := t.TempDir()

	for _, tc := range []struct {
		path string
		why  string
	}{
		{"/etc/passwd", "absolute"},
		{"../escape.txt", "parent"},
		{"a/../../escape.txt", "nested parent"},
		{"", "empty"},
	} {
		if _, err := caseFilePath(work, tc.path); err == nil {
			t.Fatalf("%s path %q was accepted", tc.why, tc.path)
		}
	}

	// A symlink inside the case pointing out must not carry the write.
	link := filepath.Join(work, "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := caseFilePath(work, "link/escape.txt"); err == nil {
		t.Fatal("a symlinked ancestor carried the landing outside the case")
	}

	// A plain nested path resolves inside.
	target, err := caseFilePath(work, "raw/deep/proof.txt")
	if err != nil {
		t.Fatalf("plain path refused: %v", err)
	}
	if !strings.HasPrefix(target, work) {
		t.Fatalf("target %q escaped the case", target)
	}
}

// The size is verified against the sidecar's own declaration before any bytes
// land.
func TestEvidenceSizeMismatchIsRefused(t *testing.T) {
	work := t.TempDir()
	_, err := landEvidence(work, &payloads.Artifact{Path: "raw/x.bin", Size: 10, SHA256: "cafe", Data: []byte("abc")})
	if err == nil || !strings.Contains(err.Error(), "10") {
		t.Fatalf("size mismatch err = %v", err)
	}
}

// The node's artifactsync fills the digest and the size on every sidecar it
// builds; one without them is malformed. Landing it would put bytes nobody can
// vouch for into the case directory, so both are refusals, not free passes.
func TestEvidenceSidecarWithoutDigestOrSizeIsRefused(t *testing.T) {
	work := t.TempDir()
	if _, err := landEvidence(work, &payloads.Artifact{Path: "raw/undigested.txt", Data: []byte("bytes")}); err == nil || !strings.Contains(err.Error(), "SHA256") {
		t.Fatalf("missing digest err = %v, want a refusal", err)
	}
	if _, err := landEvidence(work, &payloads.Artifact{Path: "raw/sized.txt", SHA256: "cafe", Data: []byte("bytes")}); err == nil || !strings.Contains(err.Error(), "缺大小") {
		t.Fatalf("missing size err = %v, want a refusal", err)
	}
	if _, err := os.Stat(filepath.Join(work, "raw", "undigested.txt")); !os.IsNotExist(err) {
		t.Fatalf("the undigested sidecar landed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(work, "raw", "sized.txt")); !os.IsNotExist(err) {
		t.Fatalf("the unsized sidecar landed: %v", err)
	}
}

// A carrier event's sidecars decode into the executor event's Evidence field
// no matter which payload type carried them, and nothing leaks into the
// journal JSON.
func TestEventDecodesEvidenceSidecars(t *testing.T) {
	completed, err := anypb.New(&operationpb.Completed{Kind: "process", Name: "bash"})
	if err != nil {
		t.Fatal(err)
	}
	sidecar := evidenceSidecar(t, "raw/proof.txt", []byte("bytes"))
	ev := &pb.Event{
		Id:         "event-9",
		Extensions: []*anypb.Any{completed, sidecar},
		Payload:    &pb.Event_Extension{Extension: completed},
	}
	decoded := event(ev)
	if len(decoded.Evidence) != 1 || decoded.Evidence[0].Path != "raw/proof.txt" {
		t.Fatalf("evidence sidecars lost: %+v", decoded.Evidence)
	}
	if string(decoded.Evidence[0].Data) != "bytes" {
		t.Fatalf("sidecar bytes = %q", decoded.Evidence[0].Data)
	}
	// A plain event without extensions decodes to no evidence.
	if got := event(&pb.Event{Id: "e2", Payload: &pb.Event_TurnStarted{TurnStarted: &pb.TurnStarted{}}}); len(got.Evidence) != 0 {
		t.Fatalf("no-sidecar event grew evidence: %+v", got.Evidence)
	}
}

// evidenceEvents turns one carrier into journal rows; the failure row is an
// error naming the file, and the success row is kind=evidence.
func TestEvidenceEventsRowShapes(t *testing.T) {
	completed, err := anypb.New(&operationpb.Completed{Kind: "process", Name: "bash"})
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	good := evidenceSidecar(t, "raw/good.txt", []byte("ok"))
	bad := payloads.ArtifactExtension(payloads.Artifact{Path: "../bad.txt", Data: []byte("no")})
	ev := &pb.Event{Id: "e1", Extensions: []*anypb.Any{completed, good, bad}, Payload: &pb.Event_Extension{Extension: completed}}
	rows := evidenceEvents(work, ev)
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if rows[0].Kind != executor.KindEvidence || rows[0].EvidencePath != "raw/good.txt" || rows[0].OK != nil {
		t.Fatalf("good row = %+v", rows[0])
	}
	if rows[1].Kind != executor.KindError || !strings.Contains(rows[1].Text, "../bad.txt") {
		t.Fatalf("failure row = %+v", rows[1])
	}
	if _, err := os.Stat(filepath.Join(work, "raw", "good.txt")); err != nil {
		t.Fatalf("the good sidecar did not land: %v", err)
	}
}

// A node declared without a shared case directory works in a node-local
// workspace under the host's directory, and the dispatcher's CaseSeed travels
// on the turn. The control-plane case path never reaches the node.
func TestNonSharedNodeUsesNodeWorkspaceAndCarriesSeed(t *testing.T) {
	work := t.TempDir()
	hostDir := t.TempDir()
	seed, err := payloads.CaseSeedExtension([]payloads.CaseSeedFile{
		{Path: ".zrcin/run-input.json", Mode: 0o600, Data: []byte(`{"run_id":"r1"}`)},
	})
	if err != nil {
		t.Fatal(err)
	}
	h := &fakeHost{sessions: map[string]bool{}, hostDir: hostDir}
	ex, done := newFakeExecutor(t, h, true)
	defer done()

	var events []executor.Event
	res, err := ex.Run(context.Background(), executor.Request{
		IntentID: "in_9", Prompt: "枚举", WorkDir: work,
		Extensions: []*anypb.Any{seed},
	}, func(ev executor.Event) { events = append(events, ev) })
	if err != nil {
		t.Fatalf("a non-shared case path must not fail the host-dir containment check: %v", err)
	}
	if res.StopReason != "completed" {
		t.Fatalf("stop = %s", res.StopReason)
	}
	wantWorkspace := filepath.Join(hostDir, ".zrcin-cases", filepath.Base(work))
	if len(h.workDirs) != 1 || h.workDirs[0] != wantWorkspace {
		t.Fatalf("session work dirs = %v, want %v", h.workDirs, wantWorkspace)
	}
	// The prompt names the node workspace (where the model actually works),
	// not the control-plane path.
	if !strings.Contains(h.prompts[0], wantWorkspace) || strings.Contains(h.prompts[0], work) {
		t.Fatalf("prompt = %q", h.prompts[0])
	}
	// The turn carried the caller's seed after its own extensions.
	h.mu.Lock()
	exts := h.turnExts
	h.mu.Unlock()
	if len(exts) != 1 || len(exts[0]) == 0 || exts[0][len(exts[0])-1].GetTypeUrl() != payloads.CaseSeedExtensionURL {
		t.Fatalf("turn extensions = %v", extURLs(exts))
	}
	// The turn's WorkDir extension carries the node workspace too.
	var turnWorkDir string
	for _, ext := range exts[0] {
		if ext.GetTypeUrl() == payloads.WorkDirExtensionURL {
			var payload struct {
				WorkDir string `json:"work_dir"`
			}
			if json.Unmarshal(ext.GetValue(), &payload) == nil {
				turnWorkDir = payload.WorkDir
			}
		}
	}
	if turnWorkDir != wantWorkspace {
		t.Fatalf("turn work dir = %q, want %q", turnWorkDir, wantWorkspace)
	}
	_ = events
}

// Without the host reporting its agent working directory there is no honest
// place for the node-local workspace: the dispatch fails and says why, it does
// not fall back to the control-plane path the node cannot open.
func TestNonSharedNodeWithoutHostWorkingDirFails(t *testing.T) {
	work := t.TempDir()
	h := &fakeHost{sessions: map[string]bool{}} // no hostDir
	ex, done := newFakeExecutor(t, h, true)
	defer done()

	_, err := ex.Run(context.Background(), executor.Request{
		IntentID: "in_9", Prompt: "枚举", WorkDir: work,
	}, func(executor.Event) {})
	if err == nil || !strings.Contains(err.Error(), "工作目录") {
		t.Fatalf("err = %v, want the missing working-dir refusal", err)
	}
}

func kindsOf(events []executor.Event) []string {
	out := make([]string, 0, len(events))
	for _, ev := range events {
		out = append(out, ev.Kind)
	}
	return out
}

func extURLs(exts [][]*anypb.Any) []string {
	var out []string
	for _, list := range exts {
		out = append(out, aopurls(list)...)
	}
	return out
}

func aopurls(list []*anypb.Any) []string {
	out := make([]string, 0, len(list))
	for _, ext := range list {
		out = append(out, ext.GetTypeUrl())
	}
	return out
}
