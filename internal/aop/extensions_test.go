package aop

import (
	"sync"
	"testing"

	"google.golang.org/protobuf/types/known/anypb"

	"github.com/c1ayooo/4zrcin/internal/ws"
	pb "github.com/chainreactors/cyber/aop"
	"github.com/chainreactors/cyber/aop/payloads"
)

// captureTurnExtensions runs one turn against a fake hub and returns the
// extension list the RunTurnRequest carried, in wire order.
func captureTurnExtensions(t *testing.T, opts TurnOptions) []*anypb.Any {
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
	if _, err := conn.RunTurnOpts(ctx, "s1", "t1", "完整任务书", opts); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	return append([]*anypb.Any(nil), extensions...)
}

// A turn without caller extensions must carry exactly the extensions this
// client builds itself — nothing appended, nothing reordered. The request
// bytes for an existing dispatch stay what they always were; this is the
// contract the acceptance criteria pin.
func TestRunTurnWithoutCallerExtensionsCarriesOnlyBuiltOnes(t *testing.T) {
	got := captureTurnExtensions(t, TurnOptions{
		Eval: "验收", Goal: "目标", ToolEnv: map[string]string{"K": "V"}, WorkDir: "/data/cases/in_1",
	})
	want := []string{agentRunOptionsTypeURL, RunGoalExtensionURL, ToolEnvExtensionURL, WorkDirExtensionURL}
	if len(got) != len(want) {
		t.Fatalf("extensions = %d entries (%v), want exactly %v", len(got), urlsOf(got), want)
	}
	for i, ext := range got {
		if ext.GetTypeUrl() != want[i] {
			t.Fatalf("extension %d = %s, want %s", i, ext.GetTypeUrl(), want[i])
		}
	}
}

// Caller extensions travel verbatim after the client's own extensions, in
// order: the CaseSeed payload lands on the same RunTurnRequest the node
// decodes, never folded into or ahead of the built ones.
func TestRunTurnAppendsCallerExtensionsAfterItsOwn(t *testing.T) {
	seed, err := payloads.CaseSeedExtension([]payloads.CaseSeedFile{
		{Path: ".zrcin/run-input.json", Mode: 0o600, Data: []byte("{}")},
	})
	if err != nil || seed == nil {
		t.Fatalf("seed extension missing: %v", err)
	}
	got := captureTurnExtensions(t, TurnOptions{
		Goal:       "目标",
		WorkDir:    "/data/cases/in_1",
		Extensions: []*anypb.Any{seed},
	})
	// The caller's extensions land after every built one (RunGoal, then
	// WorkDir), verbatim and in order.
	if len(got) != 3 {
		t.Fatalf("extensions = %v, want [RunGoal WorkDir CaseSeed]", urlsOf(got))
	}
	if got[0].GetTypeUrl() != RunGoalExtensionURL || got[1].GetTypeUrl() != WorkDirExtensionURL {
		t.Fatalf("built extensions = %v, want RunGoal then WorkDir", urlsOf(got))
	}
	if got[2].GetTypeUrl() != payloads.CaseSeedExtensionURL {
		t.Fatalf("last extension = %s, want the caller's CaseSeed", got[2].GetTypeUrl())
	}
	files, parseErr := payloads.ParseCaseSeed(got[2])
	if parseErr != nil || len(files) != 1 || files[0].Path != ".zrcin/run-input.json" {
		t.Fatalf("caller extension did not survive the round trip: %v %v", files, parseErr)
	}
}

func urlsOf(exts []*anypb.Any) []string {
	out := make([]string, 0, len(exts))
	for _, ext := range exts {
		out = append(out, ext.GetTypeUrl())
	}
	return out
}
