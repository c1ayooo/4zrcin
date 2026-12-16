package main

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/api"
	"github.com/c1ayooo/4zrcin/internal/project"
)

// 4z（2026-12-16）：指挥官轮次开始的推送。
//
// 失败场景：操作员在会话页发消息后，前端要等下一次 5 秒 runs 轮询才看到
// 「思考中」这一轮并连上它的事件流；轮次本身 50–350 秒，错过开始帧的等待
// 全是死等。run 行在 StartCommander 里、模型调用之前落账，落账即广播，会话
// 页的事件流推一帧 commander_round（run id + purpose），前端立即重读 runs。
//
// 边界：监听方（这里是信号）不能拖慢轮次——notify 不阻塞；一帧坏数据或没有
// 监听者也不能让轮次失败。
func TestStartCommanderNotifiesTheRoundStart(t *testing.T) {
	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("roundframe", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	srv := api.New(p.Store, deleteStubExec{}, p.Dir, p.CaseDir)
	srv.Project = p

	started := make(chan commanderRoundFrame, 4)
	srv.CommanderRoundStarted = func(runID, purpose string) {
		started <- commanderRoundFrame{RunID: runID, Purpose: purpose}
	}
	res, _, err := srv.StartCommander(context.Background(), "## 本轮\n\n## board\n{}\n", false)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case frame := <-started:
		if frame.RunID == "" || frame.RunID != res.LedgerRunID {
			t.Fatalf("round start carried run %q, want the ledger run %q", frame.RunID, res.LedgerRunID)
		}
		if frame.Purpose != "commander" {
			t.Fatalf("round start carried purpose %q, want commander", frame.Purpose)
		}
	case <-time.After(time.Second):
		t.Fatal("a commander round started without notifying CommanderRoundStarted")
	}
}

// 会话页的事件流把广播变成一帧 commander_round；没有监听者时 notify 立即返回。
func TestProjectIOAStreamPushesACommanderRoundFrame(t *testing.T) {
	h, k, _, _ := bounceFixture(t, nil)

	// 没有订阅者也不能阻塞轮次：notify 直接返回。
	done := make(chan struct{})
	go func() {
		h.roundStarted.notify(commanderRoundFrame{RunID: "run_nobody", Purpose: "commander"})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("notify blocked with no subscribers")
	}

	// 一个读端：先收到快照（或投影错误）帧，广播后一秒内收到 commander_round。
	stream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.serveProjectIOAStream(w, r, k)
	}))
	defer stream.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, stream.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	frames := make(chan []string, 4)
	go func() {
		scanner := bufio.NewScanner(resp.Body)
		var frame []string
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "event: ") || strings.HasPrefix(line, "data: ") {
				frame = append(frame, line)
				if len(frame) == 2 {
					frames <- frame
					frame = nil
				}
			}
		}
	}()

	h.roundStarted.notify(commanderRoundFrame{RunID: "run_live", Purpose: "commander"})
	deadline := time.After(2 * time.Second)
	for {
		select {
		case frame := <-frames:
			if frame[0] != "event: commander_round" {
				continue
			}
			if !strings.Contains(frame[1], `"run_id":"run_live"`) || !strings.Contains(frame[1], `"purpose":"commander"`) {
				t.Fatalf("commander_round data = %s, want run_id and purpose", frame[1])
			}
			return
		case <-deadline:
			t.Fatal("the stream never pushed a commander_round frame after the broadcast")
		}
	}
}
