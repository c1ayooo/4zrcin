package aop

import (
	"encoding/json"
	"sync"
	"testing"

	"google.golang.org/protobuf/types/known/anypb"

	pb "github.com/c1ayooo/4zrcin/internal/aop/pb"
	"github.com/c1ayooo/4zrcin/internal/ws"
)

// 4z: the WAF outbound slowdown rides only a turn that asks for it. The type
// URL is matched literally by the node extension (4zcontrol/wafslowdown), which
// ignores anything else without an error, so the wire value is pinned here.
func TestWafSlowdownExtensionEncodesOnlyAPositiveInterval(t *testing.T) {
	if wafSlowdownExtension(0) != nil || wafSlowdownExtension(-5) != nil {
		t.Fatal("a non-positive interval must send no extension")
	}
	ext := wafSlowdownExtension(1500)
	if ext.GetTypeUrl() != "type.googleapis.com/4zrcin.WafSlowdown" {
		t.Fatalf("type url = %q", ext.GetTypeUrl())
	}
	if string(ext.GetValue()) != `{"min_interval_ms":1500}` {
		t.Fatalf("payload = %s", ext.GetValue())
	}
}

// A slowed turn carries the payload beside the extensions every turn has; a
// turn that did not ask is byte-identical to before.
func TestRunTurnCarriesTheWafSlowdownOnlyWhenAsked(t *testing.T) {
	collect := func(t *testing.T, ms int) []*anypb.Any {
		t.Helper()
		var mu sync.Mutex
		var extensions []*anypb.Any
		hub := startTestHub(t, func(h *testHub, conn *ws.Conn, env *pb.Envelope, payload *anypb.Any) {
			msg, ok := coreMessage(payload)
			if !ok || msg.GetRunTurnRequest() == nil {
				return
			}
			mu.Lock()
			extensions = append(extensions, msg.GetRunTurnRequest().GetExtensions()...)
			mu.Unlock()
			_ = replyEnv(conn, env.Id, &pb.ProtocolMessage{Message: &pb.ProtocolMessage_RunTurnResponse{
				RunTurnResponse: &pb.RunTurnResponse{Outcome: &pb.RunTurnResponse_Accepted{
					Accepted: &pb.TurnReceipt{SessionId: "s1", TurnId: "t1", State: "running"},
				}},
			}})
		})
		conn, ctx := dialTestHub(t, hub)
		if _, err := conn.RunTurnOpts(ctx, "s1", "t1", "继续", TurnOptions{WafSlowdownMS: ms}); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		defer mu.Unlock()
		return extensions
	}

	slowed := collect(t, 1500)
	found := false
	for _, ext := range slowed {
		if ext.GetTypeUrl() != "type.googleapis.com/4zrcin.WafSlowdown" {
			continue
		}
		found = true
		var payload struct {
			MinIntervalMS int `json:"min_interval_ms"`
		}
		if err := json.Unmarshal(ext.GetValue(), &payload); err != nil || payload.MinIntervalMS != 1500 {
			t.Fatalf("WafSlowdown payload = %s (%v)", ext.GetValue(), err)
		}
	}
	if !found {
		t.Fatalf("a slowed turn carried no pacing payload: %v", slowed)
	}
	for _, ext := range collect(t, 0) {
		if ext.GetTypeUrl() == "type.googleapis.com/4zrcin.WafSlowdown" {
			t.Fatal("a turn that did not ask for pacing carried the payload")
		}
	}
}
