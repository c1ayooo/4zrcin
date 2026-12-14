package ioa

// Conformance tests for the IOA v1 application protocol.
//
// The accept/reject tables are copied from cyber-harness
// core/collaboration/message_test.go at saker/fixes @ 1836a0c1 (4z: the upstream branch name, kept verbatim) so zrcin's
// observer agrees with the protocol owner. They are vendored as a test fixture,
// not generated: when the harness definition changes, sync
// internal/ioa/protocol/message.go and update this file together (see
// internal/ioa/protocol/README.md).
//
// The drift matrix at the bottom pins one case per validation rule that had
// diverged between zrcin's former hand-copied v1.go and the harness definition,
// so a regression in either direction fails a named test.

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestApplicationProtocolRoundTrip copies the harness round-trip table: every
// event type parses back to the same envelope and application fields are direct
// IOA metadata, not nested under an application key.
func TestApplicationProtocolRoundTrip(t *testing.T) {
	for _, record := range []Envelope{
		{Version: ProtocolVersion, Event: EventMessage, ID: "input", Source: Address{SessionID: "peer"}, Target: Address{SessionID: "worker"}, Interrupt: true},
		{Version: ProtocolVersion, Event: EventInboxRoute, ID: "route", Source: Address{TaskID: "upstream"}, Target: Address{TaskID: "durable"}, Agent: &Agent{Name: "audit", Mode: "active"}, Status: "routed"},
		{Version: ProtocolVersion, Event: EventSubagentDelegate, ID: "delegate-child", Source: Address{SessionID: "parent"}, Target: Address{TaskID: "durable", SessionID: "child"}, CallID: "call", Agent: &Agent{Type: "audit", Model: "model", Mode: "fork"}},
		{Version: ProtocolVersion, Event: EventSubagentReturn, ID: "return-child", Source: Address{TaskID: "durable", SessionID: "child"}, Target: Address{SessionID: "parent"}, Status: "completed"},
		{Version: ProtocolVersion, Event: EventTaskResult, ID: "result", Source: Address{TaskID: "durable", SessionID: "child"}, Chain: []string{"upstream", "durable"}, Status: "completed"},
	} {
		t.Run(string(record.Event), func(t *testing.T) {
			meta := record.Meta()
			meta["foreign.app"] = map[string]any{"arbitrary": []any{true, 3, "x"}}
			data, err := json.Marshal(meta)
			if err != nil {
				t.Fatal(err)
			}
			var wire map[string]any
			if err := json.Unmarshal(data, &wire); err != nil {
				t.Fatal(err)
			}
			parsed, err := ParseEnvelope(wire)
			if err != nil || parsed == nil || !reflect.DeepEqual(record, *parsed) {
				t.Fatalf("round trip: %#v %v", parsed, err)
			}
			if wire["event"] != string(record.Event) || wire["cyber.harness"] != nil {
				t.Fatalf("application fields must be direct metadata: %s", data)
			}
		})
	}
}

// TestApplicationProtocolRejectsMalformedAndForeignVersions copies the harness
// rejection table: malformed wire values and lifecycle/feedback misuse are
// rejected, never partially accepted.
func TestApplicationProtocolRejectsMalformedAndForeignVersions(t *testing.T) {
	for name, value := range map[string]any{
		"null-event":             map[string]any{"version": 1, "event": nil},
		"wrong-event-type":       map[string]any{"version": 1, "event": []any{}},
		"missing-version":        map[string]any{"event": "message"},
		"future-version":         map[string]any{"version": 2, "event": "message"},
		"unknown-event":          map[string]any{"version": 1, "event": "delegate"},
		"null-address":           map[string]any{"version": 1, "event": "message", "source": nil},
		"unknown-address":        map[string]any{"version": 1, "event": "message", "target": map[string]any{"worker_id": "unknown"}},
		"wrong-address-type":     map[string]any{"version": 1, "event": "message", "target": map[string]any{"session_id": 10}},
		"wrong-interrupt-type":   map[string]any{"version": 1, "event": "message", "interrupt": "true"},
		"message-feedback-chain": Envelope{Version: ProtocolVersion, Event: EventMessage, Chain: []string{"task"}},
		"route-no-id":            Envelope{Version: ProtocolVersion, Event: EventInboxRoute, Target: Address{TaskID: "task"}},
		"delegate-no-target":     Envelope{Version: ProtocolVersion, Event: EventSubagentDelegate, ID: "stable"},
		"route-tool-call":        Envelope{Version: ProtocolVersion, Event: EventInboxRoute, ID: "stable", Target: Address{TaskID: "task"}, CallID: "call"},
		"node-only-delegate":     Envelope{Version: ProtocolVersion, Event: EventSubagentDelegate, ID: "stable", Target: Address{NodeID: "node"}},
		"return-no-execution":    Envelope{Version: ProtocolVersion, Event: EventSubagentReturn, ID: "stable", Source: Address{TaskID: "task"}},
		"result-interrupt":       Envelope{Version: ProtocolVersion, Event: EventTaskResult, ID: "stable", Interrupt: true},
		"result-delegation":      Envelope{Version: ProtocolVersion, Event: EventTaskResult, ID: "stable", CallID: "call"},
		"result-no-id":           Envelope{Version: ProtocolVersion, Event: EventTaskResult},
		"message-lifecycle":      Envelope{Version: ProtocolVersion, Event: EventMessage, Agent: &Agent{}},
	} {
		t.Run(name, func(t *testing.T) {
			meta, _ := value.(map[string]any)
			if record, ok := value.(Envelope); ok {
				meta = record.Meta()
			}
			if e, err := ParseEnvelope(meta); err == nil || e != nil {
				t.Fatalf("accepted invalid application data: %#v", value)
			}
		})
	}
}

// TestOnlyDirectApplicationEventsAreInterpreted copies the harness foreign-data
// table: generic IOA metadata must not acquire harness semantics.
func TestOnlyDirectApplicationEventsAreInterpreted(t *testing.T) {
	for _, meta := range []map[string]any{nil, {"other.app": map[string]any{"version": 999}}, {"cyber.harness": Envelope{Version: ProtocolVersion, Event: EventMessage}}, {"target_session_id": "old", "interrupt": true, "subagent": map[string]any{"phase": "delegate"}}} {
		if e, err := ParseEnvelope(meta); err != nil || e != nil {
			t.Fatalf("generic IOA metadata acquired Harness semantics: %#v %v", e, err)
		}
	}
}

// TestOptionalAddressesDoNotProduceEmptyWireObjects copies the harness wire-shape
// table: zero addresses stay out of the metadata object.
func TestOptionalAddressesDoNotProduceEmptyWireObjects(t *testing.T) {
	data, err := json.Marshal(Envelope{Version: ProtocolVersion, Event: EventMessage}.Meta())
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err = json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	if len(wire) != 2 {
		t.Fatalf("zero addresses leaked into wire envelope: %s", data)
	}
}

// TestConformanceCoversAuditDriftRules is the named regression matrix for
// .scratch/integration-audit.md §2.2: each rule that had diverged between the
// former hand-copied v1.go and core/collaboration/message.go gets one case.
func TestConformanceCoversAuditDriftRules(t *testing.T) {
	for _, tc := range []struct {
		name   string
		record any
		accept bool
	}{
		// Rule 1: message cannot contain lifecycle or feedback fields.
		{"message-with-agent", Envelope{Version: ProtocolVersion, Event: EventMessage, Agent: &Agent{Name: "x"}}, false},
		{"message-with-status", Envelope{Version: ProtocolVersion, Event: EventMessage, Status: "routed"}, false},
		{"message-with-call-id", Envelope{Version: ProtocolVersion, Event: EventMessage, CallID: "call"}, false},
		{"message-with-chain", Envelope{Version: ProtocolVersion, Event: EventMessage, Chain: []string{"task"}}, false},

		// Rule 2: inbox.route and subagent.delegate require a target task or session.
		{"route-without-target", Envelope{Version: ProtocolVersion, Event: EventInboxRoute, ID: "route"}, false},
		{"delegate-without-target", Envelope{Version: ProtocolVersion, Event: EventSubagentDelegate, ID: "delegate"}, false},
		{"delegate-node-only-target", Envelope{Version: ProtocolVersion, Event: EventSubagentDelegate, ID: "delegate", Target: Address{NodeID: "node"}}, false},

		// Rule 3: subagent.return requires the source session.
		{"return-without-source-session", Envelope{Version: ProtocolVersion, Event: EventSubagentReturn, ID: "return", Source: Address{TaskID: "task"}}, false},

		// Rule 4: inbox.route cannot carry a delegation call id.
		{"route-with-call-id", Envelope{Version: ProtocolVersion, Event: EventInboxRoute, ID: "route", Target: Address{TaskID: "task"}, CallID: "call"}, false},

		// Rule 5: delegate/return do not require call_id + agent. A host-owned
		// dispatch may carry an empty ParentToolCallID, and the harness accepts
		// it as long as the record has a stable id and the required address.
		{"host-owned-delegate", Envelope{Version: ProtocolVersion, Event: EventSubagentDelegate, ID: "delegate", Target: Address{SessionID: "child"}}, true},
		{"host-owned-return", Envelope{Version: ProtocolVersion, Event: EventSubagentReturn, ID: "return", Source: Address{SessionID: "child"}, Target: Address{SessionID: "parent"}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta := map[string]any(nil)
			switch record := tc.record.(type) {
			case Envelope:
				meta = record.Meta()
			case map[string]any:
				meta = record
			default:
				t.Fatalf("unsupported record type %T", tc.record)
			}
			parsed, err := ParseEnvelope(meta)
			if tc.accept {
				if err != nil || parsed == nil {
					t.Fatalf("accepted harness-valid record rejected: %+v/%v", parsed, err)
				}
				return
			}
			if err == nil || parsed != nil {
				t.Fatalf("accepted invalid record: %+v/%v", parsed, err)
			}
		})
	}
}
