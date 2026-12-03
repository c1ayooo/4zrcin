package rulesync

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/rules"
	"github.com/c1ayooo/4zrcin/internal/ws"
	pb "github.com/chainreactors/cyber/aop"
	"github.com/chainreactors/cyber/aop/payloads"
	rulesyncpb "github.com/chainreactors/cyber/exts/4zrulesync"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
)

// roundTripLibrary is a one-file control-plane snapshot.
type roundTripLibrary struct {
	digest string
	files  []rules.SnapshotFile
}

func (l roundTripLibrary) Snapshot() (string, []rules.SnapshotFile, error) {
	return l.digest, l.files, nil
}

func (l roundTripLibrary) Removed() ([]string, error) { return nil, nil }

func (l roundTripLibrary) LandGenerated(string, []rules.PendingFile, map[string]string) (rules.LandResult, error) {
	return rules.LandResult{}, nil
}

// fakeChannelNode is a node behind the real AOP application stream: it decodes
// the RulesSync sidecar and answers a query or the final push chunk the way
// the node extension does.
type fakeChannelNode struct {
	mu     sync.Mutex
	digest string
	pushes int
}

func (n *fakeChannelNode) SyncRules(_ context.Context, nodeID string, request *rulesyncpb.ProtocolMessage) (*rulesyncpb.ProtocolMessage, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if request.GetRequest().GetQuery() != nil {
		return reply(n.digest, false), nil
	}
	push := request.GetRequest().GetPush()
	n.pushes++
	if push.Chunk+1 < push.Chunks {
		return &rulesyncpb.ProtocolMessage{Message: &rulesyncpb.ProtocolMessage_Reply{Reply: &rulesyncpb.Reply{Node: nodeID, Chunk: push.Chunk}}}, nil
	}
	n.digest = push.Digest
	return reply(n.digest, true), nil
}

func reply(digest string, complete bool) *rulesyncpb.ProtocolMessage {
	return &rulesyncpb.ProtocolMessage{Message: &rulesyncpb.ProtocolMessage_Reply{Reply: &rulesyncpb.Reply{
		Node: "scan_node", Digest: digest, State: []byte(`{"brick":3}`), Complete: complete,
	}}}
}

// The delivery, the real AOP client and a fake node speaking the real sidecar
// reconcile over one stream: the first sync pushes, the second is a query.
func TestDeliveryRoundTripsOverTheApplicationStream(t *testing.T) {
	library := roundTripLibrary{
		digest: payloads.RulesDigest(map[string][]byte{"dicts/gen/paths.txt": []byte("alpha\n")}),
		files:  []rules.SnapshotFile{{Path: "dicts/gen/paths.txt", Data: []byte("alpha\n")}},
	}
	node := &fakeChannelNode{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.URL.Path != "/api/aop/application/ws" {
			http.NotFound(w, r)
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
			answer, err := node.SyncRules(r.Context(), sync.Node, &request)
			if err != nil {
				continue
			}
			payload, err := proto.Marshal(answer)
			if err != nil {
				continue
			}
			var out pb.Envelope
			out.Id = "reply"
			out.ReplyTo = envelope.Id
			out.Payload = &anypb.Any{TypeUrl: "type.googleapis.com/cyber.z4rulesync.ProtocolMessage", Value: payload}
			rawOut, err := proto.Marshal(&out)
			if err != nil {
				continue
			}
			if err := conn.WriteMessage(rawOut); err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	waitForHealth(t, srv.URL)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := aop.New(srv.URL, "testkey").Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	delivery := NewDelivery(Deps{
		Caller:   conn,
		Library:  library,
		AgentID:  func(nodeID string) (string, bool) { return nodeID, true },
		Instance: func(string) int32 { return 1 },
	})
	if record := delivery.Sync(ctx, "scan_node"); record.State != StateSynced {
		t.Fatalf("first sync = %+v", record)
	}
	if node.pushes == 0 {
		t.Fatal("the first sync did not push")
	}
	if record := delivery.Sync(ctx, "scan_node"); record.State != StateSynced {
		t.Fatalf("second sync = %+v", record)
	}
	if node.pushes != 1 {
		t.Fatalf("pushes = %d, want one (the second sync should query only)", node.pushes)
	}
}

// waitForHealth waits until the httptest server answers, so the first dial
// does not race the listener.
func waitForHealth(t *testing.T, url string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(url + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the fake hub did not answer")
}
