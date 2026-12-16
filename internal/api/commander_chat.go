package api

// 指挥官对话车道（purpose=commander-chat）。
//
// 会话消息不再唤醒决策轮（2026-12-16 裁决）：操作员在控制台的对话由这条独立
// 车道承接——参照 StartCommander 但完全独立：独立工作目录（commander-chat/）、
// 独立会话指针与身份（同一 commanderIdentity 机制）、独立会话连续性（Resume
// 续话）。它不进 decider 的排队，决策轮在跑时也能起跑；同一项目同时只允许
// 一轮对话。StreamText 开启，回复边生成边进事件流。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/board"
	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/decider"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// ErrChatBusy is the one-chat-round-per-project refusal. The HTTP layer maps it
// to 409; the caller retries after the live round settles (GET /api/commander/chat
// shows when).
var ErrChatBusy = errors.New("对话轮已在运行：同一项目同时只允许一轮对话")

// ErrChatPaused is the pause/delete/closeout gate, the same admission a decision
// round takes (StartCommander). It is checked when the slot is claimed — before
// the operator's message is written to IOA — so a paused project never records a
// chat message that no round will ever answer.
var ErrChatPaused = errors.New("项目已暂停或正在删除")

// chatEntry is the idempotency record: one key → one round. The IOA write is
// durable-idempotent on its own (sendOutgoing replays by event id); this table
// keeps a retried POST from starting a second round. It persists under the
// project's data directory, so a retry after a process restart still answers
// the same round instead of reserving the key again and starting a new one.
type chatEntry struct {
	Text  string `json:"text"`
	RunID string `json:"run_id,omitempty"`
	Seq   int64  `json:"seq"`
	Key   string `json:"-"`
}

// claimChatRound atomically reserves the one-chat slot: admission gates, the
// busy check and chatLive=true happen in one critical section. Checking and
// setting in separate locks left a window where two POSTs both passed the busy
// check and the loser answered 202 with a recycled run id instead of 409. The
// ledger row covers restarts (Recover settles leftover rows before the runtime
// is reachable).
func (s *Server) claimChatRound() error {
	s.chatMu.Lock()
	defer s.chatMu.Unlock()
	if s.deleting.Load() || s.closing.Load() || (s.paused.Load() || s.Decider != nil && s.Decider.Paused()) {
		return ErrChatPaused
	}
	if s.chatLive {
		return ErrChatBusy
	}
	for _, run := range s.Store.Runs() {
		if run.Purpose == "commander-chat" && run.Status == model.RunRunning {
			return ErrChatBusy
		}
	}
	s.chatLive = true
	return nil
}

func (s *Server) releaseChatRound() {
	s.chatMu.Lock()
	s.chatLive = false
	s.chatMu.Unlock()
}

// ChatDir is the chat lane's case directory, a sibling of the decision round's.
// Two directories keep the two sessions' AOP markers and cursors isolated.
func (s *Server) ChatDir() string {
	return filepath.Join(filepath.Dir(s.CaseRoot), "commander-chat")
}

// chatIdentity mints the chat session's credential with the same mechanism as
// commanderIdentity, under its own lock and field: the decision session and the
// chat session are two live sessions, and replacing one must not revoke the
// other's token.
func (s *Server) chatIdentity(runID string, resume bool) (collab.Identity, error) {
	s.chatMu.Lock()
	defer s.chatMu.Unlock()
	if resume && s.chatIdent != nil {
		if _, ok := s.Collab.Resolve(s.chatIdent.Token); ok {
			if s.Collab.Adopt(s.chatIdent.Token, runID, s.chatIdent.Generation) {
				s.chatIdent.RunID = runID
				return *s.chatIdent, nil
			}
		}
	}
	if s.chatIdent != nil {
		s.Collab.RevokeRun(s.chatIdent.RunID)
		s.chatIdent = nil
	}
	ident, err := s.Collab.Issue(collab.Identity{
		ProjectID: s.Project.ID, ParticipantID: collab.CommanderID,
		RunID: runID, APIBase: s.apiBase(),
	})
	if err != nil {
		return collab.Identity{}, err
	}
	s.chatIdent = &ident
	return ident, nil
}

// chatRoundContext resolves the chat session's memory situation. The same
// executor.CanResume answer the prompt's stateSection branch uses.
func (s *Server) chatRoundContext(workDir string) decider.RoundContext {
	rc := decider.RoundContext{}
	if api := s.noteStateAPI(); api != "" && s.Collab != nil && strings.TrimSpace(s.CaseRoot) != "" {
		rc.StateAPI = api
		rc.StateToken = authPath(workDir)
	}
	if s.Exec == nil {
		return rc
	}
	if previous, ok := s.latestSessionRun(workDir); ok {
		s.ensureSessionFile(previous, workDir)
	}
	rc.Resume = executor.CanResume(s.Exec, executor.ResolveNode(s.Exec, ""), workDir)
	return rc
}

// StartCommanderChat runs one chat round and waits for it. operatorText is this
// round's operator message, carried verbatim in the prompt; skipEventID keeps
// that same message (already written to IOA) out of the history section.
func (s *Server) StartCommanderChat(ctx context.Context, operatorText, skipEventID string) (string, error) {
	if ctx.Err() != nil {
		return "", context.Cause(ctx)
	}
	if err := s.claimChatRound(); err != nil {
		return "", err
	}
	defer s.releaseChatRound()
	return s.runCommanderChat(ctx, operatorText, skipEventID)
}

// runCommanderChat is one chat round with the slot already claimed: it never
// checks or sets chatLive, so the caller controls exactly when the reservation
// begins (the POST handler claims before writing the message to IOA, closing
// the busy-check race).
func (s *Server) runCommanderChat(ctx context.Context, operatorText, skipEventID string) (string, error) {
	if ctx.Err() != nil {
		return "", context.Cause(ctx)
	}
	if s.Exec == nil {
		return "", errors.New("指挥官没有可用的执行器")
	}

	node := executor.ResolveNode(s.Exec, "")
	workDir := s.ChatDir()
	if err := os.MkdirAll(filepath.Join(workDir, ".zrcin"), 0o755); err != nil {
		return "", err
	}
	rc := s.chatRoundContext(workDir)

	run := model.Run{Node: node, Purpose: "commander-chat", ContextWindow: s.ModelContext()}
	if s.ModelSettings != nil {
		run.Provider, run.Model, run.ContextWindow = s.ModelSettings()
	}
	run, err := s.Store.AddRun(run)
	if err != nil {
		return "", err
	}
	// 4z: run 行已落账即广播；控制台按 purpose 接这一轮的事件流。
	if s.CommanderRoundStarted != nil {
		s.CommanderRoundStarted(run.ID, run.Purpose)
	}
	s.freezeRouteKey(run.ID)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	settle := s.TrackPurposeRun(run.ID, cancel)
	if s.Timeout > 0 {
		var tcancel context.CancelFunc
		ctx, tcancel = context.WithTimeout(ctx, s.Timeout)
		defer tcancel()
	}

	// The note stays the commander's private memory: the chat session carries
	// its own per-session credential, exactly like the decision session.
	if s.Collab != nil && s.Project != nil && strings.TrimSpace(s.CaseRoot) != "" {
		ident, ierr := s.chatIdentity(run.ID, rc.Resume)
		if ierr == nil {
			ierr = writeRunIdentity(workDir, ident)
		}
		if ierr != nil {
			settle()
			s.failCommanderRun(run.ID, "对话轮身份："+ierr.Error())
			return run.ID, ierr
		}
	}

	logDir := filepath.Join(s.DataDir, "runs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		settle()
		s.failCommanderRun(run.ID, "准备对话轮日志目录失败："+err.Error())
		return run.ID, err
	}
	logPath := filepath.Join(logDir, run.ID+".jsonl")
	if _, err := s.openJournal(run.ID, logPath); err != nil {
		settle()
		s.failCommanderRun(run.ID, "打开对话轮日志失败："+err.Error())
		return run.ID, err
	}
	var observed executor.Result
	defer func() {
		s.closeJournal(run.ID)
		if len(observed.Children) > 0 {
			s.startObservation(run.ID, observed)
		}
	}()
	s.noteRunStarted(run.ID, run.IntentID, "commander-chat", workDir)

	// The prompt: chat identity + note + board summary + recent conversation +
	// this message verbatim. No decision-round frame (attention/lead/handoff).
	stateText := ""
	if s.State != nil {
		note, stateErr := s.State.Snapshot()
		if stateErr == nil {
			stateText = note.State
			ref := note.NoteRef
			rc.NoteRead = &ref
		} else if !os.IsNotExist(stateErr) {
			settle()
			s.failCommanderRun(run.ID, "读取指挥官笔记："+stateErr.Error())
			return run.ID, stateErr
		}
	}
	// The project documents ride the chat prompt exactly like a decision round:
	// the chat commander has the same global action surface, so the constraint
	// text it acts under must be the same verbatim source (AGENTS.md §2).
	prompt := decider.CommanderChatPrompt(board.Build(s.Store, 20), stateText, s.CommanderDocs(), rc, s.chatTurns(skipEventID), operatorText)
	if n := decider.StateInjectionBytes(prompt); n > 0 {
		ref := ""
		if rc.NoteRead != nil {
			ref = fmt.Sprintf("notebook:commander@%d#%s", rc.NoteRead.Version, rc.NoteRead.SHA256)
		}
		s.NoteInjected(run.ID, "state", ref, n, "state")
	}
	if n := decider.UntrustedInputBytes(prompt); n > 0 {
		s.NoteInjected(run.ID, "boundary", "", n, "untrusted_input_commander")
	}

	started := time.Now()
	modelRecorded := false
	stall := s.newRunStallDetector()
	observeChild, clearLiveChildren := s.liveChildObserver(run.ID)
	defer clearLiveChildren()
	var res executor.Result
	var runErr error
	// 4z: 回复正文在这里累积——对话轮的回复就是模型的正文（推理不算），
	// 轮次收尾后整体落 IOA 投影（见下方交付段）。
	var chatReply strings.Builder
	s.appendEventLogged(run.ID, "input", map[string]any{"kind": "input", "at": time.Now(), "text": prompt, "prompt_section": "commander_chat"})
	res, runErr = s.Exec.Run(ctx, executor.Request{
		Prompt:     prompt,
		WorkDir:    workDir,
		Node:       node,
		Purpose:    "commander-chat",
		Resume:     rc.Resume,
		StreamText: true, // 4z: 回复边生成边出事件流（aopexec/streamtext.go）
	}, func(ev executor.Event) {
		s.markNativeSubagentObservation(run.ID, &ev)
		if err := s.appendRunEvent(run.ID, ev); err != nil {
			log.Printf("chat run %s: 写事件失败：%v", run.ID, err)
		}
		s.noteSessionActivity(run.ID, ev)
		if strings.TrimSpace(ev.ParentSessionID) != "" {
			observeChild(ev)
			s.Store.TouchRunEvent(run.ID, time.Now())
			return
		}
		s.noteNativeSubagentUsage(run.ID, ev)
		if !modelRecorded && ev.Kind == executor.KindSession && strings.TrimSpace(ev.Text) != "" {
			modelRecorded = true
			_, _ = s.Store.UpdateRun(run.ID, func(r *model.Run) { r.Model = strings.TrimSpace(ev.Text) })
		}
		s.noteRunEvent(run.ID, time.Now(), ev.Kind, ev.Tool, ev.Text)
		if ev.ContextTokens > 0 {
			s.Store.ProgressRun(run.ID, ev.ContextTokens)
		}
		if ev.ContextWindow > 0 {
			s.Store.ProgressWindow(run.ID, ev.ContextWindow)
		}
		if ev.Kind == executor.KindMessageDelta && ev.Role == "assistant" {
			chatReply.WriteString(ev.Text)
		}
		if stall.observe(ev) {
			s.noteModelStall(run.ID)
		}
	})

	observed = res
	s.persistSessionPointer(run.ID, workDir)
	res.LedgerRunID = run.ID
	now := time.Now()
	status, reason := model.RunDone, ""
	canceledCause := ""
	if cause := settle(); cause != "" {
		status, canceledCause = model.RunCanceled, cause
		reason = "项目停止：指挥官对话会话被取消（" + cause + "）"
	} else if errors.Is(context.Cause(ctx), decider.ErrPaused) {
		status, canceledCause, reason = model.RunCanceled, model.CancelCausePause, "操作员暂停：对话轮已取消"
	} else {
		switch {
		case runErr != nil:
			status, reason = model.RunFailed, runErr.Error()
		case res.ExitCode != 0:
			status, reason = model.RunFailed, strings.TrimSpace(res.Output)
		case res.IsError || res.StopReason == "error":
			status, reason = model.RunFailed, "harness 报告这一轮失败（stop_reason="+res.StopReason+"）"
		}
	}
	_, _ = s.Store.UpdateRun(run.ID, func(r *model.Run) {
		r.Status = status
		r.StartedAt = started
		r.EndedAt = &now
		r.Events = res.Events
		r.ExitReason = reason
		r.Tokens = res.Tokens
		r.StopReason = res.StopReason
		if status == model.RunCanceled {
			r.CancelCause = canceledCause
		}
		if res.ContextWindow > 0 {
			r.ContextWindow = res.ContextWindow
		}
		if res.FinalContextTokens > 0 {
			r.FinalContextTokens = res.FinalContextTokens
		}
		r.Compacted = res.Compacted
		r.LastState = res.LastState
		r.LogPath = logPath
		if len(res.Children) > 0 {
			child := toModelChildUsage(res.ChildUsage)
			r.ChildUsage = &child
		}
		r.Usage = model.Usage{
			InputTokens: res.InputTokens, OutputTokens: res.OutputTokens,
			CachedInputTokens: res.CachedInputTokens, CacheWriteTokens: res.CacheWriteTokens,
			TotalTokens: res.Tokens, Requests: res.UsageRequests, Missing: res.UsageMissing,
			Known: res.UsageKnown,
		}
	})
	s.recordChildPeaks(run.ID)
	s.flushRunWarnings(run.ID)
	// 4z: 回复交付——对话轮的回复就是模型的正文，轮次成功收尾后按确定性事件
	// id 落 IOA 投影（kind=chat，operator 收件）。没有这一步，回复只留在 run
	// 日志里：下一条消息的对话历史（chatTurns 读投影）丢掉指挥官侧全部回复，
	// 决策轮也看不到这一轮说了什么。确定性事件 id 让重放不会写出第二条。
	if status == model.RunDone {
		if reply := strings.TrimSpace(chatReply.String()); reply != "" {
			if _, err := s.sendOutgoing(ctx, outgoingMessage{
				To:      collab.OperatorID,
				From:    collab.CommanderID,
				Kind:    "chat",
				Text:    reply,
				EventID: messageEventID("chat-reply\x00" + s.projectID() + "\x00" + run.ID),
			}); err != nil {
				log.Printf("chat run %s: 回复落投影失败：%v", run.ID, err)
			}
		}
	}
	if status == model.RunFailed {
		return run.ID, fmt.Errorf("对话轮失败：%s", reason)
	}
	if status == model.RunCanceled {
		return run.ID, fmt.Errorf("对话轮已取消：%s", canceledCause)
	}
	return run.ID, nil
}

// chatTurns converts the projection's recent operator↔commander messages into
// prompt turns, excluding the message whose event id is skipID (this round's own
// input — it is carried verbatim below the history, not twice).
func (s *Server) chatTurns(skipID string) []decider.ChatTurn {
	if s.ChatHistory == nil {
		return nil
	}
	msgs, err := s.ChatHistory()
	if err != nil {
		log.Printf("对话轮：读取最近对话失败（本轮不带历史）：%v", err)
		return nil
	}
	skip := strings.TrimSpace(skipID)
	turns := make([]decider.ChatTurn, 0, len(msgs))
	for _, m := range msgs {
		if skip != "" && strings.TrimSpace(m.EventID) == skip {
			continue
		}
		if strings.TrimSpace(m.Text) == "" {
			continue
		}
		turns = append(turns, decider.ChatTurn{
			Operator: strings.TrimSpace(m.From) == collab.OperatorID,
			Text:     m.Text,
		})
	}
	return turns
}

// chatRequest is the operator console's chat entry.
type chatRequest struct {
	Text           string `json:"text"`
	IdempotencyKey string `json:"idempotency_key"`
}

// chatRoundView is what GET /api/commander/chat answers: the current or most
// recent chat round, so the front end can reconnect its event stream.
type chatRoundView struct {
	RunID      string     `json:"run_id"`
	Purpose    string     `json:"purpose"`
	Status     string     `json:"status"`
	ExitReason string     `json:"exit_reason,omitempty"`
	StartedAt  *time.Time `json:"started_at,omitempty"`
	EndedAt    *time.Time `json:"ended_at,omitempty"`
}

// viewFromRun renders a chat round row for the wire.
func viewFromRun(run model.Run) chatRoundView {
	started := run.StartedAt
	return chatRoundView{
		RunID: run.ID, Purpose: run.Purpose, Status: run.Status,
		ExitReason: run.ExitReason, StartedAt: &started, EndedAt: run.EndedAt,
	}
}

// postCommanderChat starts one chat round. The IOA write and the round share the
// idempotency key: a retried POST returns the same run id and never starts a
// second round. The round runs in the background; the reply streams through the
// run's event stream (CommanderRoundStarted frame names it).
func (s *Server) postCommanderChat(w http.ResponseWriter, r *http.Request) {
	var req chatRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是合法 JSON", "code": "commander_chat_invalid"})
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" || len([]rune(text)) > maxDirectiveRunes {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("消息正文必须是 1–%d 字", maxDirectiveRunes), "code": "commander_chat_invalid"})
		return
	}
	key := strings.TrimSpace(req.IdempotencyKey)
	if key == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "对话必须带 idempotency_key", "code": "commander_chat_invalid"})
		return
	}
	// Idempotent retry: same key, same text → the same round. Same key with
	// different text is a conflict, never a silent swap. A key reserved while
	// its round is still starting falls through to the busy check instead of
	// returning an empty run id. The table is durable, so this holds across a
	// process restart too.
	s.loadChatKeys()
	s.chatMu.Lock()
	if entry, ok := s.chatKeys[key]; ok {
		if entry.Text != text {
			s.chatMu.Unlock()
			writeJSON(w, http.StatusConflict, map[string]any{"error": "idempotency_key 已用于另一条消息", "code": "commander_chat_idempotency_conflict"})
			return
		}
		if entry.RunID != "" {
			s.chatMu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"run_id": entry.RunID, "created": false})
			return
		}
	}
	s.chatMu.Unlock()

	// The slot is claimed before the message is written: the pause/delete gate
	// and the one-round check are the same atomic reservation the round itself
	// would take, so a refused project never records a message no round will
	// answer, and two concurrent POSTs cannot both slip past the busy check.
	if err := s.claimChatRound(); err != nil {
		if errors.Is(err, ErrChatBusy) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "commander_chat_busy"})
		} else {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "commander_chat_paused"})
		}
		return
	}
	// The message is a real IOA record like any operator send: the decision
	// round still sees it through its inbox, and it is the conversation's store.
	// The event id is deterministic on the key, so a retried write replays.
	msg, err := s.sendOutgoing(r.Context(), outgoingMessage{
		To: collab.CommanderID, From: collab.OperatorID, Kind: "chat", Text: text,
		EventID: messageEventID("chat\x00" + s.projectID() + "\x00commander\x00" + key),
	})
	if err != nil {
		s.releaseChatRound()
		s.writeOutboundError(w, err)
		return
	}
	// Reserve the key before the round starts, so a retry during the live round
	// cannot slip past the idempotency check into a second round.
	s.chatMu.Lock()
	if s.chatKeys == nil {
		s.chatKeys = make(map[string]chatEntry)
	}
	s.chatKeysSeq++
	s.chatKeys[key] = chatEntry{Text: text, Seq: s.chatKeysSeq}
	s.chatMu.Unlock()
	s.saveChatKeys()
	// Start the round with the claimed slot and the round's own prompt context:
	// the text is carried verbatim; the history excludes the just-written record
	// by its event id.
	runCh := make(chan chatStart, 1)
	go func() {
		// 4z: 这个 goroutine 走 runCommanderChat（不经 StartCommanderChat 的
		// claim/defer），槽位是 handler 在写消息前 claim 的——轮次收尾必须释放，
		// 否则 chatLive 永远为真，第一条对话之后全部 409（2026-12-16 E2E 复现）。
		defer s.releaseChatRound()
		runID, err := s.runCommanderChat(s.lifecycleContext(), text, msg.ID)
		if err != nil {
			log.Printf("commander chat: 起跑失败：%v", err)
		}
		if runID != "" {
			s.chatMu.Lock()
			if entry, ok := s.chatKeys[key]; ok && entry.Text == text {
				entry.RunID = runID
				s.chatKeys[key] = entry
			}
			s.chatMu.Unlock()
			s.saveChatKeys()
		}
		runCh <- chatStart{runID: runID, err: err}
	}()
	started := <-runCh
	if started.runID == "" {
		// 起跑失败就是失败：不回退到「最近一轮 commander-chat」的旧 run id——那会把
		// 本轮回执指向与这条消息无关的旧轮，前端接上旧流、把旧回复当本轮回答。
		// 占线与暂停按 409 回执，其余按起跑失败 500。
		if errors.Is(started.err, ErrChatBusy) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": started.err.Error(), "code": "commander_chat_busy"})
			return
		}
		if errors.Is(started.err, ErrChatPaused) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": started.err.Error(), "code": "commander_chat_paused"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "对话轮未能起跑：" + started.err.Error(), "code": "commander_chat_start_failed"})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"run_id": started.runID, "created": true, "message_id": msg.ID,
	})
}

// chatStart is the background round's answer to the POST: the run id when a
// round exists, and the refusal when it never started.
type chatStart struct {
	runID string
	err   error
}

// lifecycleContext is the project runtime's context (s.Ctx, the same one a
// report run uses): a chat round outlives the HTTP request that started it and
// dies with the project, not with the caller.
func (s *Server) lifecycleContext() context.Context {
	if s.Ctx != nil {
		return s.Ctx
	}
	return context.Background()
}

// getCommanderChat answers the current or most recent chat round.
func (s *Server) getCommanderChat(w http.ResponseWriter, _ *http.Request) {
	run, ok := s.latestChatRun()
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"run": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"run": viewFromRun(run)})
}

func (s *Server) latestChatRun() (model.Run, bool) {
	var best model.Run
	found := false
	for _, run := range s.Store.Runs() {
		if run.Purpose != "commander-chat" {
			continue
		}
		if !found || run.StartedAt.After(best.StartedAt) {
			best, found = run, true
		}
	}
	return best, found
}

// chatKeysKept caps the durable idempotency table: the newest 200 keys. A chat
// key's job is to survive a process restart between the POST and its retry, not
// to grow forever.
const chatKeysKept = 200

// chatKeysPath is the idempotency table's file. It sits beside the ledger under
// the project data directory, so it exists exactly as long as the project does.
func (s *Server) chatKeysPath() string {
	return filepath.Join(s.DataDir, "commander-chat-keys.json")
}

// loadChatKeys reads the persisted table once per process. A missing file is a
// fresh table; a corrupt one is refused loudly rather than silently replaced —
// the table guards against double rounds, and losing it must be visible.
func (s *Server) loadChatKeys() {
	s.chatMu.Lock()
	if s.chatKeysLoaded {
		s.chatMu.Unlock()
		return
	}
	s.chatKeysLoaded = true
	s.chatMu.Unlock()
	b, err := os.ReadFile(s.chatKeysPath())
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("commander chat: 读幂等表失败（重试防重不生效）：%v", err)
		}
		return
	}
	var entries map[string]chatEntry
	if err := json.Unmarshal(b, &entries); err != nil {
		log.Printf("commander chat: 幂等表损坏，拒绝加载（删除 %s 才能重置）：%v", s.chatKeysPath(), err)
		return
	}
	var maxSeq int64
	for _, e := range entries {
		if e.Seq > maxSeq {
			maxSeq = e.Seq
		}
	}
	s.chatMu.Lock()
	s.chatKeys = entries
	s.chatKeysSeq = maxSeq
	s.chatMu.Unlock()
}

// saveChatKeys persists the table after a reservation or a run-id update. A
// write failure is logged, not swallowed: the table is a retry guard, and the
// next save (the run-id update) repairs the gap.
func (s *Server) saveChatKeys() {
	s.chatMu.Lock()
	entries := make([]chatEntry, 0, len(s.chatKeys))
	for k, e := range s.chatKeys {
		e.Key = k
		entries = append(entries, e)
	}
	s.chatMu.Unlock()
	sort.Slice(entries, func(i, j int) bool { return entries[i].Seq > entries[j].Seq })
	if len(entries) > chatKeysKept {
		entries = entries[:chatKeysKept]
	}
	kept := make(map[string]chatEntry, len(entries))
	for _, e := range entries {
		kept[e.Key] = e
	}
	b, err := json.Marshal(kept)
	if err != nil {
		log.Printf("commander chat: 编码幂等表失败：%v", err)
		return
	}
	path := s.chatKeysPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		log.Printf("commander chat: 准备幂等表目录失败：%v", err)
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		log.Printf("commander chat: 写幂等表失败：%v", err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		log.Printf("commander chat: 换入幂等表失败：%v", err)
	}
}
