package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/c1ayooo/4zops/ops"
	"github.com/c1ayooo/4zops/ops/probe"
)

func TestOpsFileListReturnsListingAndRecordsAction(t *testing.T) {
	s, _ := probeServer(t)
	row := probeConnection(t, s)
	runner := &fakeProbeRunner{receipt: probe.Receipt{
		RequestID: "list-1", Op: probe.OpListDir, OK: true,
		Listing: &ops.DirListing{Path: "/tmp", Entries: []ops.FileEntry{{Name: "a.txt", Size: 3, Mode: "-rw-r--r--", IsDir: false}}},
	}}
	s.ProductState().OpsProbe = runner
	mark := s.ActionMark()
	rec := call(t, s, http.MethodPost, "/api/ops/connections/"+row.ID+"/files/list",
		map[string]any{"path": "/tmp", "node_id": "node-2"})
	if rec.Code != http.StatusOK {
		t.Fatalf("列目录失败: %d %s", rec.Code, rec.Body)
	}
	if runner.task.Op != probe.OpListDir || runner.task.Path != "/tmp" || runner.node != "node-2" {
		t.Fatalf("任务没有带路径/节点: %+v node=%q", runner.task, runner.node)
	}
	if runner.task.Credential.Password != "hunter2" {
		t.Fatal("执行体没有拿到解封凭据")
	}
	if strings.Contains(rec.Body.String(), "hunter2") {
		t.Fatalf("响应泄露了凭据: %s", rec.Body)
	}
	var out struct {
		Receipt probe.Receipt `json:"receipt"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.Receipt.OK || out.Receipt.Listing == nil || len(out.Receipt.Listing.Entries) != 1 {
		t.Fatalf("列目录回执不对: %+v", out.Receipt)
	}
	actions := s.ActionsSince(mark)
	if len(actions) != 1 || actions[0].Kind != "ops_file_list" || actions[0].ID != row.ID || !strings.Contains(actions[0].Text, "/tmp") {
		t.Fatalf("列目录没有记账: %+v", actions)
	}
	if strings.Contains(actions[0].Text, "hunter2") {
		t.Fatalf("记账泄露了凭据: %q", actions[0].Text)
	}
}

func TestOpsFileMutationsForwardPathAndTarget(t *testing.T) {
	s, _ := probeServer(t)
	row := probeConnection(t, s)
	runner := &fakeProbeRunner{receipt: probe.Receipt{RequestID: "file-mut", OK: true}}
	s.ProductState().OpsProbe = runner
	for _, tc := range []struct {
		route string
		op    probe.Op
		body  map[string]any
	}{
		{"/files/mkdir", probe.OpMkdir, map[string]any{"path": "/work"}},
		{"/files/rename", probe.OpRename, map[string]any{"path": "/work", "target": "/work2"}},
		{"/files/delete", probe.OpDelete, map[string]any{"path": "/work2"}},
	} {
		runner.task = probe.Task{}
		rec := call(t, s, http.MethodPost, "/api/ops/connections/"+row.ID+tc.route, tc.body)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s 失败: %d %s", tc.route, rec.Code, rec.Body)
		}
		wantPath, _ := tc.body["path"].(string)
		wantTarget, _ := tc.body["target"].(string)
		if runner.task.Op != tc.op || runner.task.Path != wantPath || runner.task.Target != wantTarget {
			t.Fatalf("%s 的任务不对: %+v", tc.route, runner.task)
		}
	}
}

func TestOpsFilePathIsNotRewrittenByTheInterface(t *testing.T) {
	s, _ := probeServer(t)
	row := probeConnection(t, s)
	runner := &fakeProbeRunner{receipt: probe.Receipt{RequestID: "file-path", Op: probe.OpMkdir, OK: true}}
	s.ProductState().OpsProbe = runner
	rec := call(t, s, http.MethodPost, "/api/ops/connections/"+row.ID+"/files/mkdir",
		map[string]any{"path": "relative/../escape"})
	if rec.Code != http.StatusOK {
		t.Fatalf("接口不应替执行体做路径判定: %d %s", rec.Code, rec.Body)
	}
	if runner.task.Path != "relative/../escape" {
		t.Fatalf("接口改写了路径: %q", runner.task.Path)
	}
}

func TestOpsFileFailureIsNamed(t *testing.T) {
	s, _ := probeServer(t)
	row := probeConnection(t, s)
	s.ProductState().OpsProbe = &fakeProbeRunner{receipt: probe.Receipt{
		RequestID: "file-delete", Op: probe.OpDelete,
		Error: &probe.ReceiptError{Code: probe.CodeNotEmpty, Message: "目录不是空的，拒绝删除；不做递归删除"},
	}}
	rec := call(t, s, http.MethodPost, "/api/ops/connections/"+row.ID+"/files/delete",
		map[string]any{"path": "/work"})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), probe.CodeNotEmpty) {
		t.Fatalf("非空目录没有作为回执返回: %d %s", rec.Code, rec.Body)
	}
}

func TestOpsFileOnDatabaseConnectionIsRefused(t *testing.T) {
	s, _ := probeServer(t)
	row := databaseConnection(t, s)
	s.ProductState().OpsProbe = &fakeProbeRunner{}
	rec := call(t, s, http.MethodPost, "/api/ops/connections/"+row.ID+"/files/list",
		map[string]any{"path": "/"})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "不是 SSH 连接") {
		t.Fatalf("数据库连接上的文件操作没有拒绝: %d %s", rec.Code, rec.Body)
	}
}
