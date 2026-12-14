package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	pb "github.com/c1ayooo/4zrcin/internal/aop/pb"
	"github.com/c1ayooo/4zrcin/internal/aop/pty"
	"github.com/c1ayooo/4zrcin/internal/ws"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
)

// opsPtyHost is the kernel's ptyHost with the two ways an SSH source ends a
// session: a clean exit and an idle timeout (an error frame, then a failed
// session). The retained-terminal ledger records each as its own action.
func opsPtyHost(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/cyber.rpc.agent.AgentService/ListAgents" {
			_, _ = w.Write([]byte(`{"agents":[{"hello":{"nodeId":"0123456789abcdef0123456789abcdef","name":"local"}}]}`))
			return
		}
		conn, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		defer conn.Close()
		send := func(msg *pty.ProtocolMessage) {
			payload, _ := anypb.New(msg)
			raw, _ := proto.Marshal(&pb.Envelope{Id: msgStream(msg), Payload: payload})
			_ = conn.WriteBinary(raw)
		}
		for {
			raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var env pb.Envelope
			if proto.Unmarshal(raw, &env) != nil || env.Payload == nil {
				continue
			}
			var msg pty.ProtocolMessage
			if env.Payload.UnmarshalTo(&msg) != nil {
				continue
			}
			switch v := msg.Message.(type) {
			case *pty.ProtocolMessage_Open:
				id := v.Open.GetStreamId()
				send(&pty.ProtocolMessage{Message: &pty.ProtocolMessage_Opened{Opened: &pty.Opened{StreamId: id}}})
				send(&pty.ProtocolMessage{Message: &pty.ProtocolMessage_Output{Output: &pty.Output{StreamId: id, Data: []byte("hello")}}})
			case *pty.ProtocolMessage_Input:
				if string(v.Input.GetData()) == "idle\r" {
					send(&pty.ProtocolMessage{Message: &pty.ProtocolMessage_Error{Error: &pty.Error{
						StreamId: v.Input.GetStreamId(), Message: "SSH 终端空闲超过 30m0s",
					}}})
					send(&pty.ProtocolMessage{Message: &pty.ProtocolMessage_Closed{Closed: &pty.Closed{
						StreamId: v.Input.GetStreamId(), Session: &pty.Session{Id: "session", State: "failed"},
					}}})
					return
				}
				if string(v.Input.GetData()) == "exit\r" {
					send(&pty.ProtocolMessage{Message: &pty.ProtocolMessage_Closed{Closed: &pty.Closed{
						StreamId: v.Input.GetStreamId(), Session: &pty.Session{Id: "session", State: "completed"},
					}}})
					return
				}
				send(&pty.ProtocolMessage{Message: &pty.ProtocolMessage_Output{
					Output: &pty.Output{StreamId: v.Input.GetStreamId(), Data: append([]byte("echo:"), v.Input.GetData()...)},
				}})
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestOpsTerminalBridgesAndReattaches(t *testing.T) {
	host := opsPtyHost(t)
	s, _ := probeServer(t)
	s.Exec = termExec{url: host.URL}
	row := probeConnection(t, s)
	mux := http.NewServeMux()
	s.Register(mux)
	front := httptest.NewServer(mux)
	defer front.Close()
	defer s.closeOpsTerminals()

	url := "ws" + strings.TrimPrefix(front.URL, "http") + "/api/ops/connections/" + row.ID + "/terminal?node=lab&cols=80&rows=24"
	open := func() *ws.Conn {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		conn, err := ws.Dial(ctx, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	readUntil := func(conn *ws.Conn, want string) string {
		t.Helper()
		var got strings.Builder
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			_ = conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
			data, err := conn.ReadMessage()
			if err != nil {
				if strings.Contains(got.String(), want) {
					return got.String()
				}
				t.Fatalf("read until %q: %v (%q)", want, err, got.String())
			}
			got.Write(data)
			if strings.Contains(got.String(), want) {
				return got.String()
			}
		}
		t.Fatalf("timed out waiting for %q in %q", want, got.String())
		return ""
	}

	conn := open()
	readUntil(conn, "hello")
	if err := conn.WriteBinary([]byte("ls\r")); err != nil {
		t.Fatal(err)
	}
	readUntil(conn, "echo:ls")
	// The next Enter flushes the previous command's output length.
	if err := conn.WriteBinary([]byte("\r")); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteMessage([]byte(`{"type":"resize","cols":120,"rows":40}`)); err != nil {
		t.Fatal(err)
	}
	waitForAction(t, s, "ops_ssh_command", `command "ls"`)
	for _, action := range allActions(s) {
		if action.Kind == "ops_ssh_command" {
			if !strings.Contains(action.Text, "output=") || strings.Contains(action.Text, "echo:ls") {
				t.Fatalf("命令记账没有只留长度/摘要: %q", action.Text)
			}
		}
	}
	_ = conn.Close()
	waitForAction(t, s, "ops_ssh_detach", "detach")

	// A new browser attaches to the retained session and gets the snapshot;
	// no second open is recorded.
	conn = open()
	readUntil(conn, "hello")
	var opens, attaches int
	for _, action := range allActions(s) {
		switch action.Kind {
		case "ops_ssh_open":
			opens++
		case "ops_ssh_attach":
			attaches++
		}
	}
	if opens != 1 || attaches != 1 {
		t.Fatalf("open/attach = %d/%d, want 1/1 (%+v)", opens, attaches, allActions(s))
	}
}

func waitForAction(t *testing.T, s *Server, kind, contains string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		for _, action := range allActions(s) {
			if action.Kind == kind && strings.Contains(action.Text, contains) {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("没有等到动作 %s 含 %q: %+v", kind, contains, allActions(s))
}

func allActions(s *Server) []recentAction {
	s.recentMu.Lock()
	defer s.recentMu.Unlock()
	return append([]recentAction(nil), s.recent...)
}

func TestOpsTerminalRefusesWrongConnection(t *testing.T) {
	host := opsPtyHost(t)
	s, _ := probeServer(t)
	s.Exec = termExec{url: host.URL}
	db := databaseConnection(t, s)
	rec := call(t, s, http.MethodGet, "/api/ops/connections/"+db.ID+"/terminal?node=lab", nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "SSH") {
		t.Fatalf("数据库连接上的终端没有拒绝: %d %s", rec.Code, rec.Body)
	}
}

func TestOpsTerminalCloseIsRecorded(t *testing.T) {
	host := opsPtyHost(t)
	s, _ := probeServer(t)
	s.Exec = termExec{url: host.URL}
	row := probeConnection(t, s)
	mux := http.NewServeMux()
	s.Register(mux)
	front := httptest.NewServer(mux)
	defer front.Close()
	defer s.closeOpsTerminals()

	url := "ws" + strings.TrimPrefix(front.URL, "http") + "/api/ops/connections/" + row.ID + "/terminal?node=lab&cols=80&rows=24"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := ws.Dial(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read greeting: %v", err)
		}
		if strings.Contains(string(data), "hello") {
			break
		}
	}
	if err := conn.WriteBinary([]byte("exit\r")); err != nil {
		t.Fatal(err)
	}
	waitForAction(t, s, "ops_ssh_close", "closed")
}

func TestOpsTerminalIdleCloseIsRecordedAsFailed(t *testing.T) {
	host := opsPtyHost(t)
	s, _ := probeServer(t)
	s.Exec = termExec{url: host.URL}
	row := probeConnection(t, s)
	mux := http.NewServeMux()
	s.Register(mux)
	front := httptest.NewServer(mux)
	defer front.Close()
	defer s.closeOpsTerminals()

	url := "ws" + strings.TrimPrefix(front.URL, "http") + "/api/ops/connections/" + row.ID + "/terminal?node=lab&cols=80&rows=24"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := ws.Dial(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		data, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read greeting: %v", err)
		}
		if strings.Contains(string(data), "hello") {
			break
		}
	}
	if err := conn.WriteBinary([]byte("idle\r")); err != nil {
		t.Fatal(err)
	}
	waitForAction(t, s, "ops_ssh_close", "空闲")
}
