package opsprobe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zops/ops"
	"github.com/c1ayooo/4zops/ops/probe"
)

type fakeHost struct{ nodeID string }

func (h fakeHost) TerminalEndpoint(nodeID string) (string, string, string, bool) {
	if h.nodeID != nodeID {
		return "", "", "", false
	}
	return "http://host", "token", "agent", true
}

type fakeSession struct {
	output     string
	commandErr error
	line       string
	mode       os.FileMode
	body       []byte
	closed     bool
}

func (s *fakeSession) NodeID(context.Context, string) (string, error) { return "agent-1", nil }
func (s *fakeSession) OpenSession(context.Context, string, string, string) (string, error) {
	return "session-1", nil
}
func (s *fakeSession) Watch(context.Context, string, string) error { return nil }
func (s *fakeSession) Command(_ context.Context, _, line string) (string, error) {
	s.line = line
	return s.output, s.commandErr
}
func (s *fakeSession) CloseSession(context.Context, string, string) error {
	s.closed = true
	return nil
}
func (s *fakeSession) Close() error { return nil }

func runnerTask() probe.Task {
	return probe.Task{
		RequestID: "opreq_runner",
		Op:        probe.OpProbe,
		Connection: ops.ConnectionSpec{
			Kind: ops.KindPostgres, Host: "db.example.test", Port: 5432, Username: "reader",
			Auth: ops.AuthPassword, Database: "app",
			Source: ops.Source{Kind: ops.SourceManual, Operator: "operator"},
		},
		Credential: probe.Credential{Password: "runner-secret"},
	}
}

func withFakeSession(t *testing.T, session *fakeSession) {
	t.Helper()
	old := newSessionHost
	newSessionHost = func(context.Context, string, string) (sessionHost, error) { return session, nil }
	t.Cleanup(func() { newSessionHost = old })
}

func TestRunnerCommandChannelWritesAndRemovesTicket(t *testing.T) {
	var logs bytes.Buffer
	oldWriter := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(oldWriter) })
	task := runnerTask()
	receiptJSON, err := json.Marshal(probe.Receipt{RequestID: task.RequestID, Op: task.Op, OK: true, Version: "16.4"})
	if err != nil {
		t.Fatal(err)
	}
	session := &fakeSession{output: string(receiptJSON)}
	withFakeSession(t, session)
	caseRoot := t.TempDir()
	runner := New(caseRoot, fakeHost{nodeID: "node-1"}, nil)
	receipt, err := runner.Run(context.Background(), "node-1", task)
	if err != nil {
		t.Fatal(err)
	}
	if !receipt.OK || receipt.Version != "16.4" {
		t.Fatalf("回执不对: %+v", receipt)
	}
	if !strings.Contains(session.line, "!ops probe --task") || !session.closed {
		t.Fatalf("命令或会话不对: line=%q closed=%v", session.line, session.closed)
	}
	// The ticket was 0600 while the command ran and is gone afterwards.
	files, err := filepath.Glob(filepath.Join(caseRoot, ".ops", "tasks", "*.json"))
	if err != nil || len(files) != 0 {
		t.Fatalf("任务票据没有被删除: %v %v", files, err)
	}
	raw, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "runner-secret") {
		t.Fatalf("回执泄露了凭据: %s", raw)
	}
	if strings.Contains(logs.String(), "runner-secret") {
		t.Fatalf("日志泄露了凭据: %s", logs.String())
	}
}

func TestRunnerSendsTheTaskOpOnTheCommandLine(t *testing.T) {
	task := runnerTask()
	task.Op = probe.OpQuery
	task.Statement = "SELECT 1"
	raw, err := json.Marshal(probe.Receipt{RequestID: task.RequestID, Op: task.Op, OK: true})
	if err != nil {
		t.Fatal(err)
	}
	session := &fakeSession{output: string(raw)}
	withFakeSession(t, session)
	runner := New(t.TempDir(), fakeHost{nodeID: "node-1"}, nil)
	if _, err := runner.Run(context.Background(), "node-1", task); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(session.line, "!ops query --task") {
		t.Fatalf("命令行没有带上任务的操作词: %q", session.line)
	}
}

func TestRunnerNodeUnsupported(t *testing.T) {
	session := &fakeSession{output: "bash: ops: command not found\n"}
	withFakeSession(t, session)
	runner := New(t.TempDir(), fakeHost{nodeID: "node-1"}, nil)
	receipt, err := runner.Run(context.Background(), "node-1", runnerTask())
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Error == nil || receipt.Error.Code != probe.CodeNodeUnsupported {
		t.Fatalf("节点不支持没有点名: %+v", receipt)
	}
}

func TestRunnerTransportError(t *testing.T) {
	session := &fakeSession{commandErr: errors.New("host gone")}
	withFakeSession(t, session)
	runner := New(t.TempDir(), fakeHost{nodeID: "node-1"}, nil)
	if _, err := runner.Run(context.Background(), "node-1", runnerTask()); err == nil {
		t.Fatal("通道失败被当成了回执")
	}
}

type fakeTunnel struct {
	called bool
}

func (f *fakeTunnel) OpsDirectiveNode(nodeID string) bool { return nodeID == "tunnel-1" }
func (f *fakeTunnel) RunOps(_ context.Context, _ string, task probe.Task) (probe.Receipt, error) {
	f.called = true
	return probe.Receipt{RequestID: task.RequestID, Op: task.Op, OK: true, Version: "16.4"}, nil
}

func TestRunnerUsesTunnelForDirectiveNode(t *testing.T) {
	tunnel := &fakeTunnel{}
	runner := New(t.TempDir(), nil, tunnel)
	receipt, err := runner.Run(context.Background(), "tunnel-1", runnerTask())
	if err != nil || !receipt.OK || !tunnel.called {
		t.Fatalf("隧道通道没有使用: %+v %v called=%v", receipt, err, tunnel.called)
	}
}

func TestRunnerNoChannel(t *testing.T) {
	runner := New(t.TempDir(), nil, nil)
	receipt, err := runner.Run(context.Background(), "node-1", runnerTask())
	if err != nil || receipt.Error == nil || receipt.Error.Code != probe.CodeNodeUnsupported {
		t.Fatalf("没有通道时没有如实回答: %+v %v", receipt, err)
	}
}
