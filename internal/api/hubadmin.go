package api

// The Hub admin face: the host's session roster, one guarded delete, the
// host's self-report and the Hub UI entry. The Hub serves sessions of every
// project on this instance, but the ledger this server reads is one project's,
// so attribution is honest about that: a session with runs here names them,
// one without is marked unknown and left to the operator's judgement.
//
// All four endpoints are operator-only, answered 403 to a harness session:
// the Hub access token equals a shell on this machine, and the entry endpoint
// hands it out verbatim (no-store). The delete guard refuses while a live run
// of this project still points at the session — the Hub cannot see the
// ledger's runs, so the control plane checks before proxying.

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// hubOperatorOnly is the one gate for the four /api/hub surfaces. Same shape
// as setNodes: a harness session (commander or executor) is refused 403.
func hubOperatorOnly(w http.ResponseWriter, r *http.Request) bool {
	if harnessSession(r) {
		writeErr(w, http.StatusForbidden, "Hub 管理只对操作员开放：Hub 访问令牌等于本机 shell")
		return false
	}
	return true
}

// hubLocalHost resolves the local Hub's Connect endpoint. The roster, the
// status and the entry are host-level: they always talk to this instance's
// own Hub, never to a run's node.
func (s *Server) hubLocalHost() (base, token string, ok bool) {
	tn, isTerminal := s.Exec.(executor.TerminalNode)
	if !isTerminal {
		return "", "", false
	}
	base, token, _, ok = tn.TerminalEndpoint(s.localNode())
	return base, token, ok
}

// hubSessionRuns collects this project's ledger rows that point at one native
// session (a session can be continued by several runs over time).
func (s *Server) hubSessionRuns(sessionID string) []model.Run {
	if s.Store == nil {
		return nil
	}
	var out []model.Run
	for _, run := range s.Store.Runs() {
		if run.SessionID == sessionID {
			out = append(out, run)
		}
	}
	return out
}

type hubRunRef struct {
	RunID    string `json:"run_id"`
	IntentID string `json:"intent_id"`
	Status   string `json:"status"`
}

type hubSessionView struct {
	ID       string `json:"id"`
	State    string `json:"state,omitempty"`
	NodeID   string `json:"node_id,omitempty"`
	Title    string `json:"title,omitempty"`
	Agent    string `json:"agent_name,omitempty"`
	Archived bool   `json:"archived,omitempty"`
	// CreatedAt/UpdatedAt are the host's own timestamps; absent stays absent.
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	// Attribution says what this project's ledger knows: "project" (Runs below)
	// or "unknown" — another project's session, or one no run ever claimed.
	Attribution string      `json:"attribution"`
	Running     bool        `json:"running"`
	Runs        []hubRunRef `json:"runs"`
}

// hubSessions is GET /api/hub/sessions. Pagination follows the host's
// ListSessions (after_cursor / limit / include_closed); the console relays
// next_cursor back as after_cursor for the next page.
func (s *Server) hubSessions(w http.ResponseWriter, r *http.Request) {
	if !hubOperatorOnly(w, r) {
		return
	}
	base, token, ok := s.hubLocalHost()
	if !ok {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "没有本机 Hub", "code": "no_hub"})
		return
	}
	query := r.URL.Query()
	limit, _ := strconv.Atoi(query.Get("limit"))
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	ctx, cancel := context.WithTimeout(r.Context(), hostReadTimeout)
	defer cancel()
	page, err := aop.New(base, token).HubSessions(ctx, aop.HubSessionsQuery{
		AfterCursor:   query.Get("after_cursor"),
		Limit:         limit,
		IncludeClosed: boolParam(query.Get("include_closed")),
		Search:        query.Get("search"),
	})
	if err != nil {
		s.writeHubReadError(w, err, "读取 Hub 会话列表失败")
		return
	}
	runsBySession := map[string][]model.Run{}
	if s.Store != nil {
		for _, run := range s.Store.Runs() {
			if run.SessionID != "" {
				runsBySession[run.SessionID] = append(runsBySession[run.SessionID], run)
			}
		}
	}
	sessions := make([]hubSessionView, 0, len(page.Sessions))
	for _, session := range page.Sessions {
		runs := runsBySession[session.ID]
		view := hubSessionView{
			ID: session.ID, State: session.State, NodeID: session.NodeID, Title: session.Title,
			Agent: session.AgentName, Archived: session.Archived,
			CreatedAt: formatHubTime(session.CreatedAt),
			UpdatedAt: formatHubTime(session.UpdatedAt),
			Runs:      make([]hubRunRef, 0, len(runs)),
		}
		for _, run := range runs {
			view.Runs = append(view.Runs, hubRunRef{RunID: run.ID, IntentID: run.IntentID, Status: run.Status})
			if run.Status == model.RunRunning {
				view.Running = true
			}
		}
		if len(runs) > 0 {
			view.Attribution = "project"
		} else {
			view.Attribution = "unknown"
		}
		sessions = append(sessions, view)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sessions":    sessions,
		"next_cursor": page.NextCursor,
		"source":      "aop.ListSessions",
	})
}

// hubSessionDelete is DELETE /api/hub/sessions/{id}. A live run of this
// project pointing at the session refuses the delete with 409
// session_run_running; the operator stops the run first. The request id is
// derived from the session id, so a retry after a lost response replays the
// host's receipt instead of deleting twice.
func (s *Server) hubSessionDelete(w http.ResponseWriter, r *http.Request) {
	if !hubOperatorOnly(w, r) {
		return
	}
	sessionID := strings.TrimSpace(r.PathValue("id"))
	if sessionID == "" {
		writeErr(w, http.StatusBadRequest, "缺少会话 id")
		return
	}
	live := []hubRunRef{}
	for _, run := range s.hubSessionRuns(sessionID) {
		if run.Status == model.RunRunning {
			live = append(live, hubRunRef{RunID: run.ID, IntentID: run.IntentID, Status: run.Status})
		}
	}
	if len(live) > 0 {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "这个会话还有未结束的运行指向它，先停掉对应运行再删除。",
			"code":  "session_run_running",
			"runs":  live,
		})
		return
	}
	base, token, ok := s.hubLocalHost()
	if !ok {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "没有本机 Hub", "code": "no_hub"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), hostReadTimeout)
	defer cancel()
	outcome, err := aop.New(base, token).HubDeleteSession(ctx, "zrcin-hubdel-"+sessionID, sessionID)
	if err != nil {
		if aop.IsConnectNotFound(err) {
			writeJSON(w, http.StatusNotFound, map[string]any{
				"error": "Hub 上没有这个会话（列表可能已过期）：" + s.redactSecrets(err.Error()),
				"code":  "hub_session_missing",
			})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error": "删除 Hub 会话失败：" + s.redactSecrets(err.Error()),
			"code":  "hub_delete_failed",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted":    outcome.Accepted,
		"session_id": outcome.SessionID,
		"request_id": outcome.RequestID,
		"source":     "aop.DeleteSession",
	})
}

type hubStatusView struct {
	Version         string `json:"version,omitempty"`
	LLMAvailable    bool   `json:"llm_available"`
	LLMProvider     string `json:"llm_provider,omitempty"`
	LLMModel        string `json:"llm_model,omitempty"`
	LLMAPIKeyLoaded bool   `json:"llm_api_key_configured"`
	ConfigPath      string `json:"config_path,omitempty"`
	ConfigLoaded    bool   `json:"config_loaded"`
	Agents          uint32 `json:"agents"`
	ServerURL       string `json:"server_url,omitempty"`
}

// hubStatus is GET /api/hub/status: the Hub's self-report. "模型当前能不能用"
// is the host's own answer (llm_available), not this control plane's guess.
func (s *Server) hubStatus(w http.ResponseWriter, r *http.Request) {
	if !hubOperatorOnly(w, r) {
		return
	}
	base, token, ok := s.hubLocalHost()
	if !ok {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "没有本机 Hub", "code": "no_hub"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), hostReadTimeout)
	defer cancel()
	status, err := aop.New(base, token).HubStatus(ctx)
	if err != nil {
		s.writeHubReadError(w, err, "读取 Hub 状态失败")
		return
	}
	writeJSON(w, http.StatusOK, hubStatusView{
		Version: status.Version, LLMAvailable: status.LLMAvailable,
		LLMProvider: status.LLMProvider, LLMModel: status.LLMModel,
		LLMAPIKeyLoaded: status.LLMAPIKeyConfigured,
		ConfigPath:      status.ConfigPath, ConfigLoaded: status.ConfigLoaded,
		Agents:    status.Agents,
		ServerURL: status.ServerURL,
	})
}

// hubApp is GET /api/hub/app: the Hub's own web UI. Its login is a form
// (POST /api/auth/login sets the cookie) — the address alone does not carry
// the credential — so the answer ships the base URL and the token separately
// and the console pairs them with a reveal/copy control. no-store, like the
// join endpoint: the token equals a shell on this machine.
func (s *Server) hubApp(w http.ResponseWriter, r *http.Request) {
	if !hubOperatorOnly(w, r) {
		return
	}
	base, token, ok := s.hubLocalHost()
	if !ok {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "没有本机 Hub", "code": "no_hub"})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"base_url": base,
		"token":    token,
		"login":    "form",
		"note":     "Hub 访问令牌等于本机 shell：只在这里显示和复制，粘贴进 Hub 界面的登录框。",
	})
}

// writeHubReadError reports a failed host read. The host's own rejection keeps
// its code in the message; a transport failure says the host is unreachable.
// Never "empty list" — that would read as an answer.
func (s *Server) writeHubReadError(w http.ResponseWriter, err error, what string) {
	var ce *aop.ConnectError
	if errors.As(err, &ce) {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":     what + "：" + s.redactSecrets(err.Error()),
			"code":      "hub_rejected",
			"host_code": ce.Code,
		})
		return
	}
	writeJSON(w, http.StatusBadGateway, map[string]any{
		"error": what + "：" + s.redactSecrets(err.Error()),
		"code":  "host_read_failed",
	})
}

func formatHubTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func boolParam(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes":
		return true
	}
	return false
}
