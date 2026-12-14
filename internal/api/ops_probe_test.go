package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/c1ayooo/4zops/ops/probe"
	"github.com/c1ayooo/4zrcin/internal/opsledger"
	"github.com/c1ayooo/4zrcin/internal/project"
)

type fakeProbeRunner struct {
	called  bool
	node    string
	task    probe.Task
	receipt probe.Receipt
	err     error
}

func (f *fakeProbeRunner) Run(_ context.Context, nodeID string, task probe.Task) (probe.Receipt, error) {
	f.called = true
	f.node = nodeID
	f.task = task
	return f.receipt, f.err
}

func probeServer(t *testing.T) (*Server, *project.Project) {
	t.Helper()
	s, p := newBindingServer(t)
	s.ProductState().OpsSealer = opsledger.NewWebShellSealer([]byte("instance-secret"))
	s.LocalNode = "local"
	return s, p
}

func probeConnection(t *testing.T, s *Server) opsJSONConnection {
	t.Helper()
	return createOpsConnection(t, s, map[string]any{
		"kind": "ssh", "host": "10.0.0.8", "port": 22, "username": "root", "auth": "password",
		"credential": map[string]any{"password": "hunter2"},
	})
}

func TestOpsProbeReturnsReceiptAndRecordsTheAction(t *testing.T) {
	s, _ := probeServer(t)
	row := probeConnection(t, s)
	s.ProductState().OpsProbe = &fakeProbeRunner{receipt: probe.Receipt{
		RequestID: "receipt-1", Op: probe.OpProbe, OK: true, Fingerprint: "SHA256:" + strings.Repeat("a", 43), Trust: probe.TrustFirstTrust,
	}}
	mark := s.ActionMark()
	rec := call(t, s, http.MethodPost, "/api/ops/connections/"+row.ID+"/probe", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("探测失败: %d %s", rec.Code, rec.Body)
	}
	var out struct {
		Receipt probe.Receipt `json:"receipt"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.Receipt.OK || out.Receipt.Trust != probe.TrustFirstTrust {
		t.Fatalf("回执不对: %+v", out.Receipt)
	}
	runner := s.ProductState().OpsProbe.(*fakeProbeRunner)
	if !runner.called || runner.node != "local" || runner.task.Connection.Host != "10.0.0.8" {
		t.Fatalf("runner 没有收到正确任务: %+v node=%q", runner.task, runner.node)
	}
	if runner.task.Credential.Password != "hunter2" {
		t.Fatal("runner 没有拿到解封后的凭据")
	}
	if strings.Contains(rec.Body.String(), "hunter2") {
		t.Fatalf("响应泄露了凭据: %s", rec.Body)
	}
	actions := s.ActionsSince(mark)
	if len(actions) != 1 || actions[0].Kind != "ops_probe" || actions[0].ID != row.ID {
		t.Fatalf("记账不对: %+v", actions)
	}
	if !strings.Contains(actions[0].Text, "ok fingerprint=") || strings.Contains(actions[0].Text, "hunter2") {
		t.Fatalf("记账摘要不对: %q", actions[0].Text)
	}
	// The list's "最近探测" is the durable row record, not an in-memory guess.
	detail := call(t, s, http.MethodGet, "/api/ops/connections/"+row.ID, nil)
	var view opsJSONEnvelope
	if err := json.Unmarshal(detail.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Connection.LastProbe == nil || !view.Connection.LastProbe.OK || view.Connection.LastProbe.Fingerprint == "" {
		t.Fatalf("最近探测没有入台账行: %+v", view.Connection.LastProbe)
	}
}

func TestOpsProbeNodeUnsupported(t *testing.T) {
	s, _ := probeServer(t)
	row := probeConnection(t, s)
	s.ProductState().OpsProbe = &fakeProbeRunner{receipt: probe.Receipt{
		RequestID: "receipt-1", Op: probe.OpProbe,
		Error: &probe.ReceiptError{Code: probe.CodeNodeUnsupported, Message: "节点没有装配 4zops 执行体"},
	}}
	rec := call(t, s, http.MethodPost, "/api/ops/connections/"+row.ID+"/probe", nil)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "节点没有装配") {
		t.Fatalf("节点不支持没有如实回答: %d %s", rec.Code, rec.Body)
	}
}

func TestOpsProbeWithoutRunner(t *testing.T) {
	s, _ := probeServer(t)
	row := probeConnection(t, s)
	s.ProductState().OpsProbe = nil
	rec := call(t, s, http.MethodPost, "/api/ops/connections/"+row.ID+"/probe", nil)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("没有 runner 时应 503: %d %s", rec.Code, rec.Body)
	}
}
