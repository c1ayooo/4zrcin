package aop

import (
	"context"
	"fmt"
	"strings"

	pb "github.com/c1ayooo/4zrcin/internal/aop/pb"
	"github.com/c1ayooo/4zrcin/internal/aop/types"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
)

// Command uses the harness's direct-command channel, not a model turn. Watch
// must already be active. A receipt only acknowledges dispatch; completion is
// the native message with its CommandDetail extension. The session is dedicated to
// one command at a time so an earlier command cannot be mistaken for this one.
func (c *Conn) Command(ctx context.Context, sessionID, line string) (string, error) {
	result, err := c.CommandResult(ctx, sessionID, line)
	if err != nil {
		return "", err
	}
	return commandResultText(result), nil
}

// CommandResult is Command's structured form. A rotating command reports its
// continuation in the result's SessionId, so callers that need the id read the
// field instead of flattening the console text.
func (c *Conn) CommandResult(ctx context.Context, sessionID, line string) (*types.CommandResult, error) {
	message := &types.CommandProtocolMessage{Message: &types.CommandProtocolMessage_Request{Request: &types.CommandRequest{SessionId: sessionID, Line: line}}}
	payload, err := anypb.New(message)
	if err != nil {
		return nil, err
	}
	id := newID()
	raw, err := proto.Marshal(&pb.Envelope{Id: id, Payload: payload})
	if err != nil {
		return nil, err
	}
	if err := c.sock.WriteBinary(raw); err != nil {
		return nil, err
	}
	for {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("命令结果未确认，不自动重发：%w", ctx.Err())
		case err := <-c.errs:
			return nil, err
		case env, ok := <-c.replies:
			if !ok {
				return nil, fmt.Errorf("宿主断开")
			}
			if env.ReplyTo != id {
				continue
			}
			var core pb.ProtocolMessage
			if env.Payload.UnmarshalTo(&core) == nil && core.GetProtocolError() != nil {
				return nil, fmt.Errorf("宿主拒绝命令：%s", core.GetProtocolError().GetMessage())
			}
			var response types.CommandProtocolMessage
			if env.Payload.UnmarshalTo(&response) != nil {
				return nil, fmt.Errorf("命令回执无法解析")
			}
			// The current harness answers a command with a CommandResult reply
			// (the receipt+event shape is kept for older hosts).
			if result := response.GetResult(); result != nil {
				return result, nil
			}
			if response.GetReceipt() == nil {
				return nil, fmt.Errorf("命令回执无法解析")
			}
		case ev, ok := <-c.events:
			if !ok {
				return nil, fmt.Errorf("命令事件流结束")
			}
			if ev.SessionId != sessionID {
				continue
			}

			if failure := ev.GetError(); failure != nil {
				return nil, fmt.Errorf("命令失败：%s", failure.Message)
			}
			matched := false
			for _, ext := range ev.Extensions {
				if ext.MessageName() != "cyber.agent.CommandDetail" {
					continue
				}
				commandLine, err := commandDetailLine(ext.Value)
				if err != nil {
					return nil, err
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
			// Older hosts have no structured result: keep the event text in a
			// result so callers see one shape. The continuation id is not
			// available on this path and stays empty.
			return &types.CommandResult{Command: line, Presentation: "plain", Content: []*pb.Content{{Value: &pb.Content_Text{Text: &pb.TextContent{Text: text.String()}}}}}, nil
		}
	}
}

// CommandDetail is a harness extension, not a second command protocol. Decode
// only its declared line field without importing unrelated provider schemas.
func commandDetailLine(raw []byte) (string, error) {
	for len(raw) > 0 {
		n, t, nbytes := protowire.ConsumeTag(raw)
		if nbytes < 0 {
			return "", protowire.ParseError(nbytes)
		}
		raw = raw[nbytes:]
		if n == 1 && t == protowire.BytesType {
			value, nbytes := protowire.ConsumeString(raw)
			if nbytes < 0 {
				return "", protowire.ParseError(nbytes)
			}
			return value, nil
		}
		nbytes = protowire.ConsumeFieldValue(n, t, raw)
		if nbytes < 0 {
			return "", protowire.ParseError(nbytes)
		}
		raw = raw[nbytes:]
	}
	return "", fmt.Errorf("命令详情缺少 line")
}

// commandResultText flattens a CommandResult's text parts.
func commandResultText(result *types.CommandResult) string {
	var b strings.Builder
	for _, part := range result.GetContent() {
		if part.GetText() != nil {
			b.WriteString(part.GetText().GetText())
		}
	}
	return b.String()
}
