package aopexec

// 4z: 模型文本流（streamtext.go）。

import (
	"context"
	"path/filepath"
	"testing"

	pb "github.com/c1ayooo/4zrcin/internal/aop/pb"
	"github.com/c1ayooo/4zrcin/internal/executor"
)

// 2026-12-14，操作员要求会话页的指挥官对话实时滚动模型文本。引擎本来就在流式
// 输出增量，控制面却把它就地折进最后一条消息、不进日志：对话只能等一轮结束。
// 这里锁住：请求要了才转发（别的运行不为此多写日志行），推理内容与正文分两个
// role，空的增量不发出，转发的增量计入结果的事件数。
func TestStreamTextForwardsDeltasOnlyWhenAsked(t *testing.T) {
	run := func(streamText bool) ([]executor.Event, executor.Result) {
		t.Helper()
		work := t.TempDir()
		h := &fakeHost{sessions: map[string]bool{}, hostDir: filepath.Dir(work), streamed: []*pb.MessageDelta{
			{Value: &pb.MessageDelta_Reasoning{Reasoning: "先看账本"}},
			{Value: &pb.MessageDelta_Text{Text: ""}},
			{Value: &pb.MessageDelta_Text{Text: "准备派发"}},
		}}
		ex, done := newFake(t, h)
		defer done()
		var events []executor.Event
		res, err := ex.Run(context.Background(), executor.Request{
			IntentID: "i1", Prompt: "p", WorkDir: work, StreamText: streamText,
		}, func(ev executor.Event) { events = append(events, ev) })
		if err != nil {
			t.Fatal(err)
		}
		return events, res
	}

	events, res := run(true)
	var pairs [][2]string
	for _, ev := range events {
		if ev.Kind == executor.KindMessageDelta {
			pairs = append(pairs, [2]string{ev.Role, ev.Text})
		}
	}
	// The host script already streams "KX-" and "8842" before its final
	// message; those used to be folded away too.
	want := [][2]string{{"reasoning", "先看账本"}, {"assistant", "准备派发"}, {"assistant", "KX-"}, {"assistant", "8842"}}
	if len(pairs) != len(want) {
		t.Fatalf("forwarded deltas = %v, want %v", pairs, want)
	}
	for i := range want {
		if pairs[i] != want[i] {
			t.Fatalf("delta %d = %v, want %v", i, pairs[i], want[i])
		}
	}
	for _, ev := range events {
		if ev.Kind != executor.KindMessageDelta {
			continue
		}
		if ev.SessionID == "" || ev.TurnID == "" {
			t.Fatalf("delta lost its native session identity: %+v", ev)
		}
	}
	if len(events) != res.Events {
		t.Fatalf("emitted %d events, result says %d", len(events), res.Events)
	}

	// Not asked for: nothing is forwarded and the run reads exactly as before.
	plain, _ := run(false)
	for _, ev := range plain {
		if ev.Kind == executor.KindMessageDelta {
			t.Fatalf("a run that did not ask for text still got a delta: %+v", ev)
		}
	}
}

func TestEmitTextDeltaDropsUnknownPayloads(t *testing.T) {
	var got []executor.Event
	emit := func(ev executor.Event) { got = append(got, ev) }
	emitTextDelta(emit, &pb.Event{Id: "e1"}, &pb.MessageDelta{})
	emitTextDelta(emit, &pb.Event{Id: "e1"}, &pb.MessageDelta{Value: &pb.MessageDelta_Reasoning{Reasoning: ""}})
	if len(got) != 0 {
		t.Fatalf("empty or unknown deltas were emitted: %+v", got)
	}
}
