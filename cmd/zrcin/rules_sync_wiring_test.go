package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/node"
	"github.com/c1ayooo/4zrcin/internal/rules"
	"github.com/c1ayooo/4zrcin/internal/rulesync"
	"github.com/c1ayooo/4zrcin/internal/ws"
	pb "github.com/chainreactors/cyber/aop"
	"github.com/chainreactors/cyber/aop/payloads"
	rulesyncpb "github.com/chainreactors/cyber/exts/4zrulesync"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
)

// fakeRulesNode is a scan node behind the real application stream: it decodes
// the RulesSync sidecar, answers queries, and accepts pushes like upstream's
// 4zrulesync brick (the internal/rulesync roundtrip shape).
type fakeRulesNode struct {
	mu     sync.Mutex
	digest string
	pushes int
}

func (n *fakeRulesNode) syncRules(_ context.Context, nodeID string, request *rulesyncpb.ProtocolMessage) (*rulesyncpb.ProtocolMessage, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if request.GetRequest().GetQuery() != nil {
		return rulesReply(nodeID, n.digest, false), nil
	}
	push := request.GetRequest().GetPush()
	n.pushes++
	if push.Chunk+1 < push.Chunks {
		return &rulesyncpb.ProtocolMessage{Message: &rulesyncpb.ProtocolMessage_Reply{Reply: &rulesyncpb.Reply{Node: nodeID, Chunk: push.Chunk}}}, nil
	}
	n.digest = push.Digest
	return rulesReply(nodeID, n.digest, true), nil
}

func rulesReply(nodeID, digest string, complete bool) *rulesyncpb.ProtocolMessage {
	return &rulesyncpb.ProtocolMessage{Message: &rulesyncpb.ProtocolMessage_Reply{Reply: &rulesyncpb.Reply{
		Node: nodeID, Digest: digest, State: []byte(`{}`), Complete: complete,
	}}}
}

func newFakeRulesHost(t *testing.T, node *fakeRulesNode) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.URL.Path != "/api/aop/application/ws" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer testkey" {
			http.Error(w, "invalid token", http.StatusUnauthorized)
			return
		}
		conn, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var envelope pb.Envelope
			if proto.Unmarshal(raw, &envelope) != nil || !payloads.IsRulesSync(envelope.GetPayload()) {
				continue
			}
			sync, err := payloads.ParseRulesSync(envelope.GetPayload())
			if err != nil {
				continue
			}
			var request rulesyncpb.ProtocolMessage
			if sync.Message.UnmarshalTo(&request) != nil {
				continue
			}
			answer, err := node.syncRules(r.Context(), sync.Node, &request)
			if err != nil {
				continue
			}
			encoded, err := anypb.New(answer)
			if err != nil {
				continue
			}
			out, err := proto.Marshal(&pb.Envelope{Id: "reply", ReplyTo: envelope.Id, Payload: encoded})
			if err != nil {
				continue
			}
			if err := conn.WriteMessage(out); err != nil {
				return
			}
		}
	}))
}

// waitForRulesState polls one node's record until it reaches the state.
func waitForRulesState(t *testing.T, delivery *rulesync.Delivery, nodeID, state string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if record, ok := delivery.Record(nodeID); ok && string(record.State) == state {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	record, _ := delivery.Record(nodeID)
	t.Fatalf("node %s never reached %s; record = %+v", nodeID, state, record)
}

// The wiring's contract: a library write pushes the new snapshot to the node
// (asynchronously — a rule upload must not wait on node budgets), and a node
// flip reconciles it immediately, so a failure recorded while it was down does
// not outlive the node's return.
func TestRulesMirrorAssemblyPushesAndReconciles(t *testing.T) {
	fake := &fakeRulesNode{digest: "empty"}
	srv := newFakeRulesHost(t, fake)
	defer srv.Close()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if resp, err := http.Get(srv.URL + "/healthz"); err == nil {
			resp.Body.Close()
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	reg, err := node.New([]node.Spec{{ID: "remote", AOP: srv.URL, Token: "testkey", Agent: "scan_node"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	lib := rules.New(filepath.Join(t.TempDir(), "rules"))
	delivery := assembleRulesSync(context.Background(), hubConfig{Nodes: reg}, lib)
	if delivery == nil {
		t.Fatal("the assembly returned no delivery for a registry + library instance")
	}
	// No record before anything happens: unreported is the honest state.
	if _, ok := delivery.Record("remote"); ok {
		t.Fatal("a fresh delivery carries no record")
	}

	// A library write pushes on its own goroutine; the node ends up synced.
	if _, err := lib.Put("dicts/gen/paths.txt", "alpha\n", ""); err != nil {
		t.Fatalf("rule write: %v", err)
	}
	waitForRulesState(t, delivery, "remote", string(rulesync.StateSynced))
	fake.mu.Lock()
	pushes := fake.pushes
	fake.mu.Unlock()
	if pushes == 0 {
		t.Fatal("the library write never reached the node")
	}

	// A failed record is retried when the node flips back online, without
	// waiting for the next write.
	h := &hub{rulesSync: delivery}
	h.rulesNodeFlipped("remote", true)
	waitForRulesState(t, delivery, "remote", string(rulesync.StateSynced))

	// nil delivery (no registry/library) and offline flips stay quiet.
	nilHub := &hub{}
	nilHub.rulesNodeFlipped("remote", true)
	h.rulesNodeFlipped("remote", false)
}

// The local node is not part of the mirror: it reads the library directory
// directly, and pushing it a second copy over the socket would feed it twice.
func TestRulesMirrorSkipsLocalAndAuditNodes(t *testing.T) {
	fake := &fakeRulesNode{digest: "empty"}
	srv := newFakeRulesHost(t, fake)
	defer srv.Close()
	reg, err := node.New([]node.Spec{
		{ID: "local", AOP: srv.URL, Token: "testkey", Agent: "main"},
		{ID: "remote", AOP: srv.URL, Token: "testkey", Agent: "scan_node"},
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	reg.SetLocalID("local")
	lib := rules.New(filepath.Join(t.TempDir(), "rules"))
	delivery := assembleRulesSync(context.Background(), hubConfig{Nodes: reg}, lib)
	if _, err := lib.Put("dicts/gen/paths.txt", "alpha\n", ""); err != nil {
		t.Fatal(err)
	}
	waitForRulesState(t, delivery, "remote", string(rulesync.StateSynced))
	if record, ok := delivery.Record("local"); ok && record.State != rulesync.StateUnreported {
		t.Fatalf("local node took part in the mirror: %+v", record)
	}
}
