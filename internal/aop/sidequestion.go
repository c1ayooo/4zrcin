package aop

// 旁路提问命名空间的客户端：外壳把一个操作员问题连同此前问答转发给会话
// 所在节点，节点的会话接缝（agent/session/sidequestion.go）用只读快照回答。
// 与子会话运维（subagentops.go）同一形态：独立 AOP 命名空间、一次请求一次
// 回复，节点拒绝（会话不在该节点上、预算耗尽）经 decodeReply 变成错误。

import (
	"context"
	"fmt"

	"github.com/chainreactors/cyber/exts/4zsidequestion"
)

// SideQuestionExchange is one earlier question/answer pair replayed for
// continuity. The shell owns the history; the engine stores nothing.
type SideQuestionExchange struct {
	Question string
	Answer   string
}

// SideQuestionAnswer is the node's answer to one side question.
type SideQuestionAnswer struct {
	Text string
	// OmittedToolResults counts tool results the node's budget pass replaced
	// with placeholders, oldest first.
	OmittedToolResults int64
	InputTokens        uint64
	OutputTokens       uint64
	TotalTokens        uint64
}

// AskSideQuestion poses one question against the session's current context.
// It never touches the main turn: the node answers from a read-only snapshot
// without tools.
func (c *Conn) AskSideQuestion(ctx context.Context, sessionID, question string, history []SideQuestionExchange) (*SideQuestionAnswer, error) {
	ask := &sidequestion.AskRequest{SessionId: sessionID, Question: question}
	for _, exchange := range history {
		ask.History = append(ask.History, &sidequestion.Exchange{
			Question: exchange.Question, Answer: exchange.Answer,
		})
	}
	env, err := c.callRequest(ctx, &sidequestion.ProtocolMessage{
		Message: &sidequestion.ProtocolMessage_Ask{Ask: ask},
	})
	if err != nil {
		return nil, err
	}
	var reply sidequestion.ProtocolMessage
	if err := decodeReply(env, &reply); err != nil {
		return nil, err
	}
	answer := reply.GetAnswer()
	if answer == nil {
		return nil, fmt.Errorf("aop: 意外的旁路提问回复 %T", reply.Message)
	}
	return &SideQuestionAnswer{
		Text:               answer.GetText(),
		OmittedToolResults: answer.GetOmittedToolResults(),
		InputTokens:        answer.GetInputTokens(),
		OutputTokens:       answer.GetOutputTokens(),
		TotalTokens:        answer.GetTotalTokens(),
	}, nil
}
