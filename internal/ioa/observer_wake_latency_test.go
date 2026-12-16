package ioa

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// 失败场景（2026-12-15，操作员反馈）：会话页发出的消息要好几秒才出现在对话
// 里，指挥官的回应轮也迟迟不开始。两条链路共用同一个闸门：写入方落账后没人
// 告诉观察者，Run 只能等下一个 5 秒 tick 才观察到记录，之后才有控制台投影推
// 送和指挥官唤醒。
//
// 这里锁住写入方的契约：记录落账后 Poke 一次，观察在远小于一个 tick 的窗口
// 内发生；Poke 合并、幂等，没有新记录时不产生重复通知。
func TestRunNotifiesAJustWrittenRecordWhenTheWriterPokes(t *testing.T) {
	history := atomic.Value{}
	history.Store(`[]`)
	created := time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano)
	firstPoll := make(chan struct{})
	var once atomic.Bool
	srv := observerHistoryServer(t, func(w http.ResponseWriter, r *http.Request) {
		if once.CompareAndSwap(false, true) {
			close(firstPoll)
		}
		fmt.Fprint(w, history.Load().(string))
	})
	defer srv.Close()

	o, err := NewObserver(New(srv.URL, "", "local"), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	notified := make(chan Record, 4)
	o.OnRecord = func(rec Record) error {
		notified <- rec
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go o.Run(ctx, 5*time.Second, func(err error) { t.Errorf("observer error: %v", err) })

	// 等第一次空轮询完成：写入永远发生在观察者当前这轮读取之后，这正是
	// 控制台下发所处的位置——记录已落账，但观察者的游标还没碰到它。
	select {
	case <-firstPoll:
	case <-time.After(2 * time.Second):
		t.Fatal("observer never made its first poll")
	}
	injected := time.Now()
	history.Store(fmt.Sprintf(`[{"id":"m1","created_at":%q,"meta":{"version":1,"event":"message","id":"e1"}}]`, created))
	// 写入方的完整动作：落账成功后立即 Poke（hub.postMessage 的接线）。
	o.Poke()

	select {
	case rec := <-notified:
		if rec.Key() != "e1" {
			t.Fatalf("notified %s, want e1", rec.Key())
		}
		if latency := time.Since(injected); latency > 1200*time.Millisecond {
			t.Fatalf("poked record took %v to observe (production tick is 5s): the console message display and the commander wake both wait for the next poll", latency)
		}
	case <-time.After(1200 * time.Millisecond):
		t.Fatal("just-written record was not notified within 1.2s after the writer's poke")
	}

	// Poke 合并：连续多次只等来一次读取；没有新记录就没有第二条通知。
	o.Poke()
	o.Poke()
	select {
	case rec := <-notified:
		t.Fatalf("a poke without new records notified again: %s", rec.Key())
	case <-time.After(300 * time.Millisecond):
	}
}
