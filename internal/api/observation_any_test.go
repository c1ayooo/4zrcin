package api

// The late-event backfill re-decodes the Hub's proto JSON into the AOP event
// type. protojson resolves an Any extension through the global type registry, so
// a harness message with no vendored generated descriptor in this process makes
// the whole event fail to decode; the backfill then advances the cursor past it
// and the event is lost. This test locks the registration of the vendored
// harness types that the observation path depends on.

import (
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/anypb"

	pb "github.com/c1ayooo/4zrcin/internal/aop/pb"
	types "github.com/c1ayooo/4zrcin/internal/aop/types"
)

func TestObservedEventDecodesRegisteredAnyExtensions(t *testing.T) {
	history, err := anypb.New(&types.SessionHistory{Mode: types.SessionHistory_MODE_SNAPSHOT})
	if err != nil {
		t.Fatal(err)
	}
	llmRequest, err := anypb.New(&types.LLMRequestDetail{})
	if err != nil {
		t.Fatal(err)
	}
	event := &pb.Event{
		Id:         "ev-1",
		SessionId:  "s-child",
		Extensions: []*anypb.Any{history, llmRequest},
		Payload:    &pb.Event_Status{Status: &pb.Status{State: "running"}},
	}
	raw, err := protojson.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeObservedEvent(raw)
	if err != nil {
		t.Fatalf("an event with harness typed extensions did not decode: %v", err)
	}
	extensions := decoded.GetExtensions()
	if len(extensions) != 2 {
		t.Fatalf("extensions = %d, want 2", len(extensions))
	}
	for i, want := range []string{"cyber.chat.SessionHistory", "cyber.agent.LLMRequestDetail"} {
		if got := string(extensions[i].MessageName()); got != want {
			t.Fatalf("extension %d = %q, want %q", i, got, want)
		}
	}
}
