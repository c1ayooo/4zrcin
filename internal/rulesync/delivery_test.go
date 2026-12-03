package rulesync

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/rules"
	"github.com/chainreactors/cyber/aop/payloads"
	pb "github.com/chainreactors/cyber/exts/4zrulesync"
	"google.golang.org/protobuf/proto"
)

// fakeLibrary is the control plane's snapshot, mutable between syncs.
type fakeLibrary struct {
	mu      sync.Mutex
	digest  string
	files   []rules.SnapshotFile
	removed []string
	err     error
	landed  []rules.PendingFile
}

func (l *fakeLibrary) set(files map[string]string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.digest = payloads.RulesDigest(toBytes(files))
	l.files = filesOf(files)
}

func (l *fakeLibrary) Snapshot() (string, []rules.SnapshotFile, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.digest, l.files, l.err
}

func (l *fakeLibrary) Removed() ([]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.removed...), nil
}

func (l *fakeLibrary) LandGenerated(_ string, files []rules.PendingFile, _ map[string]string) (rules.LandResult, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.landed = append(l.landed, files...)
	return rules.LandResult{}, nil
}

// fakeNode answers queries and assembles pushes the way the node extension
// does: the reply digest is the assembled snapshot's digest.
type fakeNode struct {
	mu       sync.Mutex
	digest   string
	files    map[string][]byte
	pending  bool
	failures []error
	calls    int
	pushes   int
	buffers  map[string]*pb.Push
	// localGen is a file the node generated and the control plane has not
	// seen yet; a full mirror keeps it and returns it as pending.
	localGen map[string][]byte
}

func (n *fakeNode) set(files map[string]string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.files = toBytes(files)
	n.digest = payloads.RulesDigest(n.files)
}

func (n *fakeNode) SyncRules(_ context.Context, _ string, request *pb.ProtocolMessage) (*pb.ProtocolMessage, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.calls++
	if len(n.failures) > 0 {
		err := n.failures[0]
		n.failures = n.failures[1:]
		if err != nil {
			return nil, err
		}
	}
	if request.GetRequest().GetQuery() != nil {
		return n.reply(n.currentDigest(), false), nil
	}
	push := request.GetRequest().GetPush()
	n.pushes++
	if n.buffers == nil {
		n.buffers = map[string]*pb.Push{}
	}
	buffer := n.buffers[push.PushId]
	if buffer == nil {
		buffer = &pb.Push{PushId: push.PushId, Digest: push.Digest, Chunks: push.Chunks, Replace: push.Replace}
		n.buffers[push.PushId] = buffer
	}
	buffer.Files = append(buffer.Files, push.Files...)
	buffer.Chunk++
	if int(buffer.Chunk) < int(push.Chunks) {
		return &pb.ProtocolMessage{Message: &pb.ProtocolMessage_Reply{Reply: &pb.Reply{Chunk: push.Chunk}}}, nil
	}
	files := map[string][]byte{}
	for _, slice := range buffer.Files {
		files[slice.Path] = append(files[slice.Path], slice.Data...)
	}
	delete(n.buffers, push.PushId)
	if payloads.RulesDigest(files) != push.Digest {
		return n.replyError("digest mismatch"), nil
	}
	for _, path := range push.Removed {
		delete(n.localGen, path)
	}
	pending := map[string][]byte{}
	for path, data := range n.localGen {
		if _, known := files[path]; known {
			continue
		}
		pending[path] = data
		files[path] = data
	}
	n.files, n.digest = files, payloads.RulesDigest(files)
	reply := n.reply(n.digest, true)
	for path, data := range pending {
		reply.GetReply().Pending = append(reply.GetReply().Pending, &pb.PendingFile{Path: path, Data: data, TotalSize: int64(len(data))})
	}
	return reply, nil
}

// currentDigest is what the node reads off its disk: the mirrored files plus
// any generated files it holds locally.
func (n *fakeNode) currentDigest() string {
	if len(n.localGen) == 0 {
		return n.digest
	}
	files := make(map[string][]byte, len(n.files)+len(n.localGen))
	for path, data := range n.files {
		files[path] = data
	}
	for path, data := range n.localGen {
		files[path] = data
	}
	return payloads.RulesDigest(files)
}

func (n *fakeNode) reply(digest string, complete bool) *pb.ProtocolMessage {
	state, _ := json.Marshal(map[string]any{"brick": 3, "pending": n.pending})
	return &pb.ProtocolMessage{Message: &pb.ProtocolMessage_Reply{Reply: &pb.Reply{
		Node: "node-a", Digest: digest, State: state, Complete: complete,
	}}}
}

func (n *fakeNode) replyError(text string) *pb.ProtocolMessage {
	return &pb.ProtocolMessage{Message: &pb.ProtocolMessage_Reply{Reply: &pb.Reply{Node: "node-a", Error: text}}}
}

func deliveryEnv(t *testing.T, library *fakeLibrary, node *fakeNode) *Delivery {
	t.Helper()
	return NewDelivery(Deps{
		Caller:   node,
		Library:  library,
		AgentID:  func(nodeID string) (string, bool) { return nodeID, true },
		Capture:  func(string) bool { return false },
		Instance: func(string) int32 { return 7 },
		Nodes:    func() []string { return []string{"node-a"} },
	})
}

// The node's digest differs: query, push the snapshot, then record the node's
// digest and the applied report.
func TestSyncPushesWhenTheDigestDiffers(t *testing.T) {
	library := &fakeLibrary{}
	library.set(map[string]string{"dicts/gen/paths.txt": "alpha\n"})
	node := &fakeNode{}
	delivery := deliveryEnv(t, library, node)

	record := delivery.Sync(t.Context(), "node-a")
	if record.State != StateSynced {
		t.Fatalf("state = %s (%s), want synced", record.State, record.Error)
	}
	if node.pushes == 0 {
		t.Fatal("the snapshot was not pushed")
	}
	if got := string(node.files["dicts/gen/paths.txt"]); got != "alpha\n" {
		t.Fatalf("node file = %q", got)
	}
	if view := delivery.RulesView("node-a"); view.State != string(StateSynced) || view.Digest == "" {
		t.Fatalf("view = %+v", view)
	}
}

// A node already on the digest is queried, not pushed.
func TestSyncSkipsThePushWhenTheDigestMatches(t *testing.T) {
	library := &fakeLibrary{}
	library.set(map[string]string{"dicts/gen/paths.txt": "alpha\n"})
	node := &fakeNode{}
	node.set(map[string]string{"dicts/gen/paths.txt": "alpha\n"})
	delivery := deliveryEnv(t, library, node)

	record := delivery.Sync(t.Context(), "node-a")
	if record.State != StateSynced || node.pushes != 0 {
		t.Fatalf("record = %+v, pushes = %d; want a query-only sync", record, node.pushes)
	}
}

// A capture-only node is not queried and is reported as skipped.
func TestSyncSkipsCaptureNodes(t *testing.T) {
	library := &fakeLibrary{}
	library.set(map[string]string{"dicts/gen/paths.txt": "alpha\n"})
	node := &fakeNode{}
	delivery := NewDelivery(Deps{
		Caller: node, Library: library,
		AgentID:  func(nodeID string) (string, bool) { return nodeID, true },
		Capture:  func(string) bool { return true },
		Instance: func(string) int32 { return 1 },
	})
	record := delivery.Sync(t.Context(), "capture-a")
	if record.State != StateSkipped || node.calls != 0 {
		t.Fatalf("record = %+v, calls = %d; want skipped without a call", record, node.calls)
	}
}

// The node answered a failure: the same digest is not retried until the
// library changes.
func TestAFailedNodeAnswerSticksForTheSameDigest(t *testing.T) {
	library := &fakeLibrary{}
	library.set(map[string]string{"dicts/gen/paths.txt": "alpha\n"})
	node := &fakeNode{failures: []error{errors.New("boom")}}
	delivery := deliveryEnv(t, library, node)

	first := delivery.Sync(t.Context(), "node-a")
	if first.State != StateFailed || !strings.Contains(first.Error, "boom") {
		t.Fatalf("first = %+v", first)
	}
	calls := node.calls
	second := delivery.Sync(t.Context(), "node-a")
	if second.State != StateFailed || node.calls != calls {
		t.Fatalf("second = %+v, calls = %d (was %d); a settled failure was retried", second, node.calls, calls)
	}
	library.set(map[string]string{"dicts/gen/paths.txt": "beta\n"})
	if third := delivery.Sync(t.Context(), "node-a"); node.calls == calls {
		t.Fatalf("a changed digest was not retried: %+v", third)
	}
}

// A transport miss is an attempt, not a verdict: the next trigger retries it.
func TestAnUnansweredAttemptRetriesNextTime(t *testing.T) {
	library := &fakeLibrary{}
	library.set(map[string]string{"dicts/gen/paths.txt": "alpha\n"})
	node := &fakeNode{failures: []error{&UnansweredError{Err: errors.New("stream closed")}}}
	delivery := deliveryEnv(t, library, node)

	if record := delivery.Sync(t.Context(), "node-a"); record.State != StateUnanswered {
		t.Fatalf("first = %+v, want unanswered", record)
	}
	node.set(map[string]string{})
	if record := delivery.Sync(t.Context(), "node-a"); record.State != StateSynced {
		t.Fatalf("second = %+v, want the retry to succeed", record)
	}
}

// A node still running a scan reports pending after the bytes landed; that is
// a delivered state, not a failure, and the warning is empty.
func TestPendingIsDeliveredWithoutAWarning(t *testing.T) {
	library := &fakeLibrary{}
	library.set(map[string]string{"dicts/gen/paths.txt": "alpha\n"})
	node := &fakeNode{pending: true}
	delivery := deliveryEnv(t, library, node)

	record := delivery.Sync(t.Context(), "node-a")
	if record.State != StatePending {
		t.Fatalf("record = %+v, want pending", record)
	}
	if warning := delivery.Warning("node-a"); warning != "" {
		t.Fatalf("warning = %q, want empty for a delivered pending", warning)
	}
}

// A failure produces the run warning with the searchable key.
func TestAFailureProducesTheRunWarning(t *testing.T) {
	library := &fakeLibrary{}
	library.set(map[string]string{"dicts/gen/paths.txt": "alpha\n"})
	node := &fakeNode{failures: []error{errors.New("boom")}}
	delivery := deliveryEnv(t, library, node)
	delivery.Sync(t.Context(), "node-a")
	warning := delivery.Warning("node-a")
	if !strings.Contains(warning, "rules_sync_failed") || !strings.Contains(warning, "boom") {
		t.Fatalf("warning = %q", warning)
	}
}

// A big file is split across messages, each under the engine's budget, and
// the node's assembled digest still matches.
func TestPushSplitsIntoMessagesUnderTheBudget(t *testing.T) {
	body := strings.Repeat("x", 5<<20)
	library := &fakeLibrary{digest: payloads.RulesDigest(map[string][]byte{"dicts/gen/big.txt": []byte(body)}),
		files: []rules.SnapshotFile{{Path: "dicts/gen/big.txt", Data: []byte(body)}}}
	node := &fakeNode{}
	pushes := buildPush(library.digest, library.files, nil)
	if len(pushes) < 2 {
		t.Fatalf("pushes = %d, want at least two messages", len(pushes))
	}
	for _, push := range pushes {
		if size := proto.Size(push); size > pb.MaxMessage {
			t.Fatalf("push message %d is %d bytes, over %d", push.Chunk, size, pb.MaxMessage)
		}
	}
	delivery := deliveryEnv(t, library, node)
	record := delivery.Sync(t.Context(), "node-a")
	if record.State != StateSynced {
		t.Fatalf("record = %+v", record)
	}
	if got := string(node.files["dicts/gen/big.txt"]); got != body {
		t.Fatalf("assembled file has %d bytes, want %d", len(got), len(body))
	}
}

// A generated file the control plane has never seen survives the full mirror
// and comes back as pending; the node's reply digest is the union's digest.
func TestUnknownGeneratedFilesSurviveTheMirror(t *testing.T) {
	library := &fakeLibrary{}
	library.set(map[string]string{"dicts/gen/control.txt": "control\n"})
	node := &fakeNode{localGen: map[string][]byte{
		"dicts/gen/local.txt":      []byte("local\n"),
		"dicts/gen/local.txt.json": []byte(`{"node":"remote"}`),
	}}
	delivery := deliveryEnv(t, library, node)
	record := delivery.Sync(t.Context(), "node-a")
	if record.State != StateSynced {
		t.Fatalf("record = %+v", record)
	}
	if got := string(node.files["dicts/gen/local.txt"]); got != "local\n" {
		t.Fatalf("the local generated file was lost: %q", got)
	}
	if node.digest != record.Applied {
		t.Fatalf("applied = %q, node digest = %q", record.Applied, node.digest)
	}
}

// The dispatch gate must not trust a synced record: a remote executioner can
// generate a rule while the control-plane digest stays put. The forced
// refresh queries the node, the changed node digest pushes, and the push
// returns the generated file for the library to land.
func TestEnsureReadyTakesBackPendingUnderAnUnchangedControlDigest(t *testing.T) {
	library := &fakeLibrary{}
	library.set(map[string]string{"dicts/gen/control.txt": "control\n"})
	node := &fakeNode{}
	node.set(map[string]string{"dicts/gen/control.txt": "control\n"})
	delivery := deliveryEnv(t, library, node)

	if record := delivery.Sync(t.Context(), "node-a"); record.State != StateSynced {
		t.Fatalf("first sync = %+v", record)
	}
	node.mu.Lock()
	node.localGen = map[string][]byte{"dicts/gen/remote.txt": []byte("remote\n")}
	node.mu.Unlock()

	// The event-driven path keeps the cache: only a library write fans out.
	calls := node.calls
	if record := delivery.Sync(t.Context(), "node-a"); record.State != StateSynced || node.calls != calls {
		t.Fatalf("cached sync = %+v, calls = %d (was %d); want the record without a query", record, node.calls, calls)
	}

	if record := delivery.EnsureReady("node-a"); record.State != StateSynced {
		t.Fatalf("forced refresh = %+v", record)
	}
	library.mu.Lock()
	landed := append([]rules.PendingFile(nil), library.landed...)
	library.mu.Unlock()
	if len(landed) != 1 || landed[0].Path != "dicts/gen/remote.txt" || string(landed[0].Data) != "remote\n" {
		t.Fatalf("landed = %+v, want the node's generated file", landed)
	}
}

// A pending record means the push arrived while a scan was running. The
// dispatch gate pushes the same snapshot again so the brick's idle hook runs
// before the turn; once the scan is gone the record turns synced.
func TestEnsureReadyReappliesAPendingRecordUnderTheSameDigest(t *testing.T) {
	library := &fakeLibrary{}
	library.set(map[string]string{"dicts/gen/control.txt": "control\n"})
	node := &fakeNode{pending: true}
	node.set(map[string]string{"dicts/gen/control.txt": "control\n"})
	delivery := deliveryEnv(t, library, node)

	first := delivery.Sync(t.Context(), "node-a")
	if first.State != StatePending || node.pushes != 0 {
		t.Fatalf("first sync = %+v, pushes = %d; want pending without a push", first, node.pushes)
	}
	pushes := node.pushes
	node.mu.Lock()
	node.pending = false
	node.mu.Unlock()
	if record := delivery.EnsureReady("node-a"); record.State != StateSynced {
		t.Fatalf("forced refresh = %+v", record)
	}
	if node.pushes != pushes+1 {
		t.Fatalf("pushes = %d (was %d), want the pending record re-pushed", node.pushes, pushes)
	}
}

// A tombstone deletes exactly the generated path the control plane removed;
// an unrelated local generated file stays.
func TestATombstoneDeletesOnlyTheNamedFile(t *testing.T) {
	library := &fakeLibrary{removed: []string{"dicts/gen/dead.txt"}}
	library.set(map[string]string{"dicts/gen/keep.txt": "keep\n"})
	node := &fakeNode{localGen: map[string][]byte{
		"dicts/gen/dead.txt": []byte("dead\n"),
		"dicts/gen/live.txt": []byte("live\n"),
	}}
	delivery := deliveryEnv(t, library, node)
	if record := delivery.Sync(t.Context(), "node-a"); record.State != StateSynced {
		t.Fatalf("record = %+v", record)
	}
	if _, exists := node.files["dicts/gen/dead.txt"]; exists {
		t.Fatal("the tombstoned file survived")
	}
	if got := string(node.files["dicts/gen/live.txt"]); got != "live\n" {
		t.Fatalf("the unrelated generated file was lost: %q", got)
	}
}

func toBytes(files map[string]string) map[string][]byte {
	out := make(map[string][]byte, len(files))
	for name, body := range files {
		out[name] = []byte(body)
	}
	return out
}

func filesOf(files map[string]string) []rules.SnapshotFile {
	out := make([]rules.SnapshotFile, 0, len(files))
	for name, body := range files {
		out = append(out, rules.SnapshotFile{Path: name, Data: []byte(body)})
	}
	return out
}
