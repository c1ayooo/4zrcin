package aop

import (
	"context"
	"fmt"

	pb "github.com/chainreactors/cyber/aop"
	"github.com/chainreactors/cyber/aop/payloads"
	rulesync "github.com/chainreactors/cyber/exts/4zrulesync"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
)

// The rules sync namespace is node-directed: the envelope carries no
// destination and the rules sync message has no node field, so the
// 4zrcin.RulesSync sidecar carries both. The node's reply is the native
// ProtocolMessage and rides back unchanged.
//
// 推送是字节级载荷：调用方自带超时，不沿用代理订阅的 30 秒。

// TransportError marks a rules sync call that failed before the peer answered:
// the stream could not be written, or it ended while the reply was awaited. A
// ProtocolError refusal is the peer's ANSWER and is not wrapped here.
type TransportError struct{ Err error }

func (e *TransportError) Error() string { return e.Err.Error() }
func (e *TransportError) Unwrap() error { return e.Err }

// SyncRules sends one node-directed rules sync request and returns the node's
// reply. A stream that failed before the peer answered comes back as
// *TransportError; a Hub refusal or a node-side error is an answer.
func (c *Conn) SyncRules(ctx context.Context, nodeID string, request *rulesync.ProtocolMessage) (*rulesync.ProtocolMessage, error) {
	if nodeID == "" {
		return nil, fmt.Errorf("aop: 节点定向规则同步必须带节点 id")
	}
	if request == nil || request.GetRequest() == nil {
		return nil, fmt.Errorf("aop: 规则同步请求为空")
	}
	inner, err := anypb.New(request)
	if err != nil {
		return nil, err
	}
	payload, err := payloads.RulesSyncPayload(payloads.RulesSync{Node: nodeID, Message: inner})
	if err != nil {
		return nil, err
	}
	env, err := c.rawPayloadCall(ctx, payload)
	if err != nil {
		// No envelope came back: the caller's own stream failed before the
		// peer could answer.
		return nil, &TransportError{Err: err}
	}
	var reply rulesync.ProtocolMessage
	if err := decodeReply(env, &reply); err != nil {
		return nil, err
	}
	if reply.GetReply() == nil {
		return nil, fmt.Errorf("aop: 意外的规则同步回复 %T", reply.Message)
	}
	return &reply, nil
}

// rawPayloadCall sends one request whose envelope payload is a ready-built
// Any — anypb.New would nest a second Any around it — and awaits the reply
// under a fresh envelope id.
func (c *Conn) rawPayloadCall(ctx context.Context, payload *anypb.Any) (*pb.Envelope, error) {
	id := newID()
	raw, err := proto.Marshal(&pb.Envelope{Id: id, Payload: payload})
	if err != nil {
		return nil, err
	}
	if err := c.sock.WriteBinary(raw); err != nil {
		return nil, err
	}
	return c.awaitReply(ctx, id)
}
