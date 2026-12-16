package api

// Incremental run-event streaming (docs/04 M1).
//
// The console conversation reads a run's journal as a live stream instead of
// polling. The wire format mirrors cmd/zrcin/ioa_stream.go:
//
//	event: append
//	id: <1-based journal line number>
//	data: <one journal line, verbatim JSON>
//
// with `: heartbeat` comment frames while idle and one final
//
//	event: close
//	data: {"status": ...}
//
// when the run has settled. `id` is the resume cursor: EventSource replays it
// as Last-Event-ID after a reconnect, and the handler re-reads from the line
// after it, so a dropped connection neither loses nor repeats events. The
// reader is the same streamed scan readRunEventWindow uses — no second
// journal reader, no second format.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// runEventLine is one journal line with its 1-based position. The position —
// not only the raw line — is the SSE resume cursor, so the reader keeps it
// instead of collapsing to a tail window.
type runEventLine struct {
	position int
	raw      string
}

// subscribeRun registers a wake channel for the run journal. The returned
// cancel function unsubscribes; a channel that nobody reads cannot block the
// writer because notify sends without waiting.
func (s *Server) subscribeRun(runID string) (chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	s.ProductState().runWatchMu.Lock()
	if s.ProductState().runWatch == nil {
		s.ProductState().runWatch = map[string]map[chan struct{}]struct{}{}
	}
	subs := s.ProductState().runWatch[runID]
	if subs == nil {
		subs = map[chan struct{}]struct{}{}
		s.ProductState().runWatch[runID] = subs
	}
	subs[ch] = struct{}{}
	s.ProductState().runWatchMu.Unlock()
	return ch, func() {
		s.ProductState().runWatchMu.Lock()
		if subs := s.ProductState().runWatch[runID]; subs != nil {
			delete(subs, ch)
			if len(subs) == 0 {
				delete(s.ProductState().runWatch, runID)
			}
		}
		s.ProductState().runWatchMu.Unlock()
	}
}

// notifyRunAppend wakes every subscriber of the run after a line was written.
// onAppend fires after Write returned (the journal's own lock already
// released), so a subscriber that reads immediately sees the line.
func (s *Server) notifyRunAppend(runID string) {
	s.ProductState().runWatchMu.Lock()
	defer s.ProductState().runWatchMu.Unlock()
	for ch := range s.ProductState().runWatch[runID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// readRunEventsFrom returns every journal line after `from` (a 1-based line
// number; 0 or negative reads the whole file), plus the total line count.
func readRunEventsFrom(dataDir, runID string, from int) ([]runEventLine, int, error) {
	// runID passed isPlainID before any caller reaches here; the join stays
	// inside <dataDir>/runs like runEvents.
	path := filepath.Join(dataDir, "runs", runID+".jsonl")
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	var out []runEventLine
	total := 0
	reader := bufio.NewReaderSize(f, 1<<20)
	firstLine := true
	for {
		line, readErr := reader.ReadString('\n')
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			if firstLine {
				firstLine = false
				// One writer creates the file, so the first line is its format;
				// refuse rather than stream rows whose meaning this build would
				// have to guess (same contract as readRunEventWindow).
				if v := journalFileVersion([]byte(trimmed)); v != executor.JournalSchemaVersion {
					return nil, 0, fmt.Errorf("%w（文件 v%d，当前 v%d）", errJournalVersion, v, executor.JournalSchemaVersion)
				}
			}
			total++
			if total <= from {
				continue
			}
			out = append(out, runEventLine{position: total, raw: trimmed})
		}
		if readErr != nil {
			if readErr != io.EOF {
				return nil, 0, readErr
			}
			break
		}
	}
	return out, total, nil
}

func (s *Server) runEventsStream(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !isPlainID(id) {
		writeErr(w, 404, "no log for run "+id)
		return
	}
	// The stream is the journal with a live tail: same visibility rules as
	// runEvents, including the harness/reviewer narrowing.
	if harnessSession(r) || IsReviewerSurface(r.Context()) {
		run, ok := s.Store.GetRun(id)
		if !ok || supportPurpose(run.Purpose) {
			writeErr(w, 404, "no log for run "+id)
			return
		}
		if ident, agent := identityOf(r); agent && ident.IntentID != run.IntentID {
			writeErr(w, 403, "只能读取自己意图的事件日志；其他意图通过事实与证据读取")
			return
		}
	}

	// Resume cursor: ?from= for the first connect, Last-Event-ID for EventSource
	// reconnects. The header wins: it is the browser replaying what it actually
	// saw last.
	from := 0
	if raw := r.URL.Query().Get("from"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			from = v
		}
	}
	if raw := r.Header.Get("Last-Event-ID"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v > 0 {
			from = v
		}
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, 500, "该连接不支持流式响应")
		return
	}
	// The instance server's WriteTimeout would kill a quiet stream; an SSE
	// response owns its connection until the client or the run ends.
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	sendFrame := func(event, id, data string) bool {
		var b strings.Builder
		if id != "" {
			fmt.Fprintf(&b, "id: %s\n", id)
		}
		fmt.Fprintf(&b, "event: %s\ndata: %s\n\n", event, data)
		_, err := w.Write([]byte(b.String()))
		flusher.Flush()
		return err == nil
	}

	// mode=summary folds the stream for the console's process view: turns
	// become one line, tool calls pair into one summary, ids stay resume
	// cursors. See the fold section below.
	if r.URL.Query().Get("mode") == "summary" {
		s.runEventsStreamSummary(w, r, id, from, sendFrame)
		return
	}

	wake, cancel := s.subscribeRun(id)
	defer cancel()

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	// The first write replays everything after the cursor, then the loop
	// appends only what the notifier announces. A cursor beyond EOF (the
	// client saw a truncated file, or a journal was rebuilt) just yields
	// nothing until new lines arrive.
	for {
		events, _, err := readRunEventsFrom(s.DataDir, id, from)
		if err != nil {
			if os.IsNotExist(err) {
				writeErr(w, 404, "这次运行没有事件日志：它没有写 runs/"+id+".jsonl。")
				return
			}
			if errors.Is(err, errJournalVersion) {
				writeErr(w, 409, journalVersionRefusalMessage)
				return
			}
			writeErr(w, 500, "读取运行日志失败："+err.Error())
			return
		}
		for _, ev := range events {
			if !sendFrame("append", strconv.Itoa(ev.position), ev.raw) {
				return
			}
			from = ev.position
		}
		// Settled runs end the stream only after their journal has been fully
		// replayed, so the last events are never cut off by the close frame.
		if run, ok := s.Store.GetRun(id); ok && runSettledStatus(run.Status) {
			sendFrame("close", "", `{"status":"`+run.Status+`"}`)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-wake:
		case <-heartbeat.C:
			if _, err := w.Write([]byte(": heartbeat\n\n")); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// ---- summary mode (docs/04 会话页事件流折叠) ----
//
// ?mode=summary 把日志折叠成会话页读得动的行：一段 turn 的连续 message_delta
// 折成一行全文，tool_call 与配对的 tool_result 折成一行摘要；其余行（usage
// 除外）原样透传。折叠行 id 取它覆盖的最大 journal 行号，帧内 id 严格递增，
// 所以 Last-Event-ID 续传仍然「重连不丢不重」：重连后整本日志重扫一遍重建
// 折叠状态，只发出 id 大于游标的帧——每个已发出的帧都能由同一段日志再推导
// 出来，没有的帧说明客户端已经拿到。

// streamFoldJournalLine is the slice of one journal line the folder reads.
// Field names are the executor.Event JSON contract; map-appended lines
// (run warnings, injected events) only carry kind/text and pass through.
type streamFoldJournalLine struct {
	Kind       string          `json:"kind"`
	Role       string          `json:"role"`
	Text       string          `json:"text"`
	TurnID     string          `json:"turn_id"`
	Tool       string          `json:"tool"`
	CallID     string          `json:"call_id"`
	DurationMs int             `json:"duration_ms"`
	OK         *bool           `json:"ok"`
	Raw        json.RawMessage `json:"raw"`
}

// streamFoldOpenCall is a tool_call waiting for its result. The journal keeps
// every call, so a call that never gets one still shows up at stream end as a
// 「未返回」summary instead of silently disappearing.
type streamFoldOpenCall struct {
	line     int
	tool     string
	argsLine string
	callID   string
	raw      json.RawMessage
	paired   bool
}

// streamFold is one connection's folding state. It survives across journal
// reads for the whole life of the stream and is rebuilt from the journal's
// first line on every (re)connect, so pairing and turn merging do not depend
// on where the resume cursor sits.
type streamFold struct {
	// lastEmitted is the largest id this connection has accounted for. It
	// starts at the resume cursor (Last-Event-ID / ?from) and only grows, so
	// the id sequence stays a valid resume cursor: every suppressed frame is
	// one the client already received.
	lastEmitted int
	// lastRead is the last journal line fed through the folder.
	lastRead int

	inTurn   bool
	turnRole string
	turnID   string
	turnText strings.Builder
	turnLast int

	openCalls []*streamFoldOpenCall
	callIndex map[string]*streamFoldOpenCall
}

func newStreamFold(cursor int) *streamFold {
	return &streamFold{lastEmitted: cursor, callIndex: map[string]*streamFoldOpenCall{}}
}

// emit sends one frame unless its id is at or below the largest id already
// accounted for. lastEmitted starts at the resume cursor, so the client is
// treated as holding every frame up to what it last saw; within one pass the
// ids only grow, which is what makes the sequence a valid resume cursor.
func (f *streamFold) emit(id int, data string, send func(id, data string) bool) bool {
	if id <= f.lastEmitted {
		return true
	}
	if !send(strconv.Itoa(id), data) {
		return false
	}
	f.lastEmitted = id
	return true
}

// toolArgumentsFirstLine extracts the first line of a tool_call's arguments
// from the line's raw payload (PlainToolArguments already stored it as text).
// A line without a decodable raw keeps the summary but shows no arguments.
func toolArgumentsFirstLine(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var probe struct {
		ToolCall struct {
			Arguments any `json:"arguments"`
		} `json:"tool_call"`
	}
	if json.Unmarshal(raw, &probe) != nil {
		return ""
	}
	switch args := probe.ToolCall.Arguments.(type) {
	case string:
		return firstLineOf(args)
	case nil:
		return ""
	default:
		// An arguments object this build kept as text: its JSON is the closest
		// thing to the command the caller sent.
		b, err := json.Marshal(args)
		if err != nil {
			return ""
		}
		return firstLineOf(string(b))
	}
}

func firstLineOf(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func marshalFoldFrame(frame map[string]any) string {
	frame["v"] = executor.JournalSchemaVersion
	frame["folded"] = true
	b, err := json.Marshal(frame)
	if err != nil {
		// Our own map of strings and numbers cannot fail to marshal in practice;
		// an error here means the stream cannot vouch for the line, so say so
		// instead of sending a frame the client would trust.
		return `{"kind":"raw","text":"折叠行编码失败"}`
	}
	return string(b)
}

// feed folds one journal line in order and returns false when the connection
// is gone. Deltas accumulate; every other kind first closes the open turn,
// then either pairs with an earlier call, closes one, or passes through.
func (f *streamFold) feed(ev runEventLine, send func(id, data string) bool) bool {
	var p streamFoldJournalLine
	if err := json.Unmarshal([]byte(ev.raw), &p); err != nil {
		// The reader already vouched for the file format; a line JSON cannot
		// decode is passed through like any other non-delta line.
		p = streamFoldJournalLine{Kind: executor.KindRaw}
	}
	f.lastRead = ev.position

	if p.Kind == executor.KindUsage {
		// usage 折叠掉：它只服务 token 分账的批处理读者，逐条推给会话页只是
		// 噪声；账本与 /api/runs/{id}/usage 仍是它的读者。
		return f.flushTurn(send)
	}

	if p.Kind == executor.KindMessageDelta {
		role := p.Role
		if role == "" {
			role = "assistant"
		}
		if f.inTurn && (f.turnRole != role || (p.TurnID != "" && f.turnID != p.TurnID)) {
			if !f.flushTurn(send) {
				return false
			}
		}
		if !f.inTurn {
			f.inTurn = true
			f.turnRole = role
			f.turnID = p.TurnID
			f.turnText.Reset()
		}
		f.turnText.WriteString(p.Text)
		f.turnLast = ev.position
		return true
	}

	if !f.flushTurn(send) {
		return false
	}
	switch p.Kind {
	case executor.KindToolCall:
		pc := &streamFoldOpenCall{
			line:     ev.position,
			tool:     p.Tool,
			argsLine: toolArgumentsFirstLine(p.Raw),
			callID:   p.CallID,
			raw:      p.Raw,
		}
		f.openCalls = append(f.openCalls, pc)
		if p.CallID != "" {
			f.callIndex[p.CallID] = pc
		}
		// 执行中的帧必须现在就出：结果要等几分钟的 shell 命令不罕见，只等结果帧
		// 会让页面在工具真正执行的整段时间读「等模型…」。这一帧不带 ok，前端按
		// call_id 把它替换成将来的结果帧（finish 的「未返回」同样按键替换）。
		frame := map[string]any{
			"kind":      "tool_summary",
			"tool":      p.Tool,
			"call_id":   p.CallID,
			"arguments": pc.argsLine,
			"call_line": pc.line,
		}
		return f.emit(ev.position, marshalFoldFrame(frame), send)
	case executor.KindToolResult:
		pc := f.callIndex[p.CallID]
		if pc != nil {
			pc.paired = true
			delete(f.callIndex, p.CallID)
		}
		frame := map[string]any{
			"kind":        "tool_summary",
			"tool":        p.Tool,
			"call_id":     p.CallID,
			"duration_ms": p.DurationMs,
		}
		if pc != nil {
			frame["arguments"] = pc.argsLine
			frame["call_line"] = pc.line
		} else {
			// A result whose call this pass never saw (a call_id nothing
			// answers) is still a fact of the journal: show the result alone.
			frame["arguments"] = ""
		}
		if p.OK != nil {
			frame["ok"] = *p.OK
		}
		return f.emit(ev.position, marshalFoldFrame(frame), send)
	default:
		return f.emit(ev.position, ev.raw, send)
	}
}

// flushTurn emits the open turn as one folded message_delta line whose id is
// the last delta's journal line.
func (f *streamFold) flushTurn(send func(id, data string) bool) bool {
	if !f.inTurn {
		return true
	}
	f.inTurn = false
	frame := map[string]any{
		"kind": executor.KindMessageDelta,
		"role": f.turnRole,
		"text": f.turnText.String(),
	}
	if f.turnID != "" {
		frame["turn_id"] = f.turnID
	}
	return f.emit(f.turnLast, marshalFoldFrame(frame), send)
}

// finish flushes the open turn and closes every call that never got a result
// with a 「未返回」summary, in call order. These frames are derived only at end
// of scan, so they are re-derived on every reconnect and their send never
// consults the cursor: the id a previous connection derived for the same call
// can sit anywhere around the client's Last-Event-ID, and suppressing the
// re-send by cursor would drop the 「未返回」 line for good (the id slot it
// derived before may already be spent by the resume replay). The re-sent frame
// carries call_id, and the consumers key tool summaries by call_id, so the
// duplicate replaces its own predecessor instead of piling up. A first send
// still takes its call's line number when that is ahead of everything sent,
// else the next free id, so the sequence stays a monotonic cursor.
func (f *streamFold) finish(send func(id, data string) bool) bool {
	if !f.flushTurn(send) {
		return false
	}
	for _, pc := range f.openCalls {
		if pc.paired {
			continue
		}
		id := pc.line
		if id <= f.lastEmitted {
			id = f.lastEmitted + 1
		}
		frame := map[string]any{
			"kind":           "tool_summary",
			"tool":           pc.tool,
			"call_id":        pc.callID,
			"arguments":      pc.argsLine,
			"call_line":      pc.line,
			"result_missing": true,
		}
		// 从不按游标抑制（见上）：直接发，只推进游标。
		if !send(strconv.Itoa(id), marshalFoldFrame(frame)) {
			return false
		}
		f.lastEmitted = id
	}
	return true
}

// runEventsStreamSummary is the ?mode=summary path of runEventsStream: same
// access rules and lifecycle, folded frames instead of raw lines. State lives
// in one streamFold for the whole connection; every reconnect rescans the
// journal from the first line so pairing and turn merging do not depend on
// where the cursor sits.
func (s *Server) runEventsStreamSummary(w http.ResponseWriter, r *http.Request, id string, from int, send func(event, id, data string) bool) {
	fold := newStreamFold(from)
	wake, cancel := s.subscribeRun(id)
	defer cancel()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	for {
		events, _, err := readRunEventsFrom(s.DataDir, id, fold.lastRead)
		if err != nil {
			if os.IsNotExist(err) {
				writeErr(w, 404, "这次运行没有事件日志：它没有写 runs/"+id+".jsonl。")
				return
			}
			if errors.Is(err, errJournalVersion) {
				writeErr(w, 409, journalVersionRefusalMessage)
				return
			}
			writeErr(w, 500, "读取运行日志失败："+err.Error())
			return
		}
		sendFrame := func(idNum, data string) bool {
			return send("append", idNum, data)
		}
		for _, ev := range events {
			if !fold.feed(ev, sendFrame) {
				return
			}
		}
		if run, ok := s.Store.GetRun(id); ok && runSettledStatus(run.Status) {
			if !fold.finish(sendFrame) {
				return
			}
			send("close", "", `{"status":"`+run.Status+`"}`)
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-wake:
		case <-heartbeat.C:
			if _, err := w.Write([]byte(": heartbeat\n\n")); err != nil {
				return
			}
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
		}
	}
}

// ---- raw line range (展开详情) ----

// rangedRunEvent is one journal line with its 1-based position, the shape of
// GET /api/runs/{id}/events?from=&to=.
type rangedRunEvent struct {
	Position int             `json:"position"`
	Event    json.RawMessage `json:"event"`
}

// readRunEventRange returns the journal lines with positions in [from, to]
// (inclusive) plus the total line count. It is the expansion endpoint the
// summary stream points at: the folded line names the journal range, this
// returns the verbatim lines inside it.
func readRunEventRange(dataDir, runID string, from, to int) ([]rangedRunEvent, int, error) {
	if from < 1 {
		from = 1
	}
	path := filepath.Join(dataDir, "runs", runID+".jsonl")
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	var out []rangedRunEvent
	total := 0
	reader := bufio.NewReaderSize(f, 1<<20)
	firstLine := true
	for {
		line, readErr := reader.ReadString('\n')
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			if firstLine {
				firstLine = false
				if v := journalFileVersion([]byte(trimmed)); v != executor.JournalSchemaVersion {
					return nil, 0, fmt.Errorf("%w（文件 v%d，当前 v%d）", errJournalVersion, v, executor.JournalSchemaVersion)
				}
			}
			total++
			if total >= from && total <= to {
				out = append(out, rangedRunEvent{Position: total, Event: json.RawMessage(trimmed)})
			}
			// No early break at `to`: the response reports the journal's total
			// line count like the tail window does, so the caller can place the
			// range in the whole file without a second scan.
		}
		if readErr != nil {
			if readErr != io.EOF {
				return nil, 0, readErr
			}
			break
		}
	}
	return out, total, nil
}

// runSettledStatus reports terminal run statuses for the events stream close
// frame. RunFailed is a settled journal even though the intent itself returns
// to pending: the journal of that attempt will not grow again.
func runSettledStatus(status string) bool {
	return status == model.RunDone || status == model.RunFailed || status == model.RunCanceled
}
