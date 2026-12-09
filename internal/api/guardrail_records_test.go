package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/testutil"
)

// resolve 通过 API 做一次审批决定，供记录文件与接口读取。
func resolveRecord(t *testing.T, s *Server, sessionID, operationID string, approve bool, reason string) {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"session_id": sessionID, "operation_id": operationID, "approve": approve, "reason": reason,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.guardrailResolve(rec, httptest.NewRequest(http.MethodPost, "/api/guardrail/resolve", strings.NewReader(string(body))))
	if rec.Code != http.StatusOK {
		t.Fatalf("resolve %s = %d %s", operationID, rec.Code, rec.Body.String())
	}
}

func recordsFilePath(s *Server) string {
	return filepath.Join(s.DataDir, "guardrail-records.jsonl")
}

func fetchRecords(s *Server, limit string) (records []guardrailRecordView, hasMore bool, code int) {
	url := "/api/guardrail/records"
	if limit != "" {
		url += "?limit=" + limit
	}
	rec := httptest.NewRecorder()
	s.guardrailRecords(rec, httptest.NewRequest(http.MethodGet, url, nil))
	code = rec.Code
	if code != http.StatusOK {
		return
	}
	var out struct {
		Records []guardrailRecordView `json:"records"`
		HasMore bool                  `json:"has_more"`
	}
	if json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		return nil, false, code
	}
	return out.Records, out.HasMore, code
}

// TestGuardrailResolveAppendsRecordFile 锁住决定的双写：运行日志照旧落审计
// 事件，项目目录的 guardrail-records.jsonl 追加一行同内容的记录（带版本号）。
func TestGuardrailResolveAppendsRecordFile(t *testing.T) {
	testutil.ReportDialRetries(t)
	hub := &guardrailHub{t: t}
	s, _, logPath, _ := guardrailServer(t, hub)
	resolveRecord(t, s, "sess-1", "op-1", true, "授权测试")

	raw, err := os.ReadFile(recordsFilePath(s))
	if err != nil {
		t.Fatalf("决定后记录文件应存在：%v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 1 {
		t.Fatalf("一次决定应恰好追加一行，得到 %d 行", len(lines))
	}
	var line guardrailRecordLine
	if json.Unmarshal([]byte(lines[0]), &line) != nil {
		t.Fatalf("记录行不是合法 JSON：%s", lines[0])
	}
	if line.V != guardrailRecordsVersion || line.SessionID != "sess-1" ||
		line.OperationID != "op-1" || !line.Approve || line.Reason != "授权测试" {
		t.Fatalf("记录行内容不完整：%+v", line)
	}
	// 运行日志那条审计事件照旧存在。
	journal, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(journal), `"action":"resolve"`) {
		t.Fatalf("运行日志的 resolve 审计事件丢了：%s", journal)
	}
}

// TestGuardrailRecordsOrderAndPagination 锁住读侧契约：接口读追加索引文件，
// 新的决定在前；limit 截断时 has_more=true；没有决定（文件不存在）返回空数组。
func TestGuardrailRecordsOrderAndPagination(t *testing.T) {
	testutil.ReportDialRetries(t)
	hub := &guardrailHub{t: t}
	s, _, _, _ := guardrailServer(t, hub)

	resolveRecord(t, s, "sess-1", "op-1", true, "第一条")
	resolveRecord(t, s, "sess-1", "op-2", false, "第二条")

	records, hasMore, code := fetchRecords(s, "")
	if code != http.StatusOK {
		t.Fatalf("records = %d", code)
	}
	if hasMore {
		t.Fatal("records under the default limit must not set has_more")
	}
	if len(records) != 2 {
		t.Fatalf("records = %+v", records)
	}
	// 追加序即时间序：后做的决定排最前。
	if records[0].Reason != "第二条" || records[1].Reason != "第一条" {
		t.Fatalf("records are not newest first: %+v", records)
	}
	if records[0].Approve || !records[1].Approve {
		t.Fatalf("approve flag lost: %+v", records)
	}
	if records[0].SessionID != "sess-1" {
		t.Fatalf("session id lost: %+v", records)
	}

	// limit=1：只回最新的那条，并标出还有更多。
	records, hasMore, _ = fetchRecords(s, "1")
	if len(records) != 1 || !hasMore || records[0].Reason != "第二条" {
		t.Fatalf("limit=1 = %+v has_more=%v", records, hasMore)
	}
}

// TestGuardrailRecordsEmpty 锁住空语义：没有记录文件（一条决定都没做过）
// 是空数组加 has_more=false，不是错误。
func TestGuardrailRecordsEmpty(t *testing.T) {
	hub := &guardrailHub{t: t}
	s, _, _, _ := guardrailServer(t, hub)
	records, hasMore, code := fetchRecords(s, "")
	if code != http.StatusOK || hasMore || records == nil || len(records) != 0 {
		t.Fatalf("empty project records = %d %+v has_more=%v", code, records, hasMore)
	}
}

// TestGuardrailRecordsSkipsBadLines 锁住坏行容错：解析失败的行、版本不符的
// 行各自跳过并记日志，合法行照常返回，整页不失败。
func TestGuardrailRecordsSkipsBadLines(t *testing.T) {
	hub := &guardrailHub{t: t}
	s, _, _, _ := guardrailServer(t, hub)
	good := guardrailRecordLine{
		V: guardrailRecordsVersion, Time: time.Now(), RunID: "r_1",
		SessionID: "sess-1", OperationID: "op-1", Tool: "bash", Approve: true, Reason: "合法行",
	}
	goodBytes, err := json.Marshal(good)
	if err != nil {
		t.Fatal(err)
	}
	wrongVersion := good
	wrongVersion.V = guardrailRecordsVersion + 1
	wrongBytes, err := json.Marshal(wrongVersion)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Join([]string{
		"不是 JSON 的一行",
		`{"v":1,"time":"nope"}`, // 时间解析失败：坏行
		string(wrongBytes),
		string(goodBytes),
		"", // 空行
	}, "\n") + "\n"
	if err := os.WriteFile(recordsFilePath(s), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	records, hasMore, code := fetchRecords(s, "")
	if code != http.StatusOK || hasMore {
		t.Fatalf("bad lines must not fail the page: %d %+v has_more=%v", code, records, hasMore)
	}
	if len(records) != 1 || records[0].Reason != "合法行" || records[0].Tool != "bash" {
		t.Fatalf("records = %+v", records)
	}
}

// 会话不能读审批记录：决定是操作员做的，会话读它没有用途，却给了它一条
// 探测其他会话被拦工具的通道。
func TestGuardrailRecordsOperatorOnly(t *testing.T) {
	hub := &guardrailHub{t: t}
	s, _, _, _ := guardrailServer(t, hub)
	rec := httptest.NewRecorder()
	ctx := WithAgentSurface(context.Background())
	s.guardrailRecords(rec, httptest.NewRequest(http.MethodGet, "/api/guardrail/records", nil).WithContext(ctx))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("session records = %d %s", rec.Code, rec.Body.String())
	}
}

// TestGuardrailRecordsLimit 锁住 limit 的两段语义：缺省与超上限是协议内的
// 取值（缺省取默认页，超上限截到上限并靠 has_more 翻页）；写了但不是正整数
// 是调用方的错，报 400，不拿默认值顶替——否则拼错的分页参数会被读成「第一
// 页」，看起来像没有更多记录。
func TestGuardrailRecordsLimit(t *testing.T) {
	for raw, want := range map[string]int{"": 50, "3": 3, "500": 200} {
		got, err := guardrailRecordsLimit(raw)
		if err != nil || got != want {
			t.Fatalf("guardrailRecordsLimit(%q) = %d, %v; want %d", raw, got, err, want)
		}
	}
	hub := &guardrailHub{t: t}
	s, _, _, _ := guardrailServer(t, hub)
	for _, raw := range []string{"abc", "0", "-4"} {
		if _, err := guardrailRecordsLimit(raw); err == nil {
			t.Fatalf("guardrailRecordsLimit(%q) accepted a non-positive limit", raw)
		}
		rec := httptest.NewRecorder()
		s.guardrailRecords(rec, httptest.NewRequest(http.MethodGet, "/api/guardrail/records?limit="+raw, nil))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("limit=%q = %d %s, want 400", raw, rec.Code, rec.Body.String())
		}
	}
}
