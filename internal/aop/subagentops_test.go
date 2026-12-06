package aop

import (
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/chainreactors/cyber/exts/4zsubagentops"

	pb "github.com/chainreactors/cyber/aop"
	"github.com/c1ayooo/4zrcin/internal/ws"
)

// The subagent-ops namespace is not the core ProtocolMessage one: the reply is
// decoded by its Any type_url, and a node refusal (a core ProtocolError
// payload) must surface as the error, never as an empty list or a success.
func TestSubagentListAndStop(t *testing.T) {
	var mu sync.Mutex
	var kills []*subagentops.KillRequest
	refuse := false
	hub := startTestHub(t, func(h *testHub, conn *ws.Conn, env *pb.Envelope, payload *anypb.Any) {
		if payload == nil || payload.MessageName() != "cyber.z4subagentops.ProtocolMessage" {
			return
		}
		var msg subagentops.ProtocolMessage
		if payload.UnmarshalTo(&msg) != nil {
			return
		}
		if list := msg.GetList(); list != nil {
			if list.GetSessionId() != "parent-1" {
				t.Errorf("list session_id = %q", list.GetSessionId())
			}
			_ = replyAny(conn, env.Id, &subagentops.ProtocolMessage{Message: &subagentops.ProtocolMessage_Instances{
				Instances: &subagentops.ListResponse{Instances: []*subagentops.Instance{
					{
						SessionId: "child-1", Label: "后台侦察", Type: "researcher", Mode: "async",
						StartedAt: timestamppb.New(time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC)), Status: "running",
					},
					{SessionId: "child-2", Mode: "fork"},
				}},
			}})
			return
		}
		kill := msg.GetKill()
		if kill == nil {
			return
		}
		mu.Lock()
		kills = append(kills, kill)
		denied := refuse
		mu.Unlock()
		if denied {
			_ = replyEnv(conn, env.Id, &pb.ProtocolMessage{Message: &pb.ProtocolMessage_ProtocolError{
				ProtocolError: &pb.ProtocolError{Code: "SUBAGENT_OPS_REFUSED", Message: "instance not running"},
			}})
			return
		}
		_ = replyAny(conn, env.Id, &subagentops.ProtocolMessage{Message: &subagentops.ProtocolMessage_Killed{
			Killed: &subagentops.KillResponse{SessionId: kill.GetSessionId()},
		}})
	})
	conn, ctx := dialTestHub(t, hub)

	instances, err := conn.Subagents(ctx, "parent-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(instances) != 2 {
		t.Fatalf("instances = %+v", instances)
	}
	first := instances[0]
	if first.SessionID != "child-1" || first.Label != "后台侦察" || first.Type != "researcher" || first.Mode != "async" || first.Status != "running" {
		t.Fatalf("instance = %+v", first)
	}
	if want := time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC); !first.StartedAt.Equal(want) {
		t.Fatalf("startedAt = %s, want %s", first.StartedAt, want)
	}
	if second := instances[1]; second.SessionID != "child-2" || second.Mode != "fork" || !second.StartedAt.IsZero() {
		t.Fatalf("second instance = %+v", second)
	}

	if err := conn.StopSubagent(ctx, "parent-1", "child-1"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(kills) != 1 || kills[0].GetParentSessionId() != "parent-1" || kills[0].GetSessionId() != "child-1" {
		mu.Unlock()
		t.Fatalf("kill request = %+v", kills)
	}
	mu.Unlock()

	// The node's refusal is the answer: it names the code and its own words.
	refuse = true
	err = conn.StopSubagent(ctx, "parent-1", "child-1")
	if err == nil || !strings.Contains(err.Error(), "SUBAGENT_OPS_REFUSED") || !strings.Contains(err.Error(), "instance not running") {
		t.Fatalf("refused stop = %v", err)
	}
}

// A reply that is not an Instances payload (here: a Killed answer to a list)
// is a broken exchange and must be reported, never read as "no subagents".
func TestSubagentListRejectsUnexpectedReply(t *testing.T) {
	hub := startTestHub(t, func(h *testHub, conn *ws.Conn, env *pb.Envelope, payload *anypb.Any) {
		if payload == nil || payload.MessageName() != "cyber.z4subagentops.ProtocolMessage" {
			return
		}
		_ = replyAny(conn, env.Id, &subagentops.ProtocolMessage{Message: &subagentops.ProtocolMessage_Killed{
			Killed: &subagentops.KillResponse{SessionId: "child-1"},
		}})
	})
	conn, ctx := dialTestHub(t, hub)

	if _, err := conn.Subagents(ctx, "parent-1"); err == nil || !strings.Contains(err.Error(), "意外的子会话回复") {
		t.Fatalf("wrong reply = %v", err)
	}
}
