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

	wake, cancel := s.subscribeRun(id)
	defer cancel()

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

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

// runSettledStatus reports terminal run statuses for the events stream close
// frame. RunFailed is a settled journal even though the intent itself returns
// to pending: the journal of that attempt will not grow again.
func runSettledStatus(status string) bool {
	return status == model.RunDone || status == model.RunFailed || status == model.RunCanceled
}
