package ioa

// The IOA application protocol itself is defined by cyber-harness and lives in
// the engine package github.com/chainreactors/cyber/core/collaboration; this
// file is the thin adapter that keeps the ioa package's own names (Record,
// Observer, the projection features) pointed at the engine types. It owns no
// protocol rules and no copied source: it only aliases the engine symbols, so
// there is exactly one definition of the wire format in this workspace.

import "github.com/chainreactors/cyber/core/collaboration"

const ProtocolVersion = collaboration.Version

// Event is one application event carried directly in IOA meta.
type Event = collaboration.Event

// The application events zrcin recognizes. Their definition is the engine
// protocol; these names exist for callers written before the engine package
// became the single source.
const (
	EventMessage          = collaboration.Message
	EventInboxRoute       = collaboration.InboxRoute
	EventSubagentDelegate = collaboration.SubagentDelegate
	EventSubagentReturn   = collaboration.SubagentReturn
	EventTaskResult       = collaboration.TaskResult
)

// Address identifies a task and/or a live session inside an IOA node.
type Address = collaboration.Address

// Agent describes a delegated agent.
type Agent = collaboration.Agent

// Envelope is the application record carried in IOA meta. Its Validate method
// is the engine's validation; there is no second rule set here.
type Envelope = collaboration.Envelope

// IsProtocolField reports whether a meta key belongs to the harness application
// protocol. Other keys are another application's data.
func IsProtocolField(key string) bool { return collaboration.IsField(key) }

// ParseEnvelope recognizes direct application metadata. A record without
// "event" is not harness work and returns (nil, nil); malformed protocol
// metadata returns an error so the observer can retain it as a rejected record
// instead of dropping it silently.
func ParseEnvelope(meta map[string]any) (*Envelope, error) { return collaboration.Parse(meta) }
