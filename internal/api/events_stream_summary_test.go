package api

// Reproduction tests for ?mode=summary on the run events stream.
//
// Failure being guarded against: a decision round streams 2182 message_delta
// lines for one turn; the console process view re-renders on every frame and
// the operator waits minutes for a reply buried in token noise. The summary
// mode must fold consecutive deltas into one line per turn, pair tool calls
// with their results into one summary, keep every frame id a monotonic
// Last-Event-ID cursor (reconnect replays nothing lost, nothing repeated),
// and still leave the verbatim lines reachable by position.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// appendFoldLine appends one map-shaped journal line and returns its 1-based
// position (the append counter: the journal writer is the only appender here).
func appendFoldLine(t *testing.T, s *Server, runID string, line map[string]any) int {
	t.Helper()
	if err := s.appendEvent(runID, line); err != nil {
		t.Fatalf("append line: %v", err)
	}
	return 0 // position tracked by the caller's counter
}

func settleRun(t *testing.T, s *Server, runID string) {
	t.Helper()
	if _, err := s.Store.UpdateRun(runID, func(r *model.Run) { r.Status = model.RunDone }); err != nil {
		t.Fatal(err)
	}
}

type foldFrame struct {
	id    string
	data  map[string]any
	event string
}

func readFoldFrame(t *testing.T, sc *bufio.Scanner) foldFrame {
	t.Helper()
	id, event, data := readFrame(t, sc)
	if event == "close" {
		return foldFrame{id: id, event: event}
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(data), &decoded); err != nil {
		t.Fatalf("frame %s (id %s) is not JSON: %v", data, id, err)
	}
	return foldFrame{id: id, data: decoded, event: event}
}

// scriptSmallJournal writes the scripted journal of TestEventsStreamSummaryFolds:
// positions and expected folds are asserted by hand there.
func scriptSmallJournal(t *testing.T, s *Server, runID string) {
	t.Helper()
	lines := []map[string]any{
		{"kind": "input", "text": "任务书"},
		{"kind": "message_delta", "role": "assistant", "turn_id": "t1", "text": "a"},
		{"kind": "message_delta", "role": "assistant", "turn_id": "t1", "text": "b"},
		{"kind": "message_delta", "role": "assistant", "turn_id": "t1", "text": "c"},
		{"kind": "message_delta", "role": "assistant", "turn_id": "t1", "text": "d"},
		{"kind": "usage", "tokens": 10},
		{"kind": "tool_call", "tool": "shell", "call_id": "c1",
			"raw": json.RawMessage(`{"tool_call":{"id":"c1","name":"shell","arguments":"grep -ri secret\nsecond line"}}`)},
		{"kind": "message_delta", "role": "reasoning", "turn_id": "t2", "text": "r1"},
		{"kind": "tool_result", "tool": "shell", "call_id": "c1", "duration_ms": 120, "ok": true},
		{"kind": "message_delta", "role": "assistant", "turn_id": "t3", "text": "x"},
		{"kind": "message_delta", "role": "assistant", "turn_id": "t3", "text": "y"},
	}
	for _, line := range lines {
		appendFoldLine(t, s, runID, line)
	}
}

func streamSummary(t *testing.T, ts *httptest.Server, runID, lastEventID string) *bufio.Scanner {
	t.Helper()
	req, _ := http.NewRequest("GET", ts.URL+"/api/runs/"+runID+"/events/stream?mode=summary", nil)
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return bufio.NewScanner(resp.Body)
}

func TestEventsStreamSummaryFoldsTurnsToolsAndDropsUsage(t *testing.T) {
	s, ts, _ := streamTestServer(t)
	runID := openStreamTestRun(t, s)
	scriptSmallJournal(t, s, runID)
	settleRun(t, s, runID)

	sc := streamSummary(t, ts, runID, "")

	want := []struct {
		id   string
		kind string
		text string
		role string
	}{
		{"1", "input", "", ""},
		// Lines 2-5 are one turn's deltas: folded to the last delta's line, full text merged.
		{"5", "message_delta", "abcd", "assistant"},
		// The tool_call (7) emits its own pending summary the moment it opens:
		// a long-running tool must read 进行中, not 等模型.
		{"7", "tool_summary", "", ""},
		// The usage line (6) is dropped; the reasoning delta (8) starts its own fold
		// because its role differs, flushed when the tool result (9) arrives.
		{"8", "message_delta", "r1", "reasoning"},
		// The result (9) re-frames the same call with duration and outcome; the
		// consumer replaces the pending frame by call_id.
		{"9", "tool_summary", "", ""},
		// Third turn (10-11) folds at its last delta.
		{"11", "message_delta", "xy", "assistant"},
	}
	for _, w := range want {
		f := readFoldFrame(t, sc)
		if f.id != w.id || f.data["kind"] != w.kind {
			t.Fatalf("frame = (id %s, kind %v), want (%s, %s) — fold order and ids must match the journal", f.id, f.data["kind"], w.id, w.kind)
		}
		if w.text != "" && f.data["text"] != w.text {
			t.Fatalf("turn fold id %s text = %v, want %q (全文合并)", f.id, f.data["text"], w.text)
		}
		if w.role != "" && f.data["role"] != w.role {
			t.Fatalf("turn fold id %s role = %v, want %s", f.id, f.data["role"], w.role)
		}
		if w.kind == "tool_summary" {
			if f.data["arguments"] != "grep -ri secret" {
				t.Fatalf("arguments = %v, want first line only", f.data["arguments"])
			}
			if f.data["call_line"] != float64(7) {
				t.Fatalf("call_line = %v, want 7", f.data["call_line"])
			}
			if f.id == "7" {
				// pending 帧：没有 ok，也没有 result_missing——前端据此读「进行中」。
				if _, has := f.data["ok"]; has {
					t.Fatalf("pending summary carries ok: %v", f.data)
				}
				if _, has := f.data["result_missing"]; has {
					t.Fatalf("pending summary carries result_missing: %v", f.data)
				}
				continue
			}
			if f.data["duration_ms"] != float64(120) || f.data["ok"] != true {
				t.Fatalf("duration/ok = %v/%v, want 120/true", f.data["duration_ms"], f.data["ok"])
			}
		}
	}
	// The settled stream ends with the close frame right after the last fold.
	if f := readFoldFrame(t, sc); f.event != "close" {
		t.Fatalf("frame after last fold = (id %s, event %s), want close", f.id, f.event)
	}
}

func TestEventsStreamSummaryFolds2256LineJournal(t *testing.T) {
	s, ts, _ := streamTestServer(t)
	runID := openStreamTestRun(t, s)
	// 2256 lines: 53 leading statuses + 12 turns totalling 2182 deltas + 12
	// turn-ending statuses + 3 call/result pairs + 3 usage lines.
	for i := 0; i < 53; i++ {
		appendFoldLine(t, s, runID, map[string]any{"kind": "status", "text": fmt.Sprintf("s%d", i)})
	}
	deltas := 0
	for turn := 0; turn < 12; turn++ {
		n := 181
		if turn < 10 {
			n = 182 // 10*182 + 2*181 = 2182
		}
		for i := 0; i < n; i++ {
			deltas++
			appendFoldLine(t, s, runID, map[string]any{
				"kind": "message_delta", "role": "assistant",
				"turn_id": fmt.Sprintf("t%d", turn), "text": "字",
			})
		}
		appendFoldLine(t, s, runID, map[string]any{"kind": "status", "text": "turn end"})
	}
	for i := 0; i < 3; i++ {
		appendFoldLine(t, s, runID, map[string]any{"kind": "tool_call", "tool": "shell", "call_id": fmt.Sprintf("c%d", i),
			"raw": json.RawMessage(`{"tool_call":{"id":"x","name":"shell","arguments":"cmd"}}`)})
		appendFoldLine(t, s, runID, map[string]any{"kind": "tool_result", "tool": "shell", "call_id": fmt.Sprintf("c%d", i), "duration_ms": 5, "ok": true})
	}
	for i := 0; i < 3; i++ {
		appendFoldLine(t, s, runID, map[string]any{"kind": "usage", "tokens": i})
	}
	if deltas != 2182 {
		t.Fatalf("script wrote %d deltas, want 2182", deltas)
	}
	settleRun(t, s, runID)

	sc := streamSummary(t, ts, runID, "")
	prev := 0
	frames := 0
	for {
		f := readFoldFrame(t, sc)
		if f.event == "close" {
			break
		}
		id := 0
		if _, err := fmt.Sscanf(f.id, "%d", &id); err != nil {
			t.Fatalf("frame id %q is not a number", f.id)
		}
		if id <= prev {
			t.Fatalf("frame id %d after %d is not increasing — Last-Event-ID 续传会重复", id, prev)
		}
		prev = id
		frames++
	}
	// 53 leading statuses + 12 turn folds + 12 turn-ending statuses + 3 pending
	// tool summaries + 3 result summaries = 83; usage dropped.
	if frames != 83 {
		t.Fatalf("summary stream sent %d frames, want 83", frames)
	}
	if prev > 2256 {
		t.Fatalf("largest frame id %d exceeds the journal length 2256", prev)
	}
}

func TestEventsStreamSummaryResumeNeitherLosesNorRepeats(t *testing.T) {
	s, ts, _ := streamTestServer(t)
	runID := openStreamTestRun(t, s)
	scriptSmallJournal(t, s, runID) // run left running: the stream stays open

	// Pass 1: the client renders only the first two frames (input, first turn
	// fold) and dies — while the second turn's fold is still open. The run is
	// running, so the stream stays open; the body is closed by the helper's
	// cleanup like a dead tab.
	sc := streamSummary(t, ts, runID, "")
	first := readFoldFrame(t, sc)
	second := readFoldFrame(t, sc)
	if first.id != "1" || second.id != "5" {
		t.Fatalf("pass 1 frames = %s,%s, want 1,5", first.id, second.id)
	}

	// Pass 2: reconnect from the cursor. The re-derived fold for the frames the
	// client already has must not repeat; the frames it never saw must all come.
	// The stream stays open (run running), so read exactly the replay and stop.
	// The third turn's fold only lands when a later non-delta line or the settle
	// flush closes it — that is the live semantics, not a resume loss.
	sc2 := streamSummary(t, ts, runID, second.id)
	got := []string{first.id, second.id}
	for i := 0; i < 3; i++ {
		f := readFoldFrame(t, sc2)
		got = append(got, f.id)
	}
	want := []string{"1", "5", "7", "8", "9"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("replayed ids = [%s], want [%s] — 重连续传不丢不重", strings.Join(got, ","), strings.Join(want, ","))
	}
}

func TestEventsStreamSummaryUnpairedCallGetsMissingResultSummary(t *testing.T) {
	s, ts, _ := streamTestServer(t)
	runID := openStreamTestRun(t, s)
	appendFoldLine(t, s, runID, map[string]any{"kind": "status", "text": "开跑"})
	appendFoldLine(t, s, runID, map[string]any{"kind": "message_delta", "role": "assistant", "turn_id": "t1", "text": "你好"})
	appendFoldLine(t, s, runID, map[string]any{"kind": "tool_call", "tool": "shell", "call_id": "c9",
		"raw": json.RawMessage(`{"tool_call":{"id":"c9","name":"shell","arguments":"reboot\nnow"}}`)})
	settleRun(t, s, runID) // the run settled with the call never answered

	sc := streamSummary(t, ts, runID, "")
	var missing map[string]any
	seenFold := false
	for {
		f := readFoldFrame(t, sc)
		if f.event == "close" {
			if !seenFold || missing == nil {
				t.Fatalf("stream closed without the turn fold or the missing-result summary")
			}
			break
		}
		if f.data["kind"] == "message_delta" {
			seenFold = true
			continue
		}
		if f.data["kind"] == "tool_summary" {
			missing = f.data
			if f.data["arguments"] != "reboot" {
				t.Fatalf("arguments = %v, want first line", f.data["arguments"])
			}
		}
	}
	if missing == nil || missing["result_missing"] != true {
		t.Fatalf("unpaired call's last summary = %v, want result_missing=true (未返回要补一行，不能静默消失；执行中的 pending 帧不算)", missing)
	}
}

func TestRunEventsRangeReturnsRawLinesByPosition(t *testing.T) {
	s, ts, _ := streamTestServer(t)
	runID := openStreamTestRun(t, s)
	scriptSmallJournal(t, s, runID)

	req, _ := http.NewRequest("GET", ts.URL+"/api/runs/"+runID+"/events?from=5&to=7", nil)
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct {
		Events []struct {
			Position int             `json:"position"`
			Event    json.RawMessage `json:"event"`
		} `json:"events"`
		Total int `json:"total"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body.Total != 11 {
		t.Fatalf("total = %d, want 11", body.Total)
	}
	if len(body.Events) != 3 {
		t.Fatalf("range events = %d, want 3", len(body.Events))
	}
	for i, ev := range body.Events {
		if ev.Position != 5+i {
			t.Fatalf("position = %d, want %d", ev.Position, 5+i)
		}
		var probe struct {
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal(ev.Event, &probe); err != nil || probe.Kind == "" {
			t.Fatalf("event at %d does not decode: %s (%v)", ev.Position, ev.Event, err)
		}
	}
	if body.Events[1].Event[0] != '{' || !strings.Contains(string(body.Events[2].Event), "tool_call") {
		t.Fatalf("range lines are not the verbatim journal lines: %s / %s", body.Events[1].Event, body.Events[2].Event)
	}

	// from below 1 is refused, not silently clamped to a different window.
	bad, _ := http.NewRequest("GET", ts.URL+"/api/runs/"+runID+"/events?from=0", nil)
	badResp, err := ts.Client().Do(bad)
	if err != nil {
		t.Fatal(err)
	}
	defer badResp.Body.Close()
	if badResp.StatusCode != 400 {
		t.Fatalf("from=0 status = %d, want 400", badResp.StatusCode)
	}
}

// 复现（评审发现⑧，2026-12-16）：finish 派生的「未返回」帧曾走 emit 的游标抑制。
// 场景：连接 A 在 run 收口前已把游标推到 call 所在行（或更高），断线重连后整段
// 重扫被游标抑制，finish 重新推导的 id 又落在游标之下——「未返回」帧被永久丢掉。
// 修复后 finish 的发送不查游标（重发由前端按 call_id 替换），游标只推进。
func TestEventsStreamSummaryFinishReachesClientBelowCursor(t *testing.T) {
	s, ts, _ := streamTestServer(t)
	runID := openStreamTestRun(t, s)
	appendFoldLine(t, s, runID, map[string]any{"kind": "message_delta", "role": "assistant", "turn_id": "t1", "text": "先查"})
	appendFoldLine(t, s, runID, map[string]any{"kind": "tool_call", "tool": "shell", "call_id": "c1",
		"raw": json.RawMessage(`{"tool_call":{"id":"c1","name":"shell","arguments":"long task"}}`)})
	appendFoldLine(t, s, runID, map[string]any{"kind": "message_delta", "role": "assistant", "turn_id": "t1", "text": "…"}) // 行 4
	settleRun(t, s, runID)

	// 客户端带着行 4 的游标重连：重扫的每一帧都被抑制，finish 的「未返回」仍必须到。
	sc := streamSummary(t, ts, runID, "4")
	saw := map[string]bool{}
	for {
		f := readFoldFrame(t, sc)
		if f.event == "close" {
			break
		}
		if f.data["kind"] == "tool_summary" {
			saw[fmt.Sprint(f.data["result_missing"])] = true
		}
	}
	if !saw["true"] {
		t.Fatalf("finish summary suppressed below cursor — 未返回帧丢失（游标抑制不该作用于派生帧）")
	}
	if saw["false"] || saw["<nil>"] {
		t.Fatalf("cursor-below replay leaked a suppressed frame: %v", saw)
	}
}
