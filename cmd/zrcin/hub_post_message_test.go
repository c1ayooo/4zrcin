package main

// Send-time IOA writes resolve the recipient here, not in the producer: a live
// run gets its session (the harness delivers into it), and a participant without
// one gets the stable sentinel plus its task id (the record stays in IOA for the
// projection and the next prompt). The record carries the sender attribution and
// the caller's stable event id.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings" // 4z: 测试断言用
	"sync"    // 4z: 测试并发保护
	"testing"
	"time" // 4z: 测延迟窗口

	"github.com/c1ayooo/4zrcin/internal/api"
	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/ioa"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/node"
	"github.com/c1ayooo/4zrcin/internal/project"
)

func TestPostMessageResolvesLiveSessionOrSentinel(t *testing.T) {
	var bodies []map[string]any
	ioaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ioa/spaces":
			_, _ = w.Write([]byte(`[{"id":"sp","name":"default"}]`))
		case "/ioa/nodes":
			_, _ = w.Write([]byte(`[{"id":"web-id","name":"cyber.web"},{"id":"agent-id","name":"local"}]`))
		case "/ioa/spaces/sp/messages":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode: %v", err)
			}
			bodies = append(bodies, body)
			_, _ = w.Write([]byte(fmt.Sprintf(`{"id":"msg-%d"}`, len(bodies))))
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer ioaSrv.Close()

	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("project", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	srv := api.New(p.Store, nil, root, p.CaseDir)
	reg, err := node.New([]node.Spec{{ID: "local", AOP: ioaSrv.URL, Token: "tok"}}, "local")
	if err != nil {
		t.Fatal(err)
	}
	h := &hub{cfg: hubConfig{Nodes: reg}, ioaClients: map[string]*ioa.Client{}}
	k := &kit{proj: p, srv: srv}

	// Commander without a live round: the sentinel keeps the record in IOA.
	if _, err := h.postMessage(context.Background(), k, api.PostMessageRequest{
		ToParticipantID: collab.CommanderID, From: collab.OperatorID,
		Kind: "operator_request_resolved", EventID: "evt-notice", Text: "通知",
	}); err != nil {
		t.Fatal(err)
	}
	notice := bodies[0]
	noticeMeta, _ := notice["meta"].(map[string]any)
	noticeTarget, _ := noticeMeta["target"].(map[string]any)
	if noticeTarget["session_id"] != commanderSentinel(p.ID) {
		t.Fatalf("commander address = %v", noticeTarget)
	}
	noticeContent, _ := notice["content"].(map[string]any)
	if noticeContent["zrcin_from"] != collab.OperatorID || noticeContent["kind"] != "operator_request_resolved" {
		t.Fatalf("notice content = %v", noticeContent)
	}
	if noticeMeta["id"] != "evt-notice" {
		t.Fatalf("notice envelope = %v", noticeMeta)
	}
	if source, _ := noticeMeta["source"].(map[string]any); source["session_id"] != operatorSentinel(p.ID) {
		t.Fatalf("notice source = %v, want the operator sentinel", noticeMeta["source"])
	}

	in, err := p.Store.CreateIntent(model.Intent{Title: "意图"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.postMessage(context.Background(), k, api.PostMessageRequest{
		ToParticipantID: collab.ParticipantID(in.ID), From: collab.CommanderID,
		Kind: "say", EventID: "evt-offline", Text: "离线指令",
	}); err != nil {
		t.Fatal(err)
	}
	offline := bodies[1]
	offlineMeta, _ := offline["meta"].(map[string]any)
	offlineTarget, _ := offlineMeta["target"].(map[string]any)
	if offlineTarget["session_id"] != "zrcin:intent:"+in.ID || offlineTarget["task_id"] != in.ID {
		t.Fatalf("offline intent address = %v", offlineTarget)
	}
	if _, ok := offlineMeta["interrupt"]; ok {
		t.Fatalf("a non-interrupting message gained the interrupt flag: %v", offlineMeta)
	}
	if source, _ := offlineMeta["source"].(map[string]any); source["session_id"] != commanderSentinel(p.ID) {
		t.Fatalf("offline source = %v, want the commander sentinel", offlineMeta["source"])
	}

	// A live intent: the record goes to its session so the harness delivers it
	// into the running turn.
	writeSessionMarker(t, p.CaseDir, in.ID, "sess-live")
	run, err := p.Store.AddRun(model.Run{IntentID: in.ID, Node: "local", SessionID: "sess-live"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateRun(run.ID, func(r *model.Run) { r.Status = model.RunRunning }); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusRunning
		i.RunID = run.ID
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.postMessage(context.Background(), k, api.PostMessageRequest{
		ToParticipantID: collab.ParticipantID(in.ID), From: collab.CommanderID,
		Kind: "say", EventID: "evt-live", Text: "在线指令",
	}); err != nil {
		t.Fatal(err)
	}
	liveMeta, _ := bodies[2]["meta"].(map[string]any)
	liveTarget, _ := liveMeta["target"].(map[string]any)
	if liveTarget["session_id"] != "sess-live" {
		t.Fatalf("live intent address = %v", liveTarget)
	}
	if source, _ := liveMeta["source"].(map[string]any); source["session_id"] != commanderSentinel(p.ID) {
		t.Fatalf("live source = %v, want the commander sentinel", liveMeta["source"])
	}
}

// 4z: 失败场景（2026-12-15，操作员反馈）：下发成功后消息要几秒才出现在对话里、
// 指挥官迟迟不醒——写 IOA 成功后没人唤醒观察者，记录要等下一个 5 秒 tick。
// 这里锁住接线：postMessage 写成功必须立即 Poke 本机观察者，通知在一个
// tick 之内发生。
func TestPostMessagePokesTheObserverSoTheRecordIsSeenNow(t *testing.T) {
	var mu sync.Mutex
	var history []string
	seq := 0
	ioaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/ioa/spaces/sp/messages":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode: %v", err)
				return
			}
			mu.Lock()
			seq++
			n := seq
			created := time.Now().Add(time.Second).UTC().Format(time.RFC3339Nano)
			row, _ := json.Marshal(map[string]any{"id": fmt.Sprintf("msg-%d", n), "created_at": created, "meta": body["meta"]})
			history = append(history, string(row))
			mu.Unlock()
			_, _ = w.Write([]byte(fmt.Sprintf(`{"id":"msg-%d"}`, n)))
		case r.URL.Path == "/ioa/spaces":
			_, _ = w.Write([]byte(`[{"id":"sp","name":"default"}]`))
		case r.URL.Path == "/ioa/nodes":
			_, _ = w.Write([]byte(`[{"id":"web-id","name":"cyber.web"},{"id":"agent-id","name":"local"}]`))
		case r.URL.Path == "/ioa/spaces/sp/messages":
			mu.Lock()
			rows := strings.Join(history, ",")
			mu.Unlock()
			_, _ = w.Write([]byte("[" + rows + "]"))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer ioaSrv.Close()

	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("project", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	srv := api.New(p.Store, nil, root, p.CaseDir)
	reg, err := node.New([]node.Spec{{ID: "local", AOP: ioaSrv.URL, Token: "tok"}}, "local")
	if err != nil {
		t.Fatal(err)
	}
	obs, err := ioa.NewObserver(ioa.New(ioaSrv.URL, "tok", ""), filepath.Join(root, "ioa"))
	if err != nil {
		t.Fatal(err)
	}
	notified := make(chan struct{}, 1)
	obs.OnRecord = func(ioa.Record) error { notified <- struct{}{}; return nil }
	h := &hub{cfg: hubConfig{Nodes: reg, IOA: obs}, ioaClients: map[string]*ioa.Client{}}
	k := &kit{proj: p, srv: srv}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go obs.Run(ctx, 5*time.Second, func(err error) { t.Errorf("observer error: %v", err) })

	sent := time.Now()
	if _, err := h.postMessage(ctx, k, api.PostMessageRequest{
		ToParticipantID: collab.OperatorID, From: collab.OperatorID,
		Kind: "say", EventID: "evt-poke", Text: "接线核对",
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-notified:
		if latency := time.Since(sent); latency > 1200*time.Millisecond {
			t.Fatalf("record observed %v after the send (tick is 5s): the poke did not reach the observer in time", latency)
		}
	case <-time.After(1200 * time.Millisecond):
		t.Fatal("postMessage did not wake the observer: the record waits for the next 5s tick")
	}
}
