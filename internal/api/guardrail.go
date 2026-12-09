package api

// Guardrail (tool approval) API.
//
// Guardrail is a separate AOP namespace: a policy can hold a tool call and ask
// the operator to approve or reject it. The control plane only relays that
// question to the console and the answer back to the host — it never executes
// the tool and it never decides on its own. The whole route is operator-only:
// a harness session approving its own intercepted tool call would defeat the
// policy.
//
// Nothing here writes the ledger schema. A pending read and a resolve are run
// events in the existing journal (kind=guardrail), which is where an operator
// auditing one run already looks; a project with no live run simply has no
// journal and gets the process log instead.
//
// A made decision is written twice, each store serving one reader. The run
// journal line (kind=guardrail, action=resolve) is that single run's audit
// trail and stays where an operator auditing one run already looks. The
// project-level guardrail-records.jsonl (same append-file pattern as the
// notify delivery log) is the records page's read path: resolve appends one
// line there, and listing reads that file instead of scanning every run's
// journal — a long-lived project with few approvals must not pay a full read
// of gigabytes of journals per page view.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/chainreactors/cyber/exts/guardrail"
)

// guardrailPendingView is one pending tool call as the console renders it. The
// arguments are opaque provider JSON: they are relayed only when valid, never
// re-encoded through a guessed schema.
type guardrailPendingView struct {
	OperationID   string          `json:"operation_id"`
	CallID        string          `json:"call_id,omitempty"`
	Tool          string          `json:"tool,omitempty"`
	Kind          string          `json:"kind,omitempty"`
	Arguments     json.RawMessage `json:"arguments,omitempty"`
	ArgumentsText string          `json:"arguments_text,omitempty"`
	SessionID     string          `json:"session_id"`
	State         string          `json:"state,omitempty"`
	ExpiresAt     *time.Time      `json:"expires_at,omitempty"`
}

// guardrailSessionState is one session's read result in a fan-out response.
type guardrailSessionState struct {
	SessionID string `json:"session_id"`
	State     string `json:"state"`
	Reason    string `json:"reason,omitempty"`
	Count     int    `json:"count"`
}

// guardrailPendingResponse is the one answer of GET /api/guardrail/pending.
// State is "available" (the host answered; the list may still be empty) or
// "unavailable" (no host, no guardrail namespace, or every session read
// failed) with a reason. It is a read projection: HTTP 200 either way, like the
// tools catalogue, so the console renders a state instead of treating "no
// guardrail configured" as a failure.
type guardrailPendingResponse struct {
	State     string                  `json:"state"`
	Reason    string                  `json:"reason,omitempty"`
	CheckedAt time.Time               `json:"checked_at"`
	Attempts  int                     `json:"attempts"`
	Count     int                     `json:"count"`
	Pending   []guardrailPendingView  `json:"pending"`
	Sessions  []guardrailSessionState `json:"sessions,omitempty"`
}

// guardrailResolveResponse is the answer of POST /api/guardrail/resolve. State
// is "resolved", "failed" (the host refused: not pending / wrong session) or
// "unavailable" (no host or namespace). The action never silently succeeds.
type guardrailResolveResponse struct {
	State       string `json:"state"`
	Reason      string `json:"reason,omitempty"`
	SessionID   string `json:"session_id"`
	OperationID string `json:"operation_id"`
	Approve     bool   `json:"approve"`
	Attempts    int    `json:"attempts"`
}

// guardrailJournalEvent is one run-journal line. kind=guardrail keeps it apart
// from model/tool events while reusing the run's existing audit file. Tool and
// ArgumentsText ride only the resolve action: they are what an operator auditing
// "what was approved" needs, and they come from the pending snapshot, not from
// the host round-trip.
type guardrailJournalEvent struct {
	Kind          string    `json:"kind"`
	At            time.Time `json:"at"`
	Action        string    `json:"action"` // pending_read|pending_unavailable|resolve|resolve_failed
	SessionID     string    `json:"session_id"`
	OperationID   string    `json:"operation_id,omitempty"`
	Tool          string    `json:"tool,omitempty"`
	ArgumentsText string    `json:"arguments_text,omitempty"`
	Approve       *bool     `json:"approve,omitempty"`
	Reason        string    `json:"reason,omitempty"`
	Attempts      int       `json:"attempts,omitempty"`
	RunID         string    `json:"run_id,omitempty"`
	V             int       `json:"v,omitempty"` // stamped by runJournal.append
}

// guardrailPending handles GET /api/guardrail/pending?session=<id>. Without a
// session it reads every live run's session, which is what the inbox badge
// needs; with one it reads exactly that session (the run page).
func (s *Server) guardrailPending(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "工具审批属于操作员：会话不能读取或代为批准自己的拦截调用。",
			"code":  "operator_only",
		})
		return
	}
	session := strings.TrimSpace(r.URL.Query().Get("session"))
	sessions := []string{session}
	if session == "" {
		sessions = s.liveSessions()
	}
	resp := s.readGuardrailPending(r.Context(), sessions)
	s.noteGuardrailSnapshot(resp)
	writeJSON(w, http.StatusOK, resp)
}

// readGuardrailPending performs the bounded host reads. Every session is read
// once (no polling): a blocked turn waits for the operator, so the read either
// sees it or reports why it could not.
func (s *Server) readGuardrailPending(ctx context.Context, sessions []string) guardrailPendingResponse {
	resp := guardrailPendingResponse{Pending: []guardrailPendingView{}, CheckedAt: time.Now()}
	if len(sessions) == 0 {
		resp.State = "unavailable"
		resp.Reason = "没有正在进行中的 AOP 会话；工具审批只针对运行中的会话。"
		resp.Attempts = 1
		s.appendGuardrailJournal("", guardrailJournalEvent{
			Kind: "guardrail", At: resp.CheckedAt, Action: "pending_unavailable",
			Reason: resp.Reason, Attempts: 1,
		})
		return resp
	}
	ctx, cancel := context.WithTimeout(ctx, hostReadTimeout)
	defer cancel()
	reads := make([]guardrailSessionRead, len(sessions))
	var wg sync.WaitGroup
	for i, id := range sessions {
		wg.Add(1)
		go func(index int, sessionID string) {
			defer wg.Done()
			reads[index] = s.readGuardrailSession(ctx, sessionID)
		}(i, id)
	}
	wg.Wait()

	available := 0
	var reasons []string
	for _, read := range reads {
		state := guardrailSessionState{SessionID: read.SessionID, Count: len(read.Pending)}
		if read.Err != nil {
			state.State = "unavailable"
			state.Reason = guardrailUnavailableReason(read.Err)
			reasons = append(reasons, read.SessionID+"："+state.Reason)
			// One journal line per failed read: it is the audit trail of "the
			// control plane tried to ask and why it could not".
			s.appendGuardrailJournal(read.SessionID, guardrailJournalEvent{
				Kind: "guardrail", At: time.Now(), Action: "pending_unavailable",
				SessionID: read.SessionID, Reason: state.Reason, Attempts: 1,
			})
		} else {
			state.State = "available"
			available++
			for _, review := range read.Pending {
				resp.Pending = append(resp.Pending, guardrailPendingItem(review, read.SessionID))
			}
		}
		resp.Sessions = append(resp.Sessions, state)
		resp.Attempts++
	}
	resp.Count = len(resp.Pending)
	switch {
	case available == 0:
		resp.State = "unavailable"
		resp.Reason = strings.Join(reasons, "；")
		if len(sessions) == 1 {
			resp.Reason = reasons[0]
		}
	case available < len(reads):
		resp.State = "available"
		resp.Reason = "部分会话读取失败：" + strings.Join(reasons, "；")
	default:
		resp.State = "available"
	}
	return resp
}

type guardrailSessionRead struct {
	SessionID string
	Pending   []*guardrail.Review
	Err       error
}

// readGuardrailSession dials the node that owns the session and lists pending
// reviews. The connection is closed immediately: an approval is a management
// query, not a subscription, so no watch is left behind.
func (s *Server) readGuardrailSession(ctx context.Context, sessionID string) guardrailSessionRead {
	read := guardrailSessionRead{SessionID: sessionID}
	run, _ := s.runForSession(sessionID)
	node := run.Node
	base, token, _, ok := s.hostForNode(node)
	if !ok {
		read.Err = errNoHostLink
		return read
	}
	conn, err := aop.New(base, token).Dial(ctx)
	if err != nil {
		read.Err = fmt.Errorf("连接宿主失败：%w", err)
		return read
	}
	defer conn.Close()
	reviews, err := conn.Pending(ctx, sessionID)
	if err != nil {
		read.Err = err
		return read
	}
	read.Pending = reviews
	return read
}

func guardrailPendingItem(review *guardrail.Review, sessionID string) guardrailPendingView {
	item := guardrailPendingView{
		SessionID:   sessionID,
		OperationID: review.GetOperation().GetOperationId(),
		State:       review.GetState().String(),
	}
	if call := review.GetCall(); call != nil {
		item.CallID = call.GetId()
		item.Tool = call.GetName()
		item.Kind = call.GetKind()
	}
	if operation := review.GetOperation(); operation != nil && operation.GetOperationId() != "" {
		item.OperationID = operation.GetOperationId()
	}
	if call := review.GetCall(); call != nil && call.GetArguments() != nil {
		data := call.GetArguments().GetData()
		if len(data) > 0 {
			if json.Valid(data) {
				item.Arguments = json.RawMessage(data)
			} else {
				item.ArgumentsText = clipRunes(string(data), 2000)
			}
		}
	}
	if expires := review.GetExpiresAt(); expires != nil && expires.IsValid() {
		at := expires.AsTime()
		item.ExpiresAt = &at
	}
	return item
}

// guardrailResolve handles POST /api/guardrail/resolve. A missing approve field
// is a 400: "reject" is an explicit decision, not the zero value of an omitted
// one.
func (s *Server) guardrailResolve(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "工具审批属于操作员：会话不能批准自己的拦截调用。",
			"code":  "operator_only",
		})
		return
	}
	var in struct {
		SessionID   string `json:"session_id"`
		OperationID string `json:"operation_id"`
		Approve     *bool  `json:"approve"`
		Reason      string `json:"reason"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是 JSON：需要 session_id、operation_id、approve"})
		return
	}
	in.SessionID = strings.TrimSpace(in.SessionID)
	in.OperationID = strings.TrimSpace(in.OperationID)
	in.Reason = clipRunes(strings.TrimSpace(in.Reason), 1000)
	if in.SessionID == "" || in.OperationID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少 session_id 或 operation_id"})
		return
	}
	if in.Approve == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少 approve：true 批准，false 拒绝"})
		return
	}
	resp := s.resolveGuardrail(r.Context(), in.SessionID, in.OperationID, *in.Approve, in.Reason)
	code := http.StatusOK
	if resp.State != "resolved" {
		code = http.StatusConflict
	}
	writeJSON(w, code, resp)
}

func (s *Server) resolveGuardrail(ctx context.Context, sessionID, operationID string, approve bool, reason string) guardrailResolveResponse {
	resp := guardrailResolveResponse{
		SessionID: sessionID, OperationID: operationID, Approve: approve, Attempts: 1,
	}
	run, _ := s.runForSession(sessionID)
	base, token, _, ok := s.hostForNode(run.Node)
	if !ok {
		resp.State, resp.Reason = "unavailable", errNoHostLink.Error()
		s.appendGuardrailJournal(sessionID, guardrailJournalEvent{
			Kind: "guardrail", At: time.Now(), Action: "resolve_failed", SessionID: sessionID,
			OperationID: operationID, Approve: &approve, Reason: resp.Reason,
		})
		return resp
	}
	ctx, cancel := context.WithTimeout(ctx, hostReadTimeout)
	defer cancel()
	conn, err := aop.New(base, token).Dial(ctx)
	if err != nil {
		resp.State = "unavailable"
		resp.Reason = "连接宿主失败：" + s.redactSecrets(err.Error())
		s.appendGuardrailJournal(sessionID, guardrailJournalEvent{
			Kind: "guardrail", At: time.Now(), Action: "resolve_failed", SessionID: sessionID,
			OperationID: operationID, Approve: &approve, Reason: resp.Reason,
		})
		return resp
	}
	defer conn.Close()
	if err := conn.Resolve(ctx, sessionID, operationID, approve); err != nil {
		resp.State = "failed"
		resp.Reason = s.redactSecrets(guardrailResolveFailure(err))
		s.appendGuardrailJournal(sessionID, guardrailJournalEvent{
			Kind: "guardrail", At: time.Now(), Action: "resolve_failed", SessionID: sessionID,
			OperationID: operationID, Approve: &approve, Reason: resp.Reason,
		})
		return resp
	}
	resp.State = "resolved"
	resp.Reason = reason
	ev := guardrailJournalEvent{
		Kind: "guardrail", At: time.Now(), Action: "resolve", SessionID: sessionID,
		OperationID: operationID, Approve: &approve, Reason: reason,
	}
	// 审批过的工具名与参数文本只来自本会话最近一次待审批快照；快照缺失
	// （重启后处理积压）就留空——审计宁缺毋假。
	if item, ok := guardrailSnapshotItem(sessionID, operationID); ok {
		ev.Tool = item.Tool
		ev.ArgumentsText = guardrailArgumentsText(item)
	}
	s.appendGuardrailJournal(sessionID, ev)
	s.appendGuardrailRecord(ev)
	s.noteGuardrailResolved(sessionID)
	return resp
}

// guardrailResolveFailure translates the host's refusal without hiding it: not
// pending, expired and wrong-session are different operator problems.
func guardrailResolveFailure(err error) string {
	text := err.Error()
	lower := strings.ToLower(text)
	switch {
	case aop.IsConnectNotFound(err), strings.Contains(lower, "not_found"), strings.Contains(lower, "not found"):
		return "宿主没有这个待审批项（可能已过期、已由别处处理，或 session 不匹配）：" + text
	case strings.Contains(lower, "unsupported"):
		return "宿主未启用工具审批（guardrail/JEV）：" + text
	default:
		return "宿主拒绝这次审批：" + text
	}
}

// guardrailUnavailableReason classifies a failed pending read for the console:
// "no JEV" and "host down" need different operator actions.
func guardrailUnavailableReason(err error) string {
	if errors.Is(err, errNoHostLink) {
		return err.Error()
	}
	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lower, "unsupported"), strings.Contains(lower, "unknown namespace"),
		strings.Contains(lower, "guardrail namespace"):
		return "宿主没有启用工具审批（guardrail/JEV）：AOP guardrail 命名空间不可用，请在 guardrail 配置 provider=jev 后重启宿主。"
	case strings.Contains(lower, "not_found"), strings.Contains(lower, "not found"):
		return "宿主没有这个会话（可能已结束）：" + err.Error()
	default:
		return "读取待审批项失败：" + err.Error()
	}
}

// appendGuardrailJournal records one attempt in the owning run's journal. A
// session without a live run has no journal (the run already settled): that is
// the process log's business, not an error the operator should see twice.
func (s *Server) appendGuardrailJournal(sessionID string, ev guardrailJournalEvent) {
	run, ok := s.runForSession(sessionID)
	if !ok {
		log.Printf("guardrail: %s session=%s reason=%s", ev.Action, sessionID, ev.Reason)
		return
	}
	ev.RunID = run.ID
	if err := s.appendEvent(run.ID, ev); err != nil && !errors.Is(err, errNoJournal) {
		log.Printf("run %s: 写 guardrail 事件失败：%v", run.ID, err)
	}
}

// noteGuardrailSnapshot keeps the last pending read for the operator inbox
// projection. The inbox is a local read: it never dials the host itself, so a
// console poll does not turn into N AOP reads per page.
func (s *Server) noteGuardrailSnapshot(resp guardrailPendingResponse) {
	s.guardrailMu.Lock()
	defer s.guardrailMu.Unlock()
	s.guardrailAt = resp.CheckedAt
	s.guardrailState = resp.State
	s.guardrailReason = resp.Reason
	if s.guardrailCounts == nil {
		s.guardrailCounts = map[string]int{}
	}
	for _, read := range resp.Sessions {
		count := read.Count
		if read.State != "available" {
			count = 0
		}
		if count > 0 {
			s.guardrailCounts[read.SessionID] = count
		} else {
			delete(s.guardrailCounts, read.SessionID)
		}
	}
	noteGuardrailPendingViews(resp)
}

// guardrailPendingMemo keeps, per session, the pending views of that session's
// most recent pending read. A resolve needs the tool name and arguments text for
// its journal line, and the host round-trip does not carry them back — the
// snapshot taken by the operator's last pending read is the only source. Whole
// per-session lists are replaced on every read, so a re-read naturally drops
// stale operations; after a restart the memo is empty and the fields stay
// blank. Package-level like autoResumeState: this is read-projection state, not
// scheduling state, and sessions are few.
var guardrailPendingMemo = struct {
	mu        sync.Mutex
	bySession map[string][]guardrailPendingView
}{bySession: map[string][]guardrailPendingView{}}

// noteGuardrailPendingViews replaces the memo for every session the read saw.
// Sessions absent from this read keep their previous snapshot: a single-session
// read must not erase what the operator last saw elsewhere.
func noteGuardrailPendingViews(resp guardrailPendingResponse) {
	grouped := map[string][]guardrailPendingView{}
	for _, item := range resp.Pending {
		grouped[item.SessionID] = append(grouped[item.SessionID], item)
	}
	if len(grouped) == 0 {
		return
	}
	guardrailPendingMemo.mu.Lock()
	defer guardrailPendingMemo.mu.Unlock()
	for sessionID, items := range grouped {
		guardrailPendingMemo.bySession[sessionID] = items
	}
}

// guardrailSnapshotItem looks up one operation in the session's last pending
// read. ok=false means no snapshot knows this operation; callers journal the
// decision without tool/arguments rather than guessing.
func guardrailSnapshotItem(sessionID, operationID string) (guardrailPendingView, bool) {
	guardrailPendingMemo.mu.Lock()
	defer guardrailPendingMemo.mu.Unlock()
	for _, item := range guardrailPendingMemo.bySession[sessionID] {
		if item.OperationID == operationID {
			return item, true
		}
	}
	return guardrailPendingView{}, false
}

// guardrailArgumentsText returns the snapshot item's arguments as one text: the
// clipped non-JSON form when the host sent one, otherwise the verbatim JSON
// body (also clipped). The journal line and the records endpoint render this
// text, so both argument shapes stay auditable in the same field.
func guardrailArgumentsText(item guardrailPendingView) string {
	if item.ArgumentsText != "" {
		return clipRunes(item.ArgumentsText, 2000)
	}
	if len(item.Arguments) > 0 {
		return clipRunes(string(item.Arguments), 2000)
	}
	return ""
}

// noteGuardrailResolved drops one resolved operation from the cached count. The
// host is the authority; this only keeps the inbox badge from staying stale
// until the next pending read.
func (s *Server) noteGuardrailResolved(sessionID string) {
	s.guardrailMu.Lock()
	defer s.guardrailMu.Unlock()
	if s.guardrailCounts == nil {
		return
	}
	if count := s.guardrailCounts[sessionID]; count > 1 {
		s.guardrailCounts[sessionID] = count - 1
	} else {
		delete(s.guardrailCounts, sessionID)
	}
}

// guardrailInboxView is the read-only projection operatorInbox merges. State is
// "never_checked" until the console has called the pending endpoint at least
// once; Pending is a count, not the list (the run page owns the details).
func (s *Server) guardrailInboxView() operatorInboxGuardrail {
	s.guardrailMu.Lock()
	defer s.guardrailMu.Unlock()
	view := operatorInboxGuardrail{
		State:    s.guardrailState,
		Reason:   s.guardrailReason,
		Count:    totalGuardrailCounts(s.guardrailCounts),
		Sessions: map[string]int{},
	}
	for sessionID, count := range s.guardrailCounts {
		view.Sessions[sessionID] = count
	}
	if view.State == "" {
		view.State = "never_checked"
		view.Reason = "还没有发起工具审批查询；打开运行页或刷新审批卡片后会更新。"
	}
	if !s.guardrailAt.IsZero() {
		at := s.guardrailAt
		view.CheckedAt = &at
	}
	return view
}

func totalGuardrailCounts(counts map[string]int) int {
	total := 0
	for _, count := range counts {
		total += count
	}
	return total
}

// guardrailRecordView is one already-made decision as the records endpoint
// returns it. Tool and ArgumentsText are whatever the resolve line journaled —
// empty on decisions made without a pending snapshot (e.g. after a restart);
// this view relays the audit verbatim, it does not reconstruct.
type guardrailRecordView struct {
	Time          time.Time `json:"time"`
	RunID         string    `json:"run_id"`
	SessionID     string    `json:"session_id"`
	OperationID   string    `json:"operation_id,omitempty"`
	Tool          string    `json:"tool,omitempty"`
	ArgumentsText string    `json:"arguments_text,omitempty"`
	Approve       bool      `json:"approve"`
	Reason        string    `json:"reason,omitempty"`
}

const (
	guardrailRecordsDefaultLimit = 50
	guardrailRecordsMaxLimit     = 200
	// guardrailRecordsFile is the appended decision index in the project dir,
	// one JSON object per line, written under guardrailRecordsMu. Same pattern
	// as the project-level notify delivery log: append is O(1) and a crash can
	// only lose the trailing half-line, never corrupt earlier records.
	guardrailRecordsFile    = "guardrail-records.jsonl"
	guardrailRecordsVersion = 1
)

// guardrailRecordsMu serializes appends to every project's records file. The
// file is the records page's only read path, so a torn interleaving of two
// concurrent decisions would be a corrupted page, not just a rare cosmetic.
var guardrailRecordsMu sync.Mutex

// guardrailRecordLine is one line of guardrail-records.jsonl. V marks the
// line format; readers skip lines whose version differs instead of guessing.
type guardrailRecordLine struct {
	V             int       `json:"v"`
	Time          time.Time `json:"time"`
	RunID         string    `json:"run_id"`
	SessionID     string    `json:"session_id"`
	OperationID   string    `json:"operation_id,omitempty"`
	Tool          string    `json:"tool,omitempty"`
	ArgumentsText string    `json:"arguments_text,omitempty"`
	Approve       bool      `json:"approve"`
	Reason        string    `json:"reason,omitempty"`
}

// guardrailRecordsLimit parses the ?limit parameter. An absent limit is the
// default page; a value that is present must be a positive integer — a
// malformed or non-positive one is the caller's error and is reported, not
// swapped for a default. Anything above the cap is clipped: the cap is the
// only defense against "someone asked for the whole history" on an instance
// with years of runs.
func guardrailRecordsLimit(raw string) (int, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return guardrailRecordsDefaultLimit, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("limit 必须是正整数，收到 %q", raw)
	}
	return min(n, guardrailRecordsMaxLimit), nil
}

// guardrailRecords handles GET /api/guardrail/records?limit=50: the decisions
// already made in this project, newest first. The source is the project's
// appended index file, never a scan of the run journals: a long-lived project
// with few approvals must not read gigabytes of journals per page view.
func (s *Server) guardrailRecords(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "审批记录属于操作员：会话不能读取审批历史。",
			"code":  "operator_only",
		})
		return
	}
	limit, err := guardrailRecordsLimit(r.URL.Query().Get("limit"))
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	records, hasMore := s.readGuardrailRecords(limit)
	writeJSON(w, http.StatusOK, map[string]any{"records": records, "has_more": hasMore})
}

// guardrailRecordsPath is the project-level index file. The project dir is the
// same DataDir the run journals live under; deleting the project removes the
// index with it.
func (s *Server) guardrailRecordsPath() string {
	return filepath.Join(s.DataDir, guardrailRecordsFile)
}

// appendGuardrailRecord adds one decision line to the project index. The run
// journal line is already written by the caller: this file is the records
// page's index, so a write failure must not fail the resolve — but it must not
// be silent either, because every line missing here is a decision the records
// page will never show.
func (s *Server) appendGuardrailRecord(ev guardrailJournalEvent) {
	line, err := json.Marshal(guardrailRecordLine{
		V: guardrailRecordsVersion, Time: ev.At, RunID: ev.RunID,
		SessionID: ev.SessionID, OperationID: ev.OperationID,
		Tool: ev.Tool, ArgumentsText: ev.ArgumentsText,
		Approve: ev.Approve != nil && *ev.Approve, Reason: ev.Reason,
	})
	if err != nil {
		log.Printf("审批记录序列化失败：%v", err)
		return
	}
	guardrailRecordsMu.Lock()
	defer guardrailRecordsMu.Unlock()
	f, err := os.OpenFile(s.guardrailRecordsPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		log.Printf("追加审批记录失败：%v", err)
		return
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		log.Printf("追加审批记录失败：%v", err)
	}
}

// readGuardrailRecords returns the newest limit decisions from the index file
// plus whether older ones exist. The file is appended oldest-first, so "newest
// first" is the tail taken in reverse. Unparseable or wrong-version lines are
// skipped with one log line each: a damaged line must not blank the whole
// page, and the surviving lines still answer "what was decided". A missing
// file is a project with no decisions yet, not an error.
func (s *Server) readGuardrailRecords(limit int) ([]guardrailRecordView, bool) {
	f, err := os.Open(s.guardrailRecordsPath())
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("读取审批记录失败：%v", err)
		}
		return []guardrailRecordView{}, false
	}
	defer f.Close()
	var all []guardrailRecordView
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		trimmed := strings.TrimSpace(sc.Text())
		if trimmed == "" {
			continue
		}
		var line guardrailRecordLine
		if json.Unmarshal([]byte(trimmed), &line) != nil || line.V != guardrailRecordsVersion {
			log.Printf("guardrail-records.jsonl：跳过坏行（解析失败或版本不符）")
			continue
		}
		all = append(all, guardrailRecordView{
			Time: line.Time, RunID: line.RunID, SessionID: line.SessionID,
			OperationID: line.OperationID, Tool: line.Tool,
			ArgumentsText: line.ArgumentsText,
			Approve:       line.Approve, Reason: line.Reason,
		})
	}
	hasMore := len(all) > limit
	if hasMore {
		all = all[len(all)-limit:]
	}
	slices.Reverse(all)
	return all, hasMore
}
