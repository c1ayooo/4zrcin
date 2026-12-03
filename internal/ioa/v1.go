package ioa

// The IOA v1 application protocol itself is defined by cyber-harness and
// vendored unchanged under internal/ioa/protocol (see
// internal/ioa/protocol/README.md). This file is the thin adapter that keeps
// zrcin's historical exported names so callers and the observer do not change;
// it must not add rules on top of the vendored definition.

import "github.com/c1ayooo/4zrcin/internal/ioa/protocol"

// ProtocolVersion is the harness application metadata version this observer
// understands. Records without "event" are another application's IOA data and
// are not executable harness work.
const ProtocolVersion = protocol.Version

// Event is one application event carried directly in IOA meta.
type Event = protocol.Event

// The application events zrcin recognizes. Their definition is the vendored
// harness protocol; these names exist for callers written before it.
const (
	EventMessage          = protocol.Message
	EventInboxRoute       = protocol.InboxRoute
	EventSubagentDelegate = protocol.SubagentDelegate
	EventSubagentReturn   = protocol.SubagentReturn
	EventTaskResult       = protocol.TaskResult
)

// Address identifies a task and/or a live session inside an IOA node.
type Address = protocol.Address

// Agent describes a delegated agent.
type Agent = protocol.Agent

// Envelope is the v1 application record carried in IOA meta. Its Validate method
// is the vendored harness validation; there is no second rule set here.
type Envelope = protocol.Envelope

// IsProtocolField reports whether a meta key belongs to the harness application
// protocol. Other keys are another application's data.
func IsProtocolField(key string) bool { return protocol.IsField(key) }

// ParseEnvelope recognizes direct v1 metadata. A record without "event" is not
// harness work and returns (nil, nil); malformed protocol metadata returns an
// error so the observer can retain it as a rejected record instead of dropping
// it silently.
func ParseEnvelope(meta map[string]any) (*Envelope, error) { return protocol.Parse(meta) }
