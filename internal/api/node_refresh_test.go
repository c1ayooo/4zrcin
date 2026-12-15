package api

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/executor"
)

// refreshExec is a NodeAware executor whose discovery snapshot is stale until
// RefreshNodes is called: exactly the state a just-connected node is in.
type refreshExec struct {
	mu         sync.Mutex
	refreshed  int
	refreshErr error
	nodes      []executor.NodeInfo
}

func (e *refreshExec) Nodes() []executor.NodeInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]executor.NodeInfo(nil), e.nodes...)
}

func (e *refreshExec) ResolveNode(requested string) string { return requested }

func (e *refreshExec) Name() string { return "refresh" }

func (e *refreshExec) Run(context.Context, executor.Request, func(executor.Event)) (executor.Result, error) {
	return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
}

func boolPtr(v bool) *bool { return &v }

func (e *refreshExec) RefreshNodes(context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.refreshed++
	if e.refreshErr != nil {
		return e.refreshErr
	}
	e.nodes = append(e.nodes, executor.NodeInfo{ID: "scan_new", Transport: "aop"})
	return nil
}

// 复现：节点刚连上（部署完、或重连）时 Hub 的发现快照还是旧的，checkNode 直接读
// 缓存就把派发拒成「节点不存在」，直到有人先打开一次节点列表。存在性检查在拒绝
// 之前做一次有界刷新；刷新失败和仍然不存在都按原话拒绝。
func TestCheckNodeRefreshesDiscoveryOnceBeforeRefusing(t *testing.T) {
	srv, p := newBindingServer(t)
	if err := p.SetNodeBinding([]string{"local", "scan_new"}, "local"); err != nil {
		t.Fatal(err)
	}
	fake := &refreshExec{nodes: []executor.NodeInfo{{
		ID: "local", Transport: "aop", Online: boolPtr(true), Ready: boolPtr(true),
	}}}
	srv.Exec = fake
	srv.LocalNode = "local"

	// A known node costs no refresh.
	if err := srv.checkNode("local"); err != nil {
		t.Fatalf("known node refused: %v", err)
	}
	if got := fake.refreshed; got != 0 {
		t.Fatalf("known node triggered %d refreshes", got)
	}

	// A just-connected node: one refresh, then it is there.
	if err := srv.checkNode("scan_new"); err != nil {
		t.Fatalf("fresh node refused after refresh: %v", err)
	}
	if got := fake.refreshed; got != 1 {
		t.Fatalf("refreshes = %d, want exactly 1", got)
	}

	// A node that is not there even after the refresh keeps the original
	// wording, and a refresh failure does the same.
	if err := srv.checkNode("scan_absent"); err == nil || !strings.Contains(err.Error(), "scan_absent 不存在") {
		t.Fatalf("absent node error = %v", err)
	}
	if got := fake.refreshed; got != 2 {
		t.Fatalf("refreshes = %d, want 2", got)
	}
	fake.mu.Lock()
	fake.refreshErr = context.DeadlineExceeded
	fake.mu.Unlock()
	if err := srv.checkNode("scan_late"); err == nil || !strings.Contains(err.Error(), "scan_late 不存在") {
		t.Fatalf("failed-refresh error = %v", err)
	}
}
