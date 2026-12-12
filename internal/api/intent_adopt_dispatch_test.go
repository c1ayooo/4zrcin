package api

// Reproduction tests for "confirm dispatches" (docs/04 §3).
//
// Failure being guarded against, seen on the bench: adopting a suggestion only
// queued it. Nothing woke the commander, so a confirmed suggestion waited for
// the 30 s watchdog and then for a commander round (30 s to 2 min) before it
// ran (measured: registered 12:59:28, started 13:01:08); and a commander round
// spent 0.5–2M tokens re-deciding what the operator had just decided. The
// operator's confirm is the operator's explicit dispatch decision — the same
// act as pressing run — so it dispatches, and only a refusal (no slot, project
// paused) leaves the intent queued, where the scheduler runs it as soon as a
// slot opens.

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// holdExec keeps every run open until its context ends, so slots stay taken.
type holdExec struct {
	nodeExec
	started chan string
}

func (e holdExec) Run(ctx context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	e.started <- req.IntentID
	<-ctx.Done()
	return executor.Result{ExitCode: -1}, ctx.Err()
}

func adoptForDispatch(t *testing.T, s *Server, id string) (dispatched bool, runID, reason string) {
	t.Helper()
	w := call(t, s, "POST", "/api/intents/"+id+"/adopt", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("adopt status = %d: %s", w.Code, w.Body.String())
	}
	var out struct {
		Dispatched bool   `json:"dispatched"`
		RunID      string `json:"run_id"`
		Reason     string `json:"reason"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Dispatched, out.RunID, out.Reason
}

func TestAdoptDispatchesTheConfirmedSuggestionAtOnce(t *testing.T) {
	// 边界：有空位时确认即起跑，不经指挥官轮次。
	s, p := newBindingServer(t)
	s.Exec = nodeExec{}
	draft, err := p.Store.CreateIntent(model.Intent{Title: "确认即跑", Status: model.StatusDraft})
	if err != nil {
		t.Fatal(err)
	}
	dispatched, runID, reason := adoptForDispatch(t, s, draft.ID)
	if !dispatched || runID == "" || reason != "" {
		t.Fatalf("adopt: dispatched=%v run=%q reason=%q; a confirmed suggestion with a free slot must start now", dispatched, runID, reason)
	}
	in, _ := p.Store.GetIntent(draft.ID)
	if in.Status != model.StatusPending && in.RunID != runID {
		t.Fatalf("intent = %s run=%q; the run must belong to the confirmed intent", in.Status, in.RunID)
	}
	waitRun(t, p, runID)
}

func TestAdoptQueuesWhenNoSlotAndTheSchedulerRunsItWhenOneOpens(t *testing.T) {
	// 边界：并发已满时确认仍然成立——意图入待派发、原因如实返回；有空位
	// 时调度器自己把它起起来，不再等人。
	s, p := newBindingServer(t)
	s.MaxRuns = 1
	started := make(chan string, 4)
	s.Exec = holdExec{nodeExec{}, started}
	occupant, err := p.Store.CreateIntent(model.Intent{Title: "占着槽", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	occupantRun, err := s.StartRun(occupant.ID)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	draft, err := p.Store.CreateIntent(model.Intent{Title: "排队的那条", Status: model.StatusDraft})
	if err != nil {
		t.Fatal(err)
	}
	dispatched, runID, reason := adoptForDispatch(t, s, draft.ID)
	if dispatched || runID != "" || reason == "" {
		t.Fatalf("adopt at the cap: dispatched=%v run=%q reason=%q; it must queue and say why", dispatched, runID, reason)
	}
	in, _ := p.Store.GetIntent(draft.ID)
	if in.Status != model.StatusPending || in.AdoptedBy == "" {
		t.Fatalf("queued intent = %+v; the confirm is recorded and the intent waits", in)
	}

	// The slot frees: the scheduler runs the confirmed intent on its own.
	if err := s.CancelRun(occupantRun); err != nil {
		t.Fatal(err)
	}
	// Settlement is what frees the slot, and settlement is what calls pump.
	waitRun(t, p, occupantRun)
	s.pump()
	// StartRun 同步记账，但 run 本身在 goroutine 里起来（执行器先发 started
	// 再等取消）。这里断言的是「调度器会起它」，不是「同一刻已发出」：负载高
	// 的 runner 上 goroutine 还没被调度到就会误判，所以给启动留一个窗口。
	select {
	case id := <-started:
		if id != draft.ID {
			t.Fatalf("scheduler started %s, want the confirmed %s", id, draft.ID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a slot opened and the confirmed intent was not started")
	}
}

func TestSchedulerLeavesAnUnconfirmedPendingIntentAlone(t *testing.T) {
	// 边界：确认即派发只属于操作员确认过的意图。普通待派发意图不会因为
	// 空槽被调度器自动起跑；执行者的受限自行派发是单条显式调用，没有排队
	// 轮询（见 agent_dispatch_test.go）。
	s, p := newBindingServer(t)
	started := make(chan string, 4)
	s.Exec = holdExec{nodeExec{}, started}
	plain, err := p.Store.CreateIntent(model.Intent{Title: "自己登记的", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	s.pump()
	select {
	case id := <-started:
		t.Fatalf("scheduler started %s; a registered intent is not authorized by registration", id)
	default:
	}
	in, _ := p.Store.GetIntent(plain.ID)
	if in.Status != model.StatusPending || strings.TrimSpace(in.AdoptedBy) != "" {
		t.Fatalf("intent = %+v; it must still be an untouched pending row", in)
	}
}
