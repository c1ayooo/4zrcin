package aop

import (
	"context"
	"fmt"
	"strings"

	pb "github.com/chainreactors/cyber/aop"
	command "github.com/chainreactors/cyber/core/types"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
)

// Command uses the harness's direct-command channel, not a model turn. Watch
// must already be active. A receipt only acknowledges dispatch; completion is
// the native message with its CommandDetail extension. The session is dedicated to
// one command at a time so an earlier command cannot be mistaken for this one.
func (c *Conn) Command(ctx context.Context, sessionID, line string) (string, error) {
	return c.CommandCollect(ctx, sessionID, line, nil)
}

// CommandCollect is Command with an observer for the target session's events
// that arrive while the command runs — a landed compaction announces its token
// accounting on a status event, and the caller wants it from the protocol, not
// parsed out of the result prose.
func (c *Conn) CommandCollect(ctx context.Context, sessionID, line string, observe func(*pb.Event)) (string, error) {
	message := &command.CommandProtocolMessage{Message: &command.CommandProtocolMessage_Request{Request: &command.CommandRequest{SessionId: sessionID, Line: line}}}
	payload, err := anypb.New(message)
	if err != nil {
		return "", err
	}
	id := newID()
	raw, err := proto.Marshal(&pb.Envelope{Id: id, Payload: payload})
	if err != nil {
		return "", err
	}
	if err := c.sock.WriteBinary(raw); err != nil {
		return "", err
	}
	for {
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("命令结果未确认，不自动重发：%w", ctx.Err())
		case err := <-c.errs:
			return "", err
		case env, ok := <-c.replies:
			if !ok {
				return "", fmt.Errorf("宿主断开")
			}
			if env.ReplyTo != id {
				continue
			}
			var core pb.ProtocolMessage
			if env.Payload.UnmarshalTo(&core) == nil && core.GetProtocolError() != nil {
				return "", fmt.Errorf("宿主拒绝命令：%s", core.GetProtocolError().GetMessage())
			}
			var response command.CommandProtocolMessage
			if env.Payload.UnmarshalTo(&response) != nil || response.GetReceipt() == nil {
				return "", fmt.Errorf("命令回执无法解析")
			}
		case ev, ok := <-c.events:
			if !ok {
				return "", fmt.Errorf("命令事件流结束")
			}
			if ev.SessionId != sessionID {
				continue
			}
			if observe != nil {
				observe(ev)
			}
			if failure := ev.GetError(); failure != nil {
				return "", fmt.Errorf("命令失败：%s", failure.Message)
			}
			matched := false
			for _, ext := range ev.Extensions {
				if ext.MessageName() != "cyber.agent.CommandDetail" {
					continue
				}
				commandLine, err := commandDetailLine(ext.Value)
				if err != nil {
					return "", err
				}
				matched = commandLine == line
			}
			if !matched || ev.GetMessage() == nil {
				continue
			}
			var text strings.Builder
			for _, part := range ev.GetMessage().Content {
				if part.GetText() != nil {
					text.WriteString(part.GetText().Text)
				}
			}
			return text.String(), nil
		}
	}
}

// CommandDetail is a harness extension, not a second command protocol. Decode
// it with the engine's generated type; the declared line field is field 1.
func commandDetailLine(raw []byte) (string, error) {
	var msg command.CommandDetail
	if err := proto.Unmarshal(raw, &msg); err != nil {
		return "", err
	}
	if msg.GetLine() == "" {
		return "", fmt.Errorf("命令详情缺少 line")
	}
	return msg.GetLine(), nil
}
