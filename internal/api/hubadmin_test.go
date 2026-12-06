package api

// The Hub admin face: session roster, guarded delete, host status and the
// Hub UI entry. All four are operator-only (a harness session gets 403: the
// Hub token equals the local shell). The fake hub here answers the same
// Connect JSON documents the real one does; its request bodies are asserted
// because the harness validates proto field names strictly.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// hubExec is the node registry of newBindingServer with the local endpoint
// repointed at the fake hub.
type hubExec struct {
	nodeExec
	base string
}

func (h hubExec) TerminalEndpoint(id string) (baseURL, token, agent string, ok bool) {
	switch id {
	case "local":
		return h.base, "tok", "local", true
	case "lab":
		return "http://10.0.0.7:18766", "tok", "local", true
	}
	return "", "", "", false
}

// bareExec has no AOP endpoint at all: the no-Hub case.
type bareExec struct{}

func (bareExec) Name() string { return "bare" }

func (bareExec) Run(context.Context, executor.Request, func(executor.Event)) (executor.Result, error) {
	return executor.Result{}, nil
}

// fakeHub answers canned Connect JSON by method suffix and records the last
// request document per method.
type fakeHub struct {
	mu      sync.Mutex
	bodies  map[string]map[string]any
	routes  map[string]fakeHubRoute
	server  *httptest.Server
	missing bool // set by tests that closed the server to simulate a dead host
}

type fakeHubRoute struct {
	status int
	body   string
}

func newFakeHub(t *testing.T, routes map[string]fakeHubRoute) *fakeHub {
	t.Helper()
	h := &fakeHub{bodies: map[string]map[string]any{}, routes: routes}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		h.bodies[r.URL.Path] = body
		h.mu.Unlock()
		for suffix, route := range routes {
			if strings.HasSuffix(r.URL.Path, suffix) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(route.status)
				_, _ = w.Write([]byte(route.body))
				return
			}
		}
		http.NotFound(w, r)
	})
	h.server = httptest.NewServer(mux)
	t.Cleanup(h.server.Close)
	return h
}

func (h *fakeHub) body(method string) map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.bodies["/cyber.rpc.chat.SessionService/"+method]
}

func (h *fakeHub) url() string {
	if h.missing {
		return "http://127.0.0.1:1"
	}
	return h.server.URL
}

func newHubServer(t *testing.T, hub *fakeHub) (*Server, *struct{}) {
	t.Helper()
	s, _ := newBindingServer(t)
	s.Exec = hubExec{base: hub.url()}
	return s, nil
}

func requestVia(t *testing.T, s *Server, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	return call(t, s, method, path, body)
}

func TestHubAdminIsOperatorOnly(t *testing.T) {
	hub := newFakeHub(t, map[string]fakeHubRoute{
		"ListSessions": {200, `{"sessions":[]}`},
		"GetStatus":    {200, `{"status":{"version":"v1"}}`},
	})
	s, _ := newHubServer(t, hub)
	paths := []struct{ method, path string }{
		{http.MethodGet, "/api/hub/sessions"},
		{http.MethodDelete, "/api/hub/sessions/sess-1"},
		{http.MethodGet, "/api/hub/status"},
		{http.MethodGet, "/api/hub/app"},
	}
	for _, p := range paths {
		req := httptest.NewRequest(p.method, p.path, nil)
		req = req.WithContext(WithAgentSurface(req.Context()))
		w := httptest.NewRecorder()
		mux := http.NewServeMux()
		s.Register(mux)
		mux.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s = %d %s, want 403", p.method, p.path, w.Code, w.Body.String())
		}
	}
}

// The roster labels what this project's ledger knows: a session with runs here
// is attributed (with its runs), one without is honestly unknown — it may
// belong to another project or to no project at all.
func TestHubSessionsCarryProjectAttribution(t *testing.T) {
	hub := newFakeHub(t, map[string]fakeHubRoute{
		"ListSessions": {200, `{"sessions":[
			{"session":{"id":"sess-1","state":"open","nodeId":"local","title":"侦察"},"agentName":"cyber-scan","createdAt":"2026-12-05T02:00:00Z","updatedAt":"2026-12-05T03:00:00Z"},
			{"session":{"id":"sess-2","state":"closed","nodeId":"lab","title":"别人项目的"},"archived":true}
		],"nextCursor":"sess-2"}`},
	})
	s, _ := newHubServer(t, hub)
	p := s.Project
	in, err := p.Store.CreateIntent(model.Intent{Title: "查一遍", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	live, err := p.Store.AddRun(model.Run{IntentID: in.ID, Node: "local", SessionID: "sess-1"})
	if err != nil {
		t.Fatal(err)
	}
	finished, err := p.Store.AddRun(model.Run{IntentID: in.ID, Node: "local", SessionID: "sess-1"})
	if err != nil {
		t.Fatal(err)
	}
	finished, err = p.Store.UpdateRun(finished.ID, func(r *model.Run) { r.Status = model.RunDone })
	if err != nil {
		t.Fatal(err)
	}

	w := requestVia(t, s, http.MethodGet, "/api/hub/sessions?after_cursor=sess-0&limit=50&include_closed=1", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list = %d %s", w.Code, w.Body.String())
	}
	if req := hub.body("ListSessions"); req["afterCursor"] != "sess-0" || req["limit"] != float64(50) || req["includeClosed"] != true {
		t.Fatalf("hub request = %v", req)
	}
	var resp struct {
		Sessions []struct {
			ID          string `json:"id"`
			State       string `json:"state"`
			NodeID      string `json:"node_id"`
			Title       string `json:"title"`
			AgentName   string `json:"agent_name"`
			Archived    bool   `json:"archived"`
			Attribution string `json:"attribution"`
			Running     bool   `json:"running"`
			Runs        []struct {
				RunID    string `json:"run_id"`
				IntentID string `json:"intent_id"`
				Status   string `json:"status"`
			} `json:"runs"`
		} `json:"sessions"`
		NextCursor string `json:"next_cursor"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.NextCursor != "sess-2" || len(resp.Sessions) != 2 {
		t.Fatalf("resp = %+v", resp)
	}
	first := resp.Sessions[0]
	if first.ID != "sess-1" || first.Attribution != "project" || !first.Running || len(first.Runs) != 2 {
		t.Fatalf("attributed session = %+v", first)
	}
	if first.Runs[0].RunID == first.Runs[1].RunID || first.Runs[0].IntentID != in.ID {
		t.Fatalf("runs = %+v", first.Runs)
	}
	if live.Status != model.RunRunning || finished.Status != model.RunDone {
		t.Fatalf("run rows drifted: %s %s", live.Status, finished.Status)
	}
	second := resp.Sessions[1]
	if second.Attribution != "unknown" || second.Running || len(second.Runs) != 0 {
		t.Fatalf("unknown session = %+v", second)
	}
}

// The guard: a session with a live run in this project is refused before the
// hub is asked at all — the hub has no notion of the ledger's runs.
func TestHubDeleteGuardRefusesRunningSession(t *testing.T) {
	deleteRoute := fakeHubRoute{200, `{"requestId":"x","accepted":{"id":"sess-1","state":"deleted"}}`}
	hub := newFakeHub(t, map[string]fakeHubRoute{"DeleteSession": deleteRoute})
	s, _ := newHubServer(t, hub)
	p := s.Project
	in, err := p.Store.CreateIntent(model.Intent{Title: "在跑", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.AddRun(model.Run{IntentID: in.ID, Node: "local", SessionID: "sess-1"}); err != nil {
		t.Fatal(err)
	}

	w := requestVia(t, s, http.MethodDelete, "/api/hub/sessions/sess-1", nil)
	if w.Code != http.StatusConflict {
		t.Fatalf("guarded delete = %d %s", w.Code, w.Body.String())
	}
	var body struct {
		Code string `json:"code"`
		Runs []struct {
			RunID string `json:"run_id"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Code != "session_run_running" || len(body.Runs) != 1 {
		t.Fatalf("body = %+v", body)
	}
	if hub.body("DeleteSession") != nil {
		t.Fatal("hub was asked despite the live run")
	}

	// Settle the run: the same delete now goes through to the hub.
	if _, err := p.Store.UpdateRun(body.Runs[0].RunID, func(r *model.Run) { r.Status = model.RunDone }); err != nil {
		t.Fatal(err)
	}
	w = requestVia(t, s, http.MethodDelete, "/api/hub/sessions/sess-1", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("released delete = %d %s", w.Code, w.Body.String())
	}
	req := hub.body("DeleteSession")
	if req["sessionId"] != "sess-1" || req["requestId"] == "" {
		t.Fatalf("hub request = %v", req)
	}
	var deleted struct {
		Deleted   bool   `json:"deleted"`
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &deleted); err != nil {
		t.Fatal(err)
	}
	if !deleted.Deleted || deleted.SessionID != "sess-1" {
		t.Fatalf("deleted = %+v", deleted)
	}
}

// A session the hub no longer knows is a stale row, not a server error.
func TestHubDeleteMapsHostNotFound(t *testing.T) {
	hub := newFakeHub(t, map[string]fakeHubRoute{
		"DeleteSession": {200, `{"requestId":"x","rejected":{"code":"NOT_FOUND","message":"session not found"}}`},
	})
	s, _ := newHubServer(t, hub)
	w := requestVia(t, s, http.MethodDelete, "/api/hub/sessions/gone", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("stale delete = %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "hub_session_missing") {
		t.Fatalf("body = %s", w.Body.String())
	}
}

func TestHubStatusReadsSelfReport(t *testing.T) {
	hub := newFakeHub(t, map[string]fakeHubRoute{
		"GetStatus": {200, `{"status":{"version":"v0.9.4","llmAvailable":true,"llmProvider":"openai","llmModel":"gpt-x","llmApiKeyConfigured":true,"configPath":"/home/o/.cyber/cyber.yaml","configLoaded":true,"agents":2}}`},
	})
	s, _ := newHubServer(t, hub)
	w := requestVia(t, s, http.MethodGet, "/api/hub/status", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d %s", w.Code, w.Body.String())
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{
		"version": "v0.9.4", "llm_available": true, "llm_provider": "openai", "llm_model": "gpt-x",
		"llm_api_key_configured": true, "config_path": "/home/o/.cyber/cyber.yaml", "config_loaded": true, "agents": float64(2),
	} {
		if body[key] != want {
			t.Fatalf("%s = %v, want %v", key, body[key], want)
		}
	}
}

// A dead host is reported as an unreachable host, not as "model unavailable".
func TestHubStatusReportsUnreachableHost(t *testing.T) {
	hub := newFakeHub(t, map[string]fakeHubRoute{"GetStatus": {200, `{}`}})
	hub.missing = true
	s, _ := newHubServer(t, hub)
	w := requestVia(t, s, http.MethodGet, "/api/hub/status", nil)
	if w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "host_read_failed") {
		t.Fatalf("dead host = %d %s", w.Code, w.Body.String())
	}
}

func TestHubEntryHandsTokenToOperatorOnly(t *testing.T) {
	hub := newFakeHub(t, nil)
	s, _ := newHubServer(t, hub)
	w := requestVia(t, s, http.MethodGet, "/api/hub/app", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("entry = %d %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("entry must not be cached: %v", w.Header())
	}
	var body struct {
		BaseURL string `json:"base_url"`
		Token   string `json:"token"`
		Login   string `json:"login"`
		Note    string `json:"note"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.BaseURL != hub.server.URL || body.Token != "tok" {
		t.Fatalf("entry = %+v", body)
	}
	// The Hub UI logs in through a form (POST /api/auth/login), not the URL:
	// the answer says so, so the console shows a reveal/copy control instead of
	// implying the link carries the credential.
	if body.Login != "form" || body.Note == "" {
		t.Fatalf("login shape = %+v", body)
	}

	s.Exec = bareExec{}
	w = requestVia(t, s, http.MethodGet, "/api/hub/app", nil)
	if w.Code != http.StatusConflict {
		t.Fatalf("no hub = %d %s", w.Code, w.Body.String())
	}
}
