package aopexec

import (
	"testing"

	"google.golang.org/protobuf/types/known/anypb"

	pb "github.com/chainreactors/cyber/aop"
	"github.com/chainreactors/cyber/aop/payloads"
	"github.com/chainreactors/cyber/aop/tool"
	"github.com/chainreactors/cyber/aop/traffic"
)

func flowEvent(t *testing.T, sidecars ...*anypb.Any) *pb.Event {
	t.Helper()
	ext, err := anypb.New(&traffic.Flow{
		Id: "f1", Complete: true,
		Request: &traffic.HttpRequest{Method: "GET", Url: "http://target/"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return &pb.Event{Id: "flow-1", Extensions: sidecars, Payload: &pb.Event_Extension{Extension: ext}}
}

func artifactEvent(t *testing.T, sidecars ...*anypb.Any) *pb.Event {
	t.Helper()
	ext, err := anypb.New(&tool.Artifact{ResultId: "r1", Tool: "gogo", Kind: "service", Target: "10.0.0.5:2222"})
	if err != nil {
		t.Fatal(err)
	}
	return &pb.Event{Id: "artifact-1", Extensions: sidecars, Payload: &pb.Event_Extension{Extension: ext}}
}

// rawSidecar builds a sidecar exactly as a node extension would: pre-built Any
// with the control plane's type URL, so the exact-URL match sees it.
func rawSidecar(url, json string) *anypb.Any {
	return &anypb.Any{TypeUrl: url, Value: []byte(json)}
}

// The fence's verdict rides the flow event as a sidecar; the structured fields
// carry it verbatim. A flow without the sidecar reads as unjudged — no
// invented action, no borrowed default.
func TestFlowEventCarriesTrafficVerdict(t *testing.T) {
	verdict := payloads.TrafficVerdictExtension(payloads.TrafficVerdict{
		Action: "block", RuleID: "rule-7", Reason: "范围外主机", Shadow: true, DefaultMissed: true, Passive: true,
	})
	if verdict == nil {
		t.Fatal("verdict sidecar missing")
	}
	out := event(flowEvent(t, verdict))
	if out.TrafficVerdict == nil {
		t.Fatal("the verdict was dropped")
	}
	v := out.TrafficVerdict
	if v.Action != "block" || v.RuleID != "rule-7" || v.Reason != "范围外主机" || !v.Shadow || !v.DefaultMissed || !v.Passive {
		t.Fatalf("verdict = %+v", v)
	}
	if out.Honeypot != nil {
		t.Fatalf("a flow without a honeypot sidecar must not grow one: %+v", out.Honeypot)
	}
	// No sidecar at all: unjudged stays unjudged.
	if bare := event(flowEvent(t)); bare.TrafficVerdict != nil {
		t.Fatalf("unjudged flow grew a verdict: %+v", bare.TrafficVerdict)
	}
	// A sidecar whose action is not one of the contract's three values is not
	// a verdict: the field stays nil.
	if bare := event(flowEvent(t, rawSidecar(payloads.TrafficVerdictExtensionURL, `{"action":"deny"}`))); bare.TrafficVerdict != nil {
		t.Fatalf("an unknown action decoded as a verdict: %+v", bare.TrafficVerdict)
	}
}

// The honeypot assessment rides both the artifact event (gogo/spray records)
// and the captured flow event. An assessment without a usable target or hits
// is not a verdict: nothing is decoded.
func TestArtifactAndFlowEventsCarryHoneypotVerdict(t *testing.T) {
	honeypot := payloads.HoneypotVerdictExtension(payloads.HoneypotVerdict{
		Target: "10.0.0.5:2222", Tool: "gogo", Score: 0.95,
		Hits: []payloads.HoneypotHit{{
			ID: "cowrie_default_ssh_banner", Name: "Cowrie", Confidence: 0.95,
			Matches: []payloads.HoneypotMatch{{Field: "port", Pattern: "2222", Value: "2222"}},
		}},
	})
	if honeypot == nil {
		t.Fatal("honeypot sidecar missing")
	}
	out := event(artifactEvent(t, honeypot))
	if out.Honeypot == nil {
		t.Fatal("the honeypot assessment was dropped from the artifact event")
	}
	if out.Honeypot.Target != "10.0.0.5:2222" || len(out.Honeypot.Hits) != 1 ||
		out.Honeypot.Hits[0].ID != "cowrie_default_ssh_banner" || out.Honeypot.Hits[0].Confidence != 0.95 ||
		len(out.Honeypot.Hits[0].Matches) != 1 || out.Honeypot.Hits[0].Matches[0].Field != "port" {
		t.Fatalf("honeypot = %+v", out.Honeypot)
	}
	if out.TrafficVerdict != nil {
		t.Fatalf("an artifact without a verdict sidecar must not grow one: %+v", out.TrafficVerdict)
	}
	// The flow event carries the same assessment next to a verdict sidecar.
	verdict := payloads.TrafficVerdictExtension(payloads.TrafficVerdict{Action: "record"})
	out = event(flowEvent(t, verdict, honeypot))
	if out.Honeypot == nil || out.Honeypot.Target != "10.0.0.5:2222" {
		t.Fatalf("flow event lost the honeypot assessment: %+v", out.Honeypot)
	}
	if out.TrafficVerdict == nil || out.TrafficVerdict.Action != "record" {
		t.Fatalf("flow event lost the verdict beside the honeypot sidecar: %+v", out.TrafficVerdict)
	}
	// An assessment that identifies no target is not a verdict.
	if bare := event(flowEvent(t, rawSidecar(payloads.HoneypotVerdictExtensionURL,
		`{"target":"","score":0.9,"hits":[{"id":"x","name":"X","confidence":0.9}]}`))); bare.Honeypot != nil {
		t.Fatalf("a target-less assessment decoded as a verdict: %+v", bare.Honeypot)
	}
	// No sidecar: no assessment — the miss publishes nothing.
	if bare := event(flowEvent(t)); bare.Honeypot != nil {
		t.Fatalf("unassessed flow grew a honeypot verdict: %+v", bare.Honeypot)
	}
}
