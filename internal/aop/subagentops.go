package aop

// The subagent-ops namespace is how the control plane sees a session's live
// native subagents. It is a separate AOP namespace, not a core
// ProtocolMessage: the request and the reply are cyber.z4subagentops
// ProtocolMessage values carried by the same application stream, decoded by
// the reply's Any type_url (the guardrail namespace works the same way).
// The registry on the node only tracks live work — an ended instance leaves
// the list instead of lingering with a state — so this client is a read plus
// one bounded stop; it never spawns subagents itself.

import (
	"context"
	"fmt"
	"time"

	"github.com/chainreactors/cyber/exts/4zsubagentops"
)

// SubagentInstance is one live native subagent of a parent session.
// StartedAt is zero when the node did not report it.
type SubagentInstance struct {
	SessionID string
	Label     string
	Type      string
	Mode      string // sync | async | fork
	StartedAt time.Time
	Status    string
}

// Subagents lists the live subagent instances one parent session spawned.
// An empty list is the node's own answer: the session has no live subagents.
func (c *Conn) Subagents(ctx context.Context, parentSessionID string) ([]SubagentInstance, error) {
	message := &subagentops.ProtocolMessage{Message: &subagentops.ProtocolMessage_List{
		List: &subagentops.ListRequest{SessionId: parentSessionID},
	}}
	env, err := c.callRequest(ctx, message)
	if err != nil {
		return nil, err
	}
	var reply subagentops.ProtocolMessage
	if err := decodeReply(env, &reply); err != nil {
		return nil, err
	}
	result := reply.GetInstances()
	if result == nil {
		return nil, fmt.Errorf("aop: 意外的子会话回复 %T", reply.Message)
	}
	out := make([]SubagentInstance, 0, len(result.GetInstances()))
	for _, instance := range result.GetInstances() {
		item := SubagentInstance{
			SessionID: instance.GetSessionId(),
			Label:     instance.GetLabel(),
			Type:      instance.GetType(),
			Mode:      instance.GetMode(),
			Status:    instance.GetStatus(),
		}
		if ts := instance.GetStartedAt(); ts != nil {
			item.StartedAt = ts.AsTime()
		}
		out = append(out, item)
	}
	return out, nil
}

// StopSubagent cancels one live subagent instance by its own session id. The
// parent session scopes the request on the node (it routes to the right host).
// The node's refusal — instance already gone, wrong parent — comes back as the
// error, never as a silent success.
func (c *Conn) StopSubagent(ctx context.Context, parentSessionID, sessionID string) error {
	message := &subagentops.ProtocolMessage{Message: &subagentops.ProtocolMessage_Kill{
		Kill: &subagentops.KillRequest{ParentSessionId: parentSessionID, SessionId: sessionID},
	}}
	env, err := c.callRequest(ctx, message)
	if err != nil {
		return err
	}
	var reply subagentops.ProtocolMessage
	if err := decodeReply(env, &reply); err != nil {
		return err
	}
	if reply.GetKilled() == nil {
		return fmt.Errorf("aop: 意外的子会话回复 %T", reply.Message)
	}
	return nil
}
