package aop

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/types/known/anypb"

	jevpb "github.com/c1ayooo/4zrcin/internal/aop/jev"
	pb "github.com/c1ayooo/4zrcin/internal/aop/pb"
	"github.com/c1ayooo/4zrcin/internal/ws"
)

// The JEV library query rides the application stream as a cyber.jev
// ProtocolMessage, the same namespace shape as the guardrail calls. The
// session id only routes (the Hub resolves the session to its node and
// forwards); it does not scope the library. The tests pin the request shape,
// the decoded reply, and the node's refusal text.
func TestJevLibraryDecodesTheNodeReply(t *testing.T) {
	var sessionID string
	hub := startTestHub(t, func(h *testHub, conn *ws.Conn, env *pb.Envelope, payload *anypb.Any) {
		if payload == nil || payload.MessageName() != "cyber.jev.ProtocolMessage" {
			return
		}
		var msg jevpb.ProtocolMessage
		if payload.UnmarshalTo(&msg) != nil {
			return
		}
		request := msg.GetRequest()
		if request == nil {
			return
		}
		sessionID = request.GetSessionId()
		_ = replyAny(conn, env.Id, &jevpb.ProtocolMessage{Message: &jevpb.ProtocolMessage_Library{Library: &jevpb.GetLibraryResponse{
			Mode: "auto", Status: "ready", Revision: "rev-1", Learning: "auto",
			Claims: []*jevpb.ClaimDefinition{{
				Id: "c1", Type: 2 /* score */, Context: "哪个入口先试", Options: []string{"后台", "登录页"}, SourceTaskId: "task-1",
			}},
			Reflexes: []*jevpb.ReflexDefinition{{
				Id: "r1", When: "看到登录页", Decide: "先试默认口令", Observe: "记录响应码",
				ClaimIds: []string{"c1"}, Archived: true, ArchiveReason: "连续未命中",
			}},
		}}})
	})
	conn, ctx := dialTestHub(t, hub)

	library, err := conn.Library(ctx, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if sessionID != "s1" {
		t.Fatalf("session id = %q", sessionID)
	}
	if library.GetMode() != "auto" || library.GetStatus() != "ready" || library.GetRevision() != "rev-1" || library.GetLearning() != "auto" {
		t.Fatalf("library = %+v", library)
	}
	if len(library.GetClaims()) != 1 {
		t.Fatalf("claims = %+v", library.GetClaims())
	}
	claim := library.GetClaims()[0]
	if claim.GetId() != "c1" || claim.GetContext() != "哪个入口先试" || len(claim.GetOptions()) != 2 || claim.GetSourceTaskId() != "task-1" {
		t.Fatalf("claim = %+v", claim)
	}
	if len(library.GetReflexes()) != 1 {
		t.Fatalf("reflexes = %+v", library.GetReflexes())
	}
	reflex := library.GetReflexes()[0]
	if reflex.GetId() != "r1" || reflex.GetWhen() != "看到登录页" || !reflex.GetArchived() || reflex.GetArchiveReason() != "连续未命中" {
		t.Fatalf("reflex = %+v", reflex)
	}
	if len(reflex.GetClaimIds()) != 1 || reflex.GetClaimIds()[0] != "c1" {
		t.Fatalf("reflex claims = %+v", reflex.GetClaimIds())
	}
}

// The node's refusals ride back as a core ProtocolError: an unconfigured JEV
// extension and a session that is not open on the node both surface with
// their code and text, never as an empty library.
func TestJevLibrarySurfacesTheNodeRefusal(t *testing.T) {
	hub := startTestHub(t, func(h *testHub, conn *ws.Conn, env *pb.Envelope, payload *anypb.Any) {
		if payload == nil || payload.MessageName() != "cyber.jev.ProtocolMessage" {
			return
		}
		_ = replyEnv(conn, env.Id, &pb.ProtocolMessage{Message: &pb.ProtocolMessage_ProtocolError{
			ProtocolError: &pb.ProtocolError{Code: "JEV_DENIED", Message: "session is not open on this node"},
		}})
	})
	conn, ctx := dialTestHub(t, hub)

	_, err := conn.Library(ctx, "s1")
	if err == nil || !strings.Contains(err.Error(), "JEV_DENIED") || !strings.Contains(err.Error(), "session is not open on this node") {
		t.Fatalf("refusal = %v", err)
	}
}

// A reply that is not a library (the namespace answered with something else,
// or the binary pair drifted) is an error naming the shape, not a zero value.
func TestJevLibraryRejectsUnexpectedReply(t *testing.T) {
	hub := startTestHub(t, func(h *testHub, conn *ws.Conn, env *pb.Envelope, payload *anypb.Any) {
		if payload == nil || payload.MessageName() != "cyber.jev.ProtocolMessage" {
			return
		}
		_ = replyAny(conn, env.Id, &jevpb.ProtocolMessage{Message: &jevpb.ProtocolMessage_Idle{
			Idle: &jevpb.WaitIdleResponse{Settled: true},
		}})
	})
	conn, ctx := dialTestHub(t, hub)

	if _, err := conn.Library(ctx, "s1"); err == nil || !strings.Contains(err.Error(), "意外") {
		t.Fatalf("unexpected reply = %v", err)
	}
}
