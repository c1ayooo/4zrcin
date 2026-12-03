package rulesync

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/rules"
	"github.com/chainreactors/cyber/aop/payloads"
	pb "github.com/chainreactors/cyber/exts/4zrulesync"
)

// pendingCaller is a fake node: the first query reports its local digest, the
// push returns pending batches, and later queries drain the rest.
type pendingCaller struct {
	mu         sync.Mutex
	nodeDigest string
	pushReply  *pb.Reply
	drain      []*pb.Reply
	pushed     bool
	onPush     func()
}

func (c *pendingCaller) SyncRules(_ context.Context, _ string, request *pb.ProtocolMessage) (*pb.ProtocolMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if request.GetRequest().GetQuery() != nil {
		if c.pushed && len(c.drain) > 0 {
			reply := c.drain[0]
			c.drain = c.drain[1:]
			return replyMessage(reply), nil
		}
		return replyMessage(&pb.Reply{Digest: c.nodeDigest, State: []byte(`{"brick":3}`)}), nil
	}
	if c.onPush != nil {
		c.onPush()
	}
	c.pushed = true
	return replyMessage(c.pushReply), nil
}

func replyMessage(reply *pb.Reply) *pb.ProtocolMessage {
	return &pb.ProtocolMessage{Message: &pb.ProtocolMessage_Reply{Reply: reply}}
}

func syncDelivery(t *testing.T, store *rules.Store, caller Caller) *Delivery {
	t.Helper()
	return NewDelivery(Deps{
		Caller: caller, Library: store,
		AgentID:  func(nodeID string) (string, bool) { return nodeID, true },
		Instance: func(string) int32 { return 1 },
	})
}

// A remote executioner's generated rule lands in gen/ with its sidecar, the
// node in the source block, and the change callback fires for the fan-out.
func TestPendingLandsWithNodeSourceAndTriggersTheFanOut(t *testing.T) {
	dir := t.TempDir()
	store := rules.New(dir)
	if _, err := store.Put("dicts/gen/control.txt", "control\n", ""); err != nil {
		t.Fatal(err)
	}
	remoteRule := "alpha\n"
	remoteSidecar := `{"project":"p1"}` + "\n"
	nodeDigest := payloads.RulesDigest(map[string][]byte{
		"dicts/gen/control.txt":     []byte("control\n"),
		"dicts/gen/remote.txt":      []byte(remoteRule),
		"dicts/gen/remote.txt.json": []byte(remoteSidecar),
	})
	caller := &pendingCaller{
		nodeDigest: nodeDigest,
		pushReply: &pb.Reply{
			Node: "node-a", Digest: nodeDigest, State: []byte(`{"brick":3}`), Complete: true,
			Pending: []*pb.PendingFile{
				{Path: "dicts/gen/remote.txt", Data: []byte(remoteRule), TotalSize: int64(len(remoteRule))},
				{Path: "dicts/gen/remote.txt.json", Data: []byte(remoteSidecar), TotalSize: int64(len(remoteSidecar))},
			},
		},
	}
	changes := 0
	store.SetOnChange(func() { changes++ })
	record := syncDelivery(t, store, caller).Sync(t.Context(), "node-a")
	if record.State != StateSynced || len(record.Conflicts) != 0 {
		t.Fatalf("record = %+v", record)
	}
	if changes != 1 {
		t.Fatalf("changes = %d, want the landing to trigger one fan-out", changes)
	}
	if got, err := store.Content(rules.ContentRef{Kind: "dicts", Origin: rules.OriginGenerated, Path: "dicts/gen/remote.txt"}); err != nil || got != remoteRule {
		t.Fatalf("landed = %q, %v", got, err)
	}
	sideData, err := os.ReadFile(filepath.Join(dir, "dicts", "gen", "remote.txt.json"))
	if err != nil || !strings.Contains(string(sideData), `"node":"node-a"`) {
		t.Fatalf("sidecar = %q, %v", sideData, err)
	}
}

// recordingCaller is a second node: it accepts pushes and remembers the
// snapshot, so the fan-out can be asserted without a live engine.
type recordingCaller struct {
	mu    sync.Mutex
	files map[string][]byte
}

func (c *recordingCaller) SyncRules(_ context.Context, _ string, request *pb.ProtocolMessage) (*pb.ProtocolMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if request.GetRequest().GetQuery() != nil {
		return replyMessage(&pb.Reply{Digest: payloads.RulesDigest(c.files), State: []byte(`{"brick":3}`)}), nil
	}
	push := request.GetRequest().GetPush()
	if c.files == nil {
		c.files = map[string][]byte{}
	}
	for _, slice := range push.GetFiles() {
		c.files[slice.Path] = append(c.files[slice.Path], slice.GetData()...)
	}
	digest := push.GetDigest()
	if digest != payloads.RulesDigest(c.files) && len(push.GetFiles()) > 0 {
		// Chunks are not collated here; the final reply only needs the
		// control digest for the delivery's own acceptance.
		digest = push.GetDigest()
	}
	return replyMessage(&pb.Reply{Node: "node-b", Digest: digest, State: []byte(`{"brick":3}`), Complete: true}), nil
}

// After a remote rule lands, a second node's next sync receives it: the
// control plane pushed the new snapshot to the other online node.
func TestALandedRuleReachesTheSecondNode(t *testing.T) {
	dir := t.TempDir()
	store := rules.New(dir)
	if _, err := store.Put("dicts/gen/control.txt", "control\n", ""); err != nil {
		t.Fatal(err)
	}
	remote := "alpha\n"
	nodeDigest := payloads.RulesDigest(map[string][]byte{
		"dicts/gen/control.txt": []byte("control\n"),
		"dicts/gen/remote.txt":  []byte(remote),
	})
	first := &pendingCaller{
		nodeDigest: nodeDigest,
		pushReply: &pb.Reply{
			Node: "node-a", Digest: nodeDigest, State: []byte(`{"brick":3}`), Complete: true,
			Pending: []*pb.PendingFile{{Path: "dicts/gen/remote.txt", Data: []byte(remote), TotalSize: int64(len(remote))}},
		},
	}
	if record := syncDelivery(t, store, first).Sync(t.Context(), "node-a"); record.State != StateSynced {
		t.Fatalf("node-a sync = %+v", record)
	}
	second := &recordingCaller{}
	if record := syncDelivery(t, store, second.Caller()).Sync(t.Context(), "node-b"); record.State != StateSynced && record.State != StatePending {
		t.Fatalf("node-b sync = %+v", record)
	}
	if got := string(second.files["dicts/gen/remote.txt"]); got != remote {
		t.Fatalf("node-b received %q, want the landed rule", got)
	}
}

// Caller adapts the recording node to the delivery's Caller interface.
func (c *recordingCaller) Caller() Caller { return c }

// An operator edit between the snapshot and the landing wins; the node's
// pending path is named as a conflict.
func TestPendingConflictKeepsTheOperatorVersion(t *testing.T) {
	dir := t.TempDir()
	store := rules.New(dir)
	rows, err := store.Put("dicts/gen/shared.txt", "operator\n", "")
	if err != nil {
		t.Fatal(err)
	}
	remote := "remote\n"
	nodeDigest := payloads.RulesDigest(map[string][]byte{"dicts/gen/shared.txt": []byte(remote)})
	caller := &pendingCaller{
		nodeDigest: nodeDigest,
		pushReply: &pb.Reply{
			Node: "node-a", Digest: nodeDigest, State: []byte(`{"brick":3}`), Complete: true,
			Pending: []*pb.PendingFile{{Path: "dicts/gen/shared.txt", Data: []byte(remote), TotalSize: int64(len(remote))}},
		},
		onPush: func() {
			if _, err := store.Put("dicts/gen/shared.txt", "operator changed\n", rows[0].Revision); err != nil {
				t.Fatal(err)
			}
		},
	}
	record := syncDelivery(t, store, caller).Sync(t.Context(), "node-a")
	if record.State != StateSynced {
		t.Fatalf("record = %+v", record)
	}
	if len(record.Conflicts) != 1 || !strings.Contains(record.Conflicts[0], "shared.txt") {
		t.Fatalf("conflicts = %v, want the operator-edit refusal", record.Conflicts)
	}
	got, err := store.Content(rules.ContentRef{Kind: "dicts", Origin: rules.OriginGenerated, Path: "dicts/gen/shared.txt"})
	if err != nil || got != "operator changed\n" {
		t.Fatalf("control version = %q, %v", got, err)
	}
}

// queryPendingCaller answers queries with queued replies and counts pushes, so
// a test can assert a same-digest refresh stayed a query.
type queryPendingCaller struct {
	mu      sync.Mutex
	replies []*pb.Reply
	pushes  int
}

func (c *queryPendingCaller) SyncRules(_ context.Context, _ string, request *pb.ProtocolMessage) (*pb.ProtocolMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if request.GetRequest().GetPush() != nil {
		c.pushes++
		return replyMessage(&pb.Reply{Node: "node-a", Complete: true}), nil
	}
	if len(c.replies) == 0 {
		return replyMessage(&pb.Reply{Node: "node-a"}), nil
	}
	reply := c.replies[0]
	c.replies = c.replies[1:]
	return replyMessage(reply), nil
}

// A query reply can carry pending files even when its digest already matches
// the control plane (a batch left behind by an interrupted push). The
// same-digest path must drain and land it instead of settling and dropping it.
func TestAForcedQueryDrainsPendingUnderAnUnchangedDigest(t *testing.T) {
	dir := t.TempDir()
	store := rules.New(dir)
	if _, err := store.Put("dicts/gen/control.txt", "control\n", ""); err != nil {
		t.Fatal(err)
	}
	digest, _, err := store.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	remote := "remote\n"
	caller := &queryPendingCaller{replies: []*pb.Reply{{
		Node: "node-a", Digest: digest, State: []byte(`{"brick":3}`),
		Pending: []*pb.PendingFile{{
			Path: "dicts/gen/remote.txt", Data: []byte(remote), TotalSize: int64(len(remote)),
		}},
	}}}
	record := syncDelivery(t, store, caller).EnsureReady("node-a")
	if record.State != StateSynced {
		t.Fatalf("record = %+v", record)
	}
	if caller.pushes != 0 {
		t.Fatalf("pushes = %d, want the refresh to stay a query", caller.pushes)
	}
	got, err := store.Content(rules.ContentRef{Kind: "dicts", Origin: rules.OriginGenerated, Path: "dicts/gen/remote.txt"})
	if err != nil || got != remote {
		t.Fatalf("landed = %q, %v; want the drained pending file", got, err)
	}
}

// A 16 MiB pending file comes back in four bounded batches; the control plane
// assembles it and lands the whole file.
func TestALargePendingFileTravelsInBatchesAndLandsWhole(t *testing.T) {
	dir := t.TempDir()
	store := rules.New(dir)
	body := strings.Repeat("q", 16<<20)
	sidecar := `{"node":"node-a","run":"r1"}` + "\n"
	nodeDigest := payloads.RulesDigest(map[string][]byte{
		"dicts/gen/big.txt":      []byte(body),
		"dicts/gen/big.txt.json": []byte(sidecar),
	})
	part := 4 << 20
	batch := func(offset int) *pb.Reply {
		end := offset + part
		if end > len(body) {
			end = len(body)
		}
		reply := &pb.Reply{
			Node: "node-a", Digest: nodeDigest, State: []byte(`{"brick":3}`),
			Pending: []*pb.PendingFile{{
				Path: "dicts/gen/big.txt", Data: []byte(body[offset:end]), Offset: int64(offset), TotalSize: int64(len(body)),
			}},
			More: end < len(body),
		}
		return reply
	}
	first := batch(0)
	first.Complete = true
	first.Pending = append(first.Pending, &pb.PendingFile{
		Path: "dicts/gen/big.txt.json", Data: []byte(sidecar), TotalSize: int64(len(sidecar)),
	})
	caller := &pendingCaller{nodeDigest: nodeDigest, pushReply: first}
	for offset := part; offset < len(body); offset += part {
		caller.drain = append(caller.drain, batch(offset))
	}
	record := syncDelivery(t, store, caller).Sync(t.Context(), "node-a")
	if record.State != StateSynced {
		t.Fatalf("record = %+v", record)
	}
	got, err := store.Content(rules.ContentRef{Kind: "dicts", Origin: rules.OriginGenerated, Path: "dicts/gen/big.txt"})
	if err != nil || got != body {
		t.Fatalf("landed %d bytes, %v; want %d", len(got), err, len(body))
	}
}
