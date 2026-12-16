// Side questions: the operator asks about one selected execution run while
// that run keeps working. The answer never touches the ledger — no fact, no
// evidence, no journal line — so neither the executor nor a commander round
// can see it; usage rides the exchange record and the SSE events only.
//
// Structure ported from 4zreco internal/server/side_questions.go (AGPL-3),
// rebuilt on this repository's in-memory registry instead of a database: one
// running answer per run, one request id per question, snapshots replayed by
// sequence so Last-Event-ID resume stays exact.
package api

import (
	"context"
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
	"unicode/utf8"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/modelclient"
	"github.com/c1ayooo/4zrcin/internal/sidequestion"
)

// sideQuestionTimeout bounds one answer. The model client itself times out at
// 300s; this deadline is the outer stop line so a stuck call still settles the
// exchange as failed instead of pinning the run's single side slot forever.
const sideQuestionTimeout = 300 * time.Second

// sideRequestState is one question's live state: the record plus the per-state
// snapshots the SSE stream replays.
type sideRequestState struct {
	ex        sidequestion.Exchange
	cancel    context.CancelFunc
	snapshots []sideSnapshot
}

// sideSnapshot is one sequenced rendering of the record for SSE replay.
type sideSnapshot struct {
	seq  int64
	data []byte
}

// sideRunState is the per-run registry: admission (one running answer, one
// request id per question) and the exchange list in arrival order.
type sideRunState struct {
	exchanges []*sideRequestState
	byClient  map[string]*sideRequestState
	running   *sideRequestState
}

// sideRun returns the run's registry state; the caller holds s.sideMu. A nil
// result (create=false, first question for this run) means "no side history".
func (s *Server) sideRun(runID string, create bool) *sideRunState {
	if s.sideRuns == nil {
		s.sideRuns = map[string]*sideRunState{}
	}
	st, ok := s.sideRuns[runID]
	if !ok && create {
		st = &sideRunState{byClient: map[string]*sideRequestState{}}
		s.sideRuns[runID] = st
	}
	return st
}

// sideModelClient resolves the model the answer runs on. It is the same
// gateway the runs record (ModelSettings wiring in cmd/zrcin/hub.go), built
// here as a client because a side answer needs credentials, not just a name.
// nil means the control plane has no model configured.
func (s *Server) sideModelClient() (*modelclient.Client, error) {
	if s.SideModelClient == nil {
		return nil, errors.New("旁路模型未配置：先在设置里配置模型连接")
	}
	return s.SideModelClient()
}

// selectedSideRun resolves the run an operator selected and refuses harness
// sessions: side questions are an operator console surface, and a participant
// has no direction-based claim on another run's side answer.
func (s *Server) selectedSideRun(w http.ResponseWriter, r *http.Request) (string, bool) {
	if harnessSession(r) {
		writeErr(w, 403, "旁路提问只对操作员控制台开放")
		return "", false
	}
	id := r.PathValue("id")
	run, ok := s.Store.GetRun(id)
	if !ok {
		writeErr(w, 404, "run not found")
		return "", false
	}
	_ = run
	return id, true
}

func (s *Server) createSideQuestion(w http.ResponseWriter, r *http.Request) {
	runID, ok := s.selectedSideRun(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	var in struct {
		Question string `json:"question"`
		ClientID string `json:"client_request_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, 400, "bad json")
		return
	}
	in.Question = strings.TrimSpace(in.Question)
	in.ClientID = strings.TrimSpace(in.ClientID)
	if in.Question == "" || utf8.RuneCountInString(in.Question) > 4000 {
		writeErr(w, 400, "问题须为 1–4000 字符")
		return
	}
	if in.ClientID == "" || len(in.ClientID) > 128 {
		writeErr(w, 400, "client_request_id 须为 1–128 字符")
		return
	}
	if _, err := s.sideModelClient(); err != nil {
		writeErr(w, 503, err.Error())
		return
	}

	s.sideMu.Lock()
	st := s.sideRun(runID, true)
	if existing, ok := st.byClient[in.ClientID]; ok {
		// Read the record under the lock: runSideQuestion mutates it
		// concurrently, and an unlocked read raced with the settling write.
		ex := existing.ex
		running := ex.Running()
		s.sideMu.Unlock()
		if running {
			writeJSON(w, http.StatusAccepted, ex)
		} else {
			writeJSON(w, http.StatusOK, ex)
		}
		return
	}
	if st.running != nil {
		s.sideMu.Unlock()
		writeErr(w, http.StatusConflict, "该会话已有进行中的旁路提问，请等待其结束或先取消")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	ex := sidequestion.Exchange{
		ID:        fmt.Sprintf("sq_%d", time.Now().UnixNano()),
		RunID:     runID,
		ClientID:  in.ClientID,
		Question:  in.Question,
		Status:    "running",
		Sequence:  1,
		CreatedAt: time.Now(),
		UpdatedAt: time.Now(),
	}
	req := &sideRequestState{ex: ex, cancel: cancel}
	req.snapshots = append(req.snapshots, sideSnapshot{seq: ex.Sequence, data: marshalSideSnapshot(ex)})
	st.byClient[in.ClientID] = req
	st.exchanges = append(st.exchanges, req)
	st.running = req
	s.sideMu.Unlock()

	ctx, cancelTimeout := context.WithTimeout(ctx, sideQuestionTimeout)
	// Answer from the snapshot taken under the lock above: req.ex is owned by
	// runSideQuestion's goroutine from here on.
	answer := req.ex
	go s.runSideQuestion(ctx, func() { cancel(); cancelTimeout() }, st, req)
	writeJSON(w, http.StatusAccepted, answer)
}

// runSideQuestion owns one answer end to end. It reads the context snapshot,
// asks the model once without tools, and settles the record. A cancelled or
// timed-out answer never carries model text: the record shows why it stopped,
// and nothing pretends to be an answer.
func (s *Server) runSideQuestion(ctx context.Context, stop func(), st *sideRunState, req *sideRequestState) {
	defer stop()
	defer func() {
		s.sideMu.Lock()
		if st.running == req {
			st.running = nil
		}
		s.sideMu.Unlock()
	}()

	// The record is mutated only here, but listSideQuestions and the SSE replay
	// read it under sideMu — so this goroutine works on a local copy taken (and
	// committed) under the same lock. Writing req.ex directly raced with those
	// readers; -race caught it between the settling write and a status poll.
	s.sideMu.Lock()
	ex := req.ex
	s.sideMu.Unlock()

	snapshot, err := s.sideSnapshotFor(ex.RunID)
	if err == nil {
		var history []sidequestion.Exchange
		s.sideMu.Lock()
		for _, other := range st.exchanges {
			if other != req && other.ex.Status == "completed" {
				history = append(history, other.ex)
			}
		}
		s.sideMu.Unlock()
		var msgs []modelclient.Message
		var info sidequestion.ContextInfo
		msgs, info, err = sidequestion.BuildMessages(snapshot, history, ex.Question, sidequestion.DefaultInputBudgetTokens)
		if err == nil {
			var client *modelclient.Client
			client, err = s.sideModelClient()
			if err == nil {
				var res modelclient.Result
				res, err = client.ChatPlain(ctx, msgs)
				ex.Usage = res.Usage
				ex.Model = res.Model
				// A cancelled answer is not an answer: the model text is
				// dropped with the error, so no partial completion is written
				// as if it were the reply.
				if err == nil && ctx.Err() == nil {
					ex.Answer = res.Content
				} else if err == nil {
					err = ctx.Err()
				}
			}
		}
		ex.Context = info
	}

	now := time.Now()
	ex.UpdatedAt = now
	ex.Sequence++
	switch {
	case ctx.Err() != nil && errors.Is(ctx.Err(), context.DeadlineExceeded):
		ex.Status = "failed"
		ex.Error = "旁路回答超过 300 秒，已停止"
	case ctx.Err() != nil:
		ex.Status = "cancelled"
		ex.Error = "回答已取消"
	case err != nil:
		ex.Status = "failed"
		ex.Error = err.Error()
	default:
		ex.Status = "completed"
		if strings.TrimSpace(ex.Answer) == "" {
			ex.Status = "failed"
			ex.Answer = ""
			ex.Error = "模型没有返回回答"
		}
	}
	s.sideMu.Lock()
	req.ex = ex
	req.snapshots = append(req.snapshots, sideSnapshot{seq: ex.Sequence, data: marshalSideSnapshot(ex)})
	s.sideMu.Unlock()
}

// sideSnapshotFor builds the answer's context: the run's process text from its
// journal, the intent's title/description, and the intent's fact lines. A
// journal line this build cannot read is an error, not a skipped line — the
// same rule runOutput applies to tool output.
func (s *Server) sideSnapshotFor(runID string) (sidequestion.Snapshot, error) {
	snap := sidequestion.Snapshot{RunID: runID}
	if s.Store != nil {
		run, ok := s.Store.GetRun(runID)
		if ok && run.IntentID != "" {
			if intent, ok := s.Store.GetIntent(run.IntentID); ok {
				snap.IntentTitle = intent.Title
				snap.IntentDescription = intent.Description
			}
			for _, f := range s.Store.ListFacts(run.IntentID, 50) {
				line := strings.TrimSpace(f.Title)
				if f.Summary != "" {
					line += "：" + strings.TrimSpace(f.Summary)
				}
				if line != "" {
					snap.Facts = append(snap.Facts, line)
				}
			}
			snap.Model = run.Model
		}
	}
	events, err := s.readRunJournalEvents(runID)
	if err != nil {
		return snap, err
	}
	snap.Process = sidequestion.CaptureProcess(events, 60000)
	return snap, nil
}

func (s *Server) readRunJournalEvents(runID string) ([]executor.Event, error) {
	f, err := os.Open(filepath.Join(s.DataDir, "runs", runID+".jsonl"))
	if err != nil {
		if os.IsNotExist(err) {
			// A run that never wrote a journal (not started, helper run
			// without OpenPurposeRunLog) has no process text; that is the
			// record, not a failure.
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	var events []executor.Event
	dec := json.NewDecoder(f)
	for {
		var ev executor.Event
		if err := dec.Decode(&ev); err != nil {
			if errors.Is(err, io.EOF) {
				return events, nil
			}
			return nil, fmt.Errorf("事件日志无法读取：%w", err)
		}
		if ev.V != executor.JournalSchemaVersion {
			return nil, errors.New(journalVersionRefusal(ev.V))
		}
		events = append(events, ev)
	}
}

func marshalSideSnapshot(ex sidequestion.Exchange) []byte {
	b, _ := json.Marshal(ex)
	return b
}

func (s *Server) listSideQuestions(w http.ResponseWriter, r *http.Request) {
	runID, ok := s.selectedSideRun(w, r)
	if !ok {
		return
	}
	s.sideMu.Lock()
	st := s.sideRun(runID, false)
	items := make([]sidequestion.Exchange, 0, 4)
	var current *sidequestion.Exchange
	if st != nil {
		for _, req := range st.exchanges {
			items = append(items, req.ex)
			if req.ex.Running() {
				ex := req.ex
				current = &ex
			}
		}
	}
	s.sideMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "current": current})
}

func (s *Server) cancelSideQuestion(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		writeErr(w, 403, "旁路提问只对操作员控制台开放")
		return
	}
	req := s.findSideRequest(r.PathValue("id"), r.PathValue("requestID"))
	if req == nil {
		writeErr(w, 404, "side question not found")
		return
	}
	// Running() reads req.ex, which runSideQuestion settles concurrently: take
	// the lock like every other reader.
	s.sideMu.Lock()
	running := req.ex.Running()
	s.sideMu.Unlock()
	if running {
		req.cancel()
	}
	writeJSON(w, http.StatusOK, map[string]bool{"cancelled": true})
}

func (s *Server) findSideRequest(runID, requestID string) *sideRequestState {
	s.sideMu.Lock()
	defer s.sideMu.Unlock()
	st := s.sideRun(runID, false)
	if st == nil {
		return nil
	}
	for _, req := range st.exchanges {
		if req.ex.ID == requestID {
			return req
		}
	}
	return nil
}

// sideQuestionEvents streams the answer: every sequenced snapshot newer than
// Last-Event-ID (header or ?last_event_id=) replays first, then live snapshots
// follow until the record settles. A settled record replays once and closes,
// so reconnecting to a finished answer still returns its full history.
func (s *Server) sideQuestionEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, 500, "streaming unavailable")
		return
	}
	runID, ok := s.selectedSideRun(w, r)
	if !ok {
		return
	}
	req := s.findSideRequest(runID, r.PathValue("requestID"))
	if req == nil {
		writeErr(w, 404, "side question not found")
		return
	}
	last := int64(-1)
	if v := r.Header.Get("Last-Event-ID"); v != "" {
		if parsed, err := strconv.ParseInt(v, 10, 64); err == nil {
			last = parsed
		}
	} else if v := r.URL.Query().Get("last_event_id"); v != "" {
		if parsed, err := strconv.ParseInt(v, 10, 64); err == nil {
			last = parsed
		}
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	replay := func() (bool, error) {
		s.sideMu.Lock()
		var pending []sideSnapshot
		for _, snap := range req.snapshots {
			if snap.seq > last {
				pending = append(pending, snap)
			}
		}
		done := !req.ex.Running()
		s.sideMu.Unlock()
		for _, snap := range pending {
			fmt.Fprintf(w, "id: %d\nevent: snapshot\ndata: %s\n\n", snap.seq, snap.data)
			last = snap.seq
		}
		if len(pending) > 0 {
			flusher.Flush()
		}
		return done, nil
	}
	done, err := replay()
	if err != nil || done {
		return
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
			if done, err := replay(); err != nil || done {
				return
			}
		case <-heartbeat.C:
			fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		}
	}
}
