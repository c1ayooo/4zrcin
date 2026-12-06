package api

// The subagent-ops face: one run-scoped list of the harness session's live
// native subagents, and one operator-only stop. The fake hub here answers the
// 4zsubagentops namespace exactly the way the node does (a namespace
// ProtocolMessage in the reply envelope, a core ProtocolError on refusal).

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
	"github.com/c1ayooo/4zrcin/internal/ws"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/chainreactors/cyber/aop"
	subagentops "github.com/chainreactors/cyber/exts/4zsubagentops"
)

// subagentHub is a minimal AOP application server for the 4zsubagentops
// namespace. It records the parent session of every request it answers.
type subagentHub struct {
	t       *testing.T
	refuse  bool
	mu      sync.Mutex
	parents []string
	kills   []*subagentops.KillRequest
}

func (h *subagentHub) handler(w http.ResponseWriter, r *http.Request) {
	conn, err := ws.Upgrade(w, r)
	if err != nil {
		return
	}
	defer conn.Close()
	for {
		raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var env pb.Envelope
		if proto.Unmarshal(raw, &env) != nil || env.Payload == nil {
			continue
		}
		var msg subagentops.ProtocolMessage
		if env.Payload.UnmarshalTo(&msg) != nil {
			continue
		}
		if list := msg.GetList(); list != nil {
			h.mu.Lock()
			h.parents = append(h.parents, list.GetSessionId())
			h.mu.Unlock()
			h.reply(conn, env.Id, &subagentops.ProtocolMessage{Message: &subagentops.ProtocolMessage_Instances{
				Instances: &subagentops.ListResponse{Instances: []*subagentops.Instance{
					{
						SessionId: "child-1", Label: "后台侦察", Type: "researcher", Mode: "async",
						StartedAt: timestamppb.New(time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC)), Status: "running",
					},
					{SessionId: "child-2", Label: "补证据", Type: "", Mode: "fork", Status: "running"},
				}},
			}})
			continue
		}
		kill := msg.GetKill()
		if kill == nil {
			continue
		}
		h.mu.Lock()
		h.parents = append(h.parents, kill.GetParentSessionId())
		h.kills = append(h.kills, kill)
		refused := h.refuse
		h.mu.Unlock()
		if refused {
			h.replyError(conn, env.Id, "SUBAGENT_OPS_REFUSED", "instance not running")
			continue
		}
		h.reply(conn, env.Id, &subagentops.ProtocolMessage{Message: &subagentops.ProtocolMessage_Killed{
			Killed: &subagentops.KillResponse{SessionId: kill.GetSessionId()},
		}})
	}
}

func (h *subagentHub) reply(conn *ws.Conn, replyTo string, msg proto.Message) {
	h.t.Helper()
	payload, err := anypb.New(msg)
	if err != nil {
		h.t.Errorf("subagentops reply payload: %v", err)
		return
	}
	raw, err := proto.Marshal(&pb.Envelope{Id: "reply", ReplyTo: replyTo, Payload: payload})
	if err != nil {
		h.t.Errorf("subagentops reply envelope: %v", err)
		return
	}
	_ = conn.WriteBinary(raw)
}

func (h *subagentHub) replyError(conn *ws.Conn, replyTo, code, message string) {
	h.reply(conn, replyTo, &pb.ProtocolMessage{Message: &pb.ProtocolMessage_ProtocolError{
		ProtocolError: &pb.ProtocolError{Code: code, Message: message},
	}})
}

func (h *subagentHub) asked() (parents []string, kills []*subagentops.KillRequest) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.parents...), append([]*subagentops.KillRequest(nil), h.kills...)
}

// subagentExec is an executor whose only node is the fake hub.
type subagentExec struct{ endpoint string }

func (e *subagentExec) Name() string { return "subagent-fake" }

func (e *subagentExec) Run(context.Context, executor.Request, func(executor.Event)) (executor.Result, error) {
	return executor.Result{}, nil
}

func (e *subagentExec) TerminalEndpoint(string) (string, string, string, bool) {
	return e.endpoint, "hub-token", "local", true
}

// subagentServer builds a project with one running run on session sess-1 and a
// fake hub as its node.
func subagentServer(t *testing.T, hub *subagentHub) (*Server, model.Run) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(hub.handler))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s := New(st, &subagentExec{endpoint: srv.URL}, dir, filepath.Join(dir, "cases"))
	in, err := st.CreateIntent(model.Intent{Title: "子会话测试"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local", Status: model.RunRunning, SessionID: "sess-1", StartedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	return s, run
}

func TestRunSubagentsList(t *testing.T) {
	hub := &subagentHub{t: t}
	s, run := subagentServer(t, hub)

	w := call(t, s, http.MethodGet, "/api/runs/"+run.ID+"/subagents", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("list = %d %s", w.Code, w.Body.String())
	}
	var body struct {
		RunID     string `json:"run_id"`
		SessionID string `json:"session_id"`
		Instances []struct {
			SessionID string `json:"session_id"`
			Label     string `json:"label"`
			Type      string `json:"type"`
			Mode      string `json:"mode"`
			StartedAt string `json:"started_at"`
			Status    string `json:"status"`
		} `json:"instances"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.RunID != run.ID || body.SessionID != "sess-1" || len(body.Instances) != 2 {
		t.Fatalf("body = %+v", body)
	}
	first := body.Instances[0]
	if first.SessionID != "child-1" || first.Label != "后台侦察" || first.Type != "researcher" || first.Mode != "async" || first.Status != "running" {
		t.Fatalf("instance = %+v", first)
	}
	if !strings.HasPrefix(first.StartedAt, "2026-12-06T08:00:00") {
		t.Fatalf("started_at = %q", first.StartedAt)
	}
	if second := body.Instances[1]; second.SessionID != "child-2" || second.Mode != "fork" || second.StartedAt != "" {
		t.Fatalf("second instance = %+v", second)
	}
	if parents, _ := hub.asked(); len(parents) != 1 || parents[0] != "sess-1" {
		t.Fatalf("hub asked for parents = %v", parents)
	}

	// A run without a native session has nothing to list.
	if _, err := s.Store.UpdateRun(run.ID, func(r *model.Run) { r.SessionID = "" }); err != nil {
		t.Fatal(err)
	}
	w = call(t, s, http.MethodGet, "/api/runs/"+run.ID+"/subagents", nil)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "no_native_session") {
		t.Fatalf("no-session run = %d %s", w.Code, w.Body.String())
	}
	w = call(t, s, http.MethodGet, "/api/runs/missing/subagents", nil)
	if w.Code != http.StatusNotFound {
		t.Fatalf("missing run = %d %s", w.Code, w.Body.String())
	}
}

func TestSubagentStopIsOperatorOnlyAndScoped(t *testing.T) {
	hub := &subagentHub{t: t}
	s, run := subagentServer(t, hub)
	stop := "/api/runs/" + run.ID + "/subagents/child-1/stop"

	// A harness session must not stop even its own subagents: stopping is a
	// supervision decision that belongs to the operator.
	req := httptest.NewRequest(http.MethodPost, stop, nil)
	req = req.WithContext(WithAgentSurface(req.Context()))
	w := httptest.NewRecorder()
	mux := http.NewServeMux()
	s.Register(mux)
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("session stop = %d %s", w.Code, w.Body.String())
	}
	if _, kills := hub.asked(); len(kills) != 0 {
		t.Fatal("the hub saw a kill despite the 403")
	}

	w = call(t, s, http.MethodPost, stop, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("operator stop = %d %s", w.Code, w.Body.String())
	}
	var body struct {
		Stopped     bool   `json:"stopped"`
		SubagentID  string `json:"subagent_session_id"`
		ParentID    string `json:"parent_session_id"`
		ParentRunID string `json:"run_id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Stopped || body.SubagentID != "child-1" || body.ParentID != "sess-1" || body.ParentRunID != run.ID {
		t.Fatalf("body = %+v", body)
	}
	_, kills := hub.asked()
	if len(kills) != 1 || kills[0].GetParentSessionId() != "sess-1" || kills[0].GetSessionId() != "child-1" {
		t.Fatalf("kill = %+v", kills)
	}
}

// The node's refusal is relayed as the answer with its own words — never a
// silent success.
func TestSubagentStopRelaysNodeRefusal(t *testing.T) {
	hub := &subagentHub{t: t, refuse: true}
	s, run := subagentServer(t, hub)

	w := call(t, s, http.MethodPost, "/api/runs/"+run.ID+"/subagents/child-gone/stop", nil)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "subagent_stop_refused") {
		t.Fatalf("refused stop = %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "instance not running") {
		t.Fatalf("the node's own words were lost: %s", w.Body.String())
	}
}
