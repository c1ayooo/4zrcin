package api

// Reproduction tests for the run events stream (docs/04 M1).
//
// Failure being guarded against: the console used to poll the journal every
// 3s and lost the gap between polls on restart — a message that landed while
// the tab was reconnecting never rendered. The stream must replay everything
// after the resume cursor and deliver live appends without duplicates, so a
// dropped connection is invisible to the reader.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

func streamTestServer(t *testing.T) (*Server, *httptest.Server, string) {
	t.Helper()
	dataDir := t.TempDir()
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, dataDir, t.TempDir())
	mux := http.NewServeMux()
	s.Register(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return s, ts, dataDir
}

func openStreamTestRun(t *testing.T, s *Server) string {
	t.Helper()
	run, err := s.Store.AddRun(model.Run{Node: "local", Purpose: "", Status: model.RunRunning})
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(s.DataDir, "runs", run.ID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.openJournal(run.ID, logPath); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.closeJournal(run.ID) })
	return run.ID
}

// readFrame reads one SSE frame (id/event/data triple ended by a blank line).
func readFrame(t *testing.T, sc *bufio.Scanner) (id, event, data string) {
	t.Helper()
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "id: "):
			id = strings.TrimPrefix(line, "id: ")
		case strings.HasPrefix(line, "event: "):
			event = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data = strings.TrimPrefix(line, "data: ")
		case line == "" && event != "":
			return id, event, data
		}
	}
	t.Fatalf("stream ended while waiting for a frame")
	return "", "", ""
}

func appendStreamEvent(t *testing.T, s *Server, runID, kind, text string) {
	t.Helper()
	if err := s.appendEvent(runID, map[string]any{"kind": kind, "text": text}); err != nil {
		t.Fatalf("append %s event: %v", kind, err)
	}
}

func TestEventsStreamReplaysThenDeliversLive(t *testing.T) {
	s, ts, _ := streamTestServer(t)
	runID := openStreamTestRun(t, s)
	appendStreamEvent(t, s, runID, "input", "意图 A 任务书")
	appendStreamEvent(t, s, runID, "message", "第一句回复")

	req, _ := http.NewRequest("GET", ts.URL+"/api/runs/"+runID+"/events/stream", nil)
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}
	sc := bufio.NewScanner(resp.Body)

	id1, event1, data1 := readFrame(t, sc)
	if event1 != "append" || id1 != "1" {
		t.Fatalf("first frame = (%s,%s), want (1,append)", id1, event1)
	}
	if !strings.Contains(data1, `"kind":"input"`) {
		t.Fatalf("first frame data = %s", data1)
	}
	id2, _, data2 := readFrame(t, sc)
	if id2 != "2" || !strings.Contains(data2, `"message"`) {
		t.Fatalf("second frame = (%s,%s)", id2, data2)
	}

	// A live append must reach the open stream without any polling.
	go func() {
		time.Sleep(50 * time.Millisecond)
		appendStreamEvent(t, s, runID, "message_delta", "继续")
	}()
	id3, event3, data3 := readFrame(t, sc)
	if id3 != "3" || event3 != "append" || !strings.Contains(data3, "message_delta") {
		t.Fatalf("live frame = (%s,%s,%s)", id3, event3, data3)
	}
}

func TestEventsStreamResumesAfterLastEventIDWithoutLossOrRepeat(t *testing.T) {
	s, ts, _ := streamTestServer(t)
	runID := openStreamTestRun(t, s)
	for i := 0; i < 3; i++ {
		appendStreamEvent(t, s, runID, "message", fmt.Sprintf("第 %d 段", i+1))
	}

	req, _ := http.NewRequest("GET", ts.URL+"/api/runs/"+runID+"/events/stream", nil)
	req.Header.Set("Last-Event-ID", "2")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)

	// The cursor replays from line 3: lines 1-2 are neither resent nor lost.
	for want := 3; want <= 3; want++ {
		id, _, data := readFrame(t, sc)
		if id != fmt.Sprint(want) {
			t.Fatalf("resume frame id = %s, want %d (no loss, no repeat)", id, want)
		}
		var probe struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(data), &probe); err != nil || probe.Text != "第 3 段" {
			t.Fatalf("resume frame data = %s (err=%v)", data, err)
		}
	}
}
