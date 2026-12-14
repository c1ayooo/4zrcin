package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"

	jevpb "github.com/c1ayooo/4zrcin/internal/aop/jev"
	pb "github.com/c1ayooo/4zrcin/internal/aop/pb"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
	"github.com/c1ayooo/4zrcin/internal/ws"
)

// jevHub is a minimal AOP application server for the jev namespace: it answers
// a library query the way the harness node does, or refuses the way an
// unconfigured node does.
type jevHub struct {
	t *testing.T

	mu       sync.Mutex
	library  *jevpb.GetLibraryResponse
	deny     *pb.ProtocolError
	sessions []string
}

func (h *jevHub) handler(w http.ResponseWriter, r *http.Request) {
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
		var msg jevpb.ProtocolMessage
		if env.Payload.UnmarshalTo(&msg) != nil {
			continue
		}
		request := msg.GetRequest()
		if request == nil {
			continue
		}
		h.mu.Lock()
		library, deny := h.library, h.deny
		h.sessions = append(h.sessions, request.GetSessionId())
		h.mu.Unlock()
		if deny != nil {
			h.reply(conn, env.Id, &pb.ProtocolMessage{Message: &pb.ProtocolMessage_ProtocolError{
				ProtocolError: deny,
			}})
			continue
		}
		h.reply(conn, env.Id, &jevpb.ProtocolMessage{Message: &jevpb.ProtocolMessage_Library{Library: library}})
	}
}

func (h *jevHub) reply(conn *ws.Conn, replyTo string, msg proto.Message) {
	h.t.Helper()
	payload, err := anypb.New(msg)
	if err != nil {
		h.t.Errorf("jev reply payload: %v", err)
		return
	}
	raw, err := proto.Marshal(&pb.Envelope{Id: "reply", ReplyTo: replyTo, Payload: payload})
	if err != nil {
		h.t.Errorf("jev reply envelope: %v", err)
		return
	}
	_ = conn.WriteBinary(raw)
}

func (h *jevHub) askedSessions() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.sessions...)
}

func jevTestLibrary() *jevpb.GetLibraryResponse {
	return &jevpb.GetLibraryResponse{
		Mode: "auto", Status: "ready", Revision: "rev-9", Learning: "auto",
		Claims: []*jevpb.ClaimDefinition{{
			Id: "c1", Type: 1 /* choice */, Context: "先试哪个入口", Options: []string{"后台", "登录页"}, SourceTaskId: "task-1",
		}},
		Reflexes: []*jevpb.ReflexDefinition{{
			Id: "r1", When: "看到登录页", Decide: "先试默认口令", Observe: "记录响应码",
			ClaimIds: []string{"c1"}, Archived: true, ArchiveReason: "连续未命中",
		}},
	}
}

// jevServer is a project with one live run on sess-1 whose node is the fake
// hub, mirroring the guardrail fixture.
func jevServer(t *testing.T, hub *jevHub) *Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(hub.handler))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s := New(st, &guardrailExec{endpoint: srv.URL}, dir, filepath.Join(dir, "cases"))
	in, err := st.CreateIntent(model.Intent{Title: "经验库测试"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local", Status: model.RunRunning, SessionID: "sess-1", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	return s
}

func decodeJevLibrary(t *testing.T, body []byte) (state, reason string, library map[string]any) {
	t.Helper()
	var out struct {
		State   string         `json:"state"`
		Reason  string         `json:"reason"`
		Library map[string]any `json:"library"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("response is not json: %v (%s)", err, body)
	}
	return out.State, out.Reason, out.Library
}

// The read returns the node's own view: mode/status/revision plus the claim
// and reflex rows, and routes by the live session when no session is given.
func TestJevLibraryReturnsTheNodeView(t *testing.T) {
	hub := &jevHub{t: t, library: jevTestLibrary()}
	s := jevServer(t, hub)

	rec := call(t, s, http.MethodGet, "/api/jev/library", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("library = %d %s", rec.Code, rec.Body)
	}
	state, _, library := decodeJevLibrary(t, rec.Body.Bytes())
	if state != "available" || library == nil {
		t.Fatalf("state=%s library=%v", state, library)
	}
	if library["mode"] != "auto" || library["status"] != "ready" || library["revision"] != "rev-9" || library["learning"] != "auto" {
		t.Fatalf("library = %v", library)
	}
	claims, ok := library["claims"].([]any)
	if !ok || len(claims) != 1 {
		t.Fatalf("claims = %v", library["claims"])
	}
	claim := claims[0].(map[string]any)
	if claim["id"] != "c1" || claim["type"] != "choice" || claim["context"] != "先试哪个入口" {
		t.Fatalf("claim = %v", claim)
	}
	reflexes, ok := library["reflexes"].([]any)
	if !ok || len(reflexes) != 1 {
		t.Fatalf("reflexes = %v", library["reflexes"])
	}
	reflex := reflexes[0].(map[string]any)
	if reflex["id"] != "r1" || reflex["archived"] != true || reflex["archive_reason"] != "连续未命中" {
		t.Fatalf("reflex = %v", reflex)
	}
	if asked := hub.askedSessions(); len(asked) != 1 || asked[0] != "sess-1" {
		t.Fatalf("asked sessions = %v", asked)
	}
}

// An explicit session parameter routes instead of the live set.
func TestJevLibraryExplicitSession(t *testing.T) {
	hub := &jevHub{t: t, library: jevTestLibrary()}
	s := jevServer(t, hub)

	rec := call(t, s, http.MethodGet, "/api/jev/library?session=sess-2", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("library = %d %s", rec.Code, rec.Body)
	}
	asked := hub.askedSessions()
	if len(asked) != 1 || asked[0] != "sess-2" {
		t.Fatalf("asked sessions = %v", asked)
	}
}

// The node refusing (JEV not configured, session not open) is an explicit
// error state — never an empty library.
func TestJevLibraryRefusalIsAnErrorNotAnEmptyList(t *testing.T) {
	hub := &jevHub{t: t, deny: &pb.ProtocolError{Code: "JEV_DENIED", Message: "session is not open on this node"}}
	s := jevServer(t, hub)

	rec := call(t, s, http.MethodGet, "/api/jev/library", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("library = %d %s", rec.Code, rec.Body)
	}
	state, reason, library := decodeJevLibrary(t, rec.Body.Bytes())
	if state != "unavailable" || library != nil {
		t.Fatalf("state=%s library=%v", state, library)
	}
	if reason == "" || (!strings.Contains(reason, "JEV_DENIED") && !strings.Contains(reason, "session is not open")) {
		t.Fatalf("reason = %q", reason)
	}
}

// No live session anywhere: the read says so instead of pretending to ask.
func TestJevLibraryWithoutLiveSessionIsUnavailable(t *testing.T) {
	hub := &jevHub{t: t, library: jevTestLibrary()}
	srv := httptest.NewServer(http.HandlerFunc(hub.handler))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s := New(st, &guardrailExec{endpoint: srv.URL}, dir, filepath.Join(dir, "cases"))

	rec := call(t, s, http.MethodGet, "/api/jev/library", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("library = %d %s", rec.Code, rec.Body)
	}
	state, reason, library := decodeJevLibrary(t, rec.Body.Bytes())
	if state != "unavailable" || library != nil || reason == "" {
		t.Fatalf("state=%s reason=%q library=%v", state, reason, library)
	}
	if asked := hub.askedSessions(); len(asked) != 0 {
		t.Fatalf("the hub was asked without a session: %v", asked)
	}
}

// 节点没启用 JEV 时回的是协议错误 UNSUPPORTED_NAMESPACE，接口原样透出
// 「aop: JEV_QUERY_FAILED：unsupported AOP namespace」——操作员看不懂。
// 翻译成一句可行动的话；其它错误原样保留。
func TestTranslateJevError(t *testing.T) {
	translated := translateJevError(fmt.Errorf("aop: JEV_QUERY_FAILED：%s", "unsupported AOP namespace"))
	if !strings.Contains(translated.Error(), "节点未启用 JEV") || !strings.Contains(translated.Error(), "cyber.yaml") {
		t.Fatalf("unsupported namespace err = %q, want the actionable hint", translated)
	}
	original := fmt.Errorf("aop: JEV_QUERY_FAILED：%s", "session not found")
	if translateJevError(original).Error() != original.Error() {
		t.Fatalf("other errors must pass through: %q", translateJevError(original))
	}
	if translateJevError(nil) != nil {
		t.Fatal("nil must pass through")
	}
}
