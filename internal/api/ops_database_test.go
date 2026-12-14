package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/c1ayooo/4zops/ops"
	"github.com/c1ayooo/4zops/ops/probe"
	"github.com/c1ayooo/4zrcin/internal/opsledger"
)

func databaseConnection(t *testing.T, s *Server) opsJSONConnection {
	t.Helper()
	return createOpsConnection(t, s, map[string]any{
		"kind": "postgres", "host": "10.0.0.9", "port": 5432, "username": "reader",
		"auth": "password", "database": "app",
		"credential": map[string]any{"password": "db-secret"},
	})
}

func TestOpsCatalogSendsTheLevelAndReturnsTheReceipt(t *testing.T) {
	s, _ := probeServer(t)
	row := databaseConnection(t, s)
	runner := &fakeProbeRunner{receipt: probe.Receipt{
		RequestID: "catalog-1", Op: probe.OpCatalog, OK: true,
		Catalog: &ops.Catalog{Level: ops.CatalogLevelDatabases, Items: []ops.CatalogItem{{Name: "app"}}},
	}}
	s.ProductState().OpsProbe = runner
	mark := s.ActionMark()
	rec := call(t, s, http.MethodPost, "/api/ops/connections/"+row.ID+"/catalog", map[string]any{"level": "databases"})
	if rec.Code != http.StatusOK {
		t.Fatalf("目录失败: %d %s", rec.Code, rec.Body)
	}
	if runner.task.Op != probe.OpCatalog || runner.task.Catalog == nil || runner.task.Catalog.Level != ops.CatalogLevelDatabases {
		t.Fatalf("任务没有带上目录层级: %+v", runner.task)
	}
	if runner.node != "local" || runner.task.Connection.Host != "10.0.0.9" {
		t.Fatalf("节点或连接不对: %q %+v", runner.node, runner.task.Connection)
	}
	if runner.task.Credential.Password != "db-secret" {
		t.Fatal("执行体没有拿到解封凭据")
	}
	if strings.Contains(rec.Body.String(), "db-secret") {
		t.Fatalf("响应泄露了凭据: %s", rec.Body)
	}
	var out struct {
		Receipt probe.Receipt `json:"receipt"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.Receipt.OK || out.Receipt.Catalog == nil || out.Receipt.Catalog.Level != ops.CatalogLevelDatabases {
		t.Fatalf("目录回执不对: %+v", out.Receipt)
	}
	actions := s.ActionsSince(mark)
	if len(actions) != 1 || actions[0].Kind != "ops_catalog" || actions[0].ID != row.ID {
		t.Fatalf("目录没有记账: %+v", actions)
	}
}

func TestOpsBrowseSendsPageAndReturnsRows(t *testing.T) {
	s, _ := probeServer(t)
	row := databaseConnection(t, s)
	runner := &fakeProbeRunner{receipt: probe.Receipt{
		RequestID: "browse-1", Op: probe.OpBrowse, OK: true,
		Rows: &ops.BrowseResult{Columns: []string{"id"}, Rows: [][]string{{"1"}}},
	}}
	s.ProductState().OpsProbe = runner
	rec := call(t, s, http.MethodPost, "/api/ops/connections/"+row.ID+"/browse",
		map[string]any{"database": "app", "table": "users", "limit": 25, "offset": 50})
	if rec.Code != http.StatusOK {
		t.Fatalf("浏览失败: %d %s", rec.Code, rec.Body)
	}
	if runner.task.Browse == nil || runner.task.Browse.Name != "users" || runner.task.Limit != 25 || runner.task.Offset != 50 {
		t.Fatalf("浏览任务不对: %+v", runner.task)
	}
	if !strings.Contains(rec.Body.String(), `"rows"`) {
		t.Fatalf("浏览回执没有行: %s", rec.Body)
	}
}

func TestOpsQueryHistoryReadWriteAndRerun(t *testing.T) {
	s, _ := probeServer(t)
	row := databaseConnection(t, s)
	runner := &fakeProbeRunner{receipt: probe.Receipt{
		RequestID: "query-read", Op: probe.OpQuery, OK: true,
		Query: &ops.QueryResult{ReadOnly: true, Rows: &ops.BrowseResult{Columns: []string{"n"}, Rows: [][]string{{"1"}}}},
	}}
	s.ProductState().OpsProbe = runner
	rec := call(t, s, http.MethodPost, "/api/ops/connections/"+row.ID+"/query",
		map[string]any{"statement": "SELECT 1"})
	if rec.Code != http.StatusOK {
		t.Fatalf("只读查询失败: %d %s", rec.Code, rec.Body)
	}
	var readOut struct {
		Receipt   probe.Receipt `json:"receipt"`
		HistoryID string        `json:"history_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &readOut); err != nil {
		t.Fatal(err)
	}
	if !readOut.Receipt.OK || readOut.HistoryID == "" {
		t.Fatalf("只读查询回执或历史 id 不对: %+v", readOut)
	}
	if strings.Contains(rec.Body.String(), "db-secret") {
		t.Fatalf("查询响应泄露了凭据: %s", rec.Body)
	}

	runner.receipt = probe.Receipt{
		RequestID: "query-write", Op: probe.OpQuery, OK: true,
		Query: &ops.QueryResult{Affected: 2},
	}
	rec = call(t, s, http.MethodPost, "/api/ops/connections/"+row.ID+"/query",
		map[string]any{"statement": "UPDATE users SET note='x'"})
	if rec.Code != http.StatusOK {
		t.Fatalf("写查询失败: %d %s", rec.Code, rec.Body)
	}
	var writeOut struct {
		HistoryID string `json:"history_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &writeOut); err != nil {
		t.Fatal(err)
	}
	if writeOut.HistoryID == "" || writeOut.HistoryID == readOut.HistoryID {
		t.Fatalf("写查询没有新的历史 id: %+v", writeOut)
	}

	history, err := opsledger.Queries(s.CaseRoot, row.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || history[0].ID != writeOut.HistoryID || history[1].ID != readOut.HistoryID {
		t.Fatalf("历史顺序或内容不对: %+v", history)
	}
	if !history[1].ReadOnly || history[0].ReadOnly || history[0].Affected != 2 {
		t.Fatalf("历史读写字段不对: %+v", history)
	}
	if history[0].Statement != "UPDATE users SET note='x'" || history[1].Statement != "SELECT 1" {
		t.Fatalf("历史没有保留语句原文: %+v", history)
	}
	if history[0].NodeID != "local" || history[1].NodeID != "local" {
		t.Fatalf("历史没有记下实际执行的节点: %+v", history)
	}

	rec = call(t, s, http.MethodGet, "/api/ops/connections/"+row.ID+"/history", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "SELECT 1") {
		t.Fatalf("历史接口不可读: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "db-secret") {
		t.Fatalf("历史接口泄露了凭据: %s", rec.Body)
	}

	runner.task = probe.Task{}
	runner.receipt = probe.Receipt{
		RequestID: "rerun", Op: probe.OpQuery, OK: true,
		Query: &ops.QueryResult{ReadOnly: true, Rows: &ops.BrowseResult{Columns: []string{"n"}, Rows: [][]string{{"1"}}}},
	}
	rec = call(t, s, http.MethodPost, "/api/ops/connections/"+row.ID+"/history/"+readOut.HistoryID+"/rerun", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("重跑失败: %d %s", rec.Code, rec.Body)
	}
	if runner.task.Statement != "SELECT 1" || runner.task.Op != probe.OpQuery {
		t.Fatalf("重跑没有使用原语句: %+v", runner.task)
	}
	history, err = opsledger.Queries(s.CaseRoot, row.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 3 || history[0].RerunOf != readOut.HistoryID || history[0].Statement != "SELECT 1" {
		t.Fatalf("重跑没有留下指向原记录的新记录: %+v", history)
	}
}

func TestOpsQueryForwardsTheConnectionWriteSwitch(t *testing.T) {
	s, _ := probeServer(t)
	row := databaseConnection(t, s)
	runner := &fakeProbeRunner{receipt: probe.Receipt{
		RequestID: "query-denied", Op: probe.OpQuery,
		Error: &probe.ReceiptError{Code: probe.CodeWriteDisabled, Message: "这条连接没有打开「允许写操作」"},
	}}
	s.ProductState().OpsProbe = runner
	rec := call(t, s, http.MethodPost, "/api/ops/connections/"+row.ID+"/query",
		map[string]any{"statement": "DELETE FROM users"})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), probe.CodeWriteDisabled) {
		t.Fatalf("写开关拒绝没有作为回执返回: %d %s", rec.Code, rec.Body)
	}
	if runner.task.Connection.AllowWrite {
		t.Fatal("接口把写开关擅自打开了")
	}
	history, err := opsledger.Queries(s.CaseRoot, row.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 || history[0].ErrorCode != probe.CodeWriteDisabled || history[0].Statement != "DELETE FROM users" {
		t.Fatalf("被拒的写语句没有入历史: %+v", history)
	}
}

func TestOpsQueryFailureKeepsStatementAndReason(t *testing.T) {
	s, _ := probeServer(t)
	row := databaseConnection(t, s)
	s.ProductState().OpsProbe = &fakeProbeRunner{receipt: probe.Receipt{
		RequestID: "query-failed", Op: probe.OpQuery,
		Error: &probe.ReceiptError{Code: probe.CodeSyntax, Message: "syntax error"},
	}}
	rec := call(t, s, http.MethodPost, "/api/ops/connections/"+row.ID+"/query",
		map[string]any{"statement": "SELEC 1"})
	if rec.Code != http.StatusOK {
		t.Fatalf("失败回执应以回执形式返回: %d %s", rec.Code, rec.Body)
	}
	history, err := opsledger.Queries(s.CaseRoot, row.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 || history[0].ErrorCode != probe.CodeSyntax || history[0].Statement != "SELEC 1" {
		t.Fatalf("失败查询没有留下原文与原因: %+v", history)
	}
}

func TestOpsWriteSwitchTogglesAreAudited(t *testing.T) {
	s, _ := probeServer(t)
	row := databaseConnection(t, s)
	body := map[string]any{
		"kind": "postgres", "host": "10.0.0.9", "port": 5432, "username": "reader",
		"auth": "password", "database": "app", "allow_write": true, "revision": row.Revision,
	}
	rec := call(t, s, http.MethodPut, "/api/ops/connections/"+row.ID, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("打开写开关失败: %d %s", rec.Code, rec.Body)
	}
	body["allow_write"] = false
	body["revision"] = row.Revision + 1
	rec = call(t, s, http.MethodPut, "/api/ops/connections/"+row.ID, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("关闭写开关失败: %d %s", rec.Code, rec.Body)
	}
	entry, err := opsledger.Get(s.CaseRoot, row.ID)
	if err != nil {
		t.Fatal(err)
	}
	toggles := entry.WriteSwitches
	if len(toggles) != 2 || !toggles[0].Enabled || toggles[1].Enabled {
		t.Fatalf("写开关的打开与关闭没有随连接行一起入账: %+v", toggles)
	}
	if toggles[0].By == "" || toggles[1].By == "" {
		t.Fatalf("写开关没有记录是谁打开的: %+v", toggles)
	}
	rec = call(t, s, http.MethodGet, "/api/ops/connections/"+row.ID+"/history", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "write_switches") {
		t.Fatalf("历史接口没有带出写开关记录: %d %s", rec.Code, rec.Body)
	}
}
