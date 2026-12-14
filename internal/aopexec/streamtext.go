package aopexec

// 4z: 产品自己的模型文本流（会话页指挥官对话的「思考中」）。内核的执行器把增量
// 事件就地折进最后一条消息；这里在请求要求时把增量原样发出去。

import (
	"time"

	pb "github.com/c1ayooo/4zrcin/internal/aop/pb"
	"github.com/c1ayooo/4zrcin/internal/executor"
)

// emitTextDelta forwards one streamed model delta as a journal event. The kind
// is the kernel's message_delta (a streamed token; readers already fold it),
// and the role says which stream it is: "assistant" for the text the model is
// writing, "reasoning" for its reasoning content. It reports whether anything
// was emitted: an empty or unknown delta is dropped.
func emitTextDelta(emit func(executor.Event), ev *pb.Event, delta *pb.MessageDelta) bool {
	out := executor.Event{
		ID: ev.GetId(), TurnID: ev.GetTurnId(), SessionID: ev.GetSessionId(),
		Kind: executor.KindMessageDelta, At: time.Now(),
	}
	switch value := delta.GetValue().(type) {
	case *pb.MessageDelta_Text:
		if value.Text == "" {
			return false
		}
		out.Role, out.Text = "assistant", value.Text
	case *pb.MessageDelta_Reasoning:
		if value.Reasoning == "" {
			return false
		}
		out.Role, out.Text = "reasoning", value.Reasoning
	default:
		return false
	}
	emit(out)
	return true
}
