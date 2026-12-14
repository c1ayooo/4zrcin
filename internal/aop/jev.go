package aop

// The JEV experience library (Claim 与 Reflex) lives on the node that runs the
// jev extension. The library query is a cyber.jev.ProtocolMessage on the same
// application stream as the guardrail calls: the Hub resolves the request's
// session to the node that owns it and forwards there, so the session id only
// routes — it does not scope the library to one session. The control plane
// reads the library read-only; publishing and compiling stay with the model
// through the node's own jev command.

import (
	"context"
	"fmt"

	jevpb "github.com/c1ayooo/4zrcin/internal/aop/jev"
)

// Library reads the node's current experience library through the session's
// node. The session must be open on that node — the node answers
// JEV_DENIED ("session is not open on this node") otherwise, and a node
// without the jev extension answers a namespace error; both surface as
// errors with the node's own code and text, never as an empty library.
func (c *Conn) Library(ctx context.Context, sessionID string) (*jevpb.GetLibraryResponse, error) {
	message := &jevpb.ProtocolMessage{Message: &jevpb.ProtocolMessage_Request{
		Request: &jevpb.GetLibraryRequest{SessionId: sessionID},
	}}
	env, err := c.callRequest(ctx, message)
	if err != nil {
		return nil, err
	}
	var reply jevpb.ProtocolMessage
	if err := decodeReply(env, &reply); err != nil {
		return nil, err
	}
	library := reply.GetLibrary()
	if library == nil {
		return nil, fmt.Errorf("aop: 意外的 jev 回复 %T", reply.Message)
	}
	return library, nil
}
