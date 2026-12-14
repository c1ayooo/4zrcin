package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

// 自动报告的开关是项目清单上的字段，报告页读写它；不是一个只存在内存里的
// 界面状态。读回来的值必须来自清单，写入必须落盘——否则重启后报告又会按
// 旧值自动生成。
func TestReportAutoSettingsRoundTrip(t *testing.T) {
	s, p := newBindingServer(t)

	rec := call(t, s, http.MethodGet, "/api/reports/settings", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET settings = %d %s", rec.Code, rec.Body.String())
	}
	var got struct {
		AutoReport bool `json:"auto_report"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.AutoReport {
		t.Fatal("新项目的自动报告默认应为关闭")
	}

	rec = call(t, s, http.MethodPut, "/api/reports/settings", map[string]any{"auto_report": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT settings = %d %s", rec.Code, rec.Body.String())
	}
	if !p.AutoReportOn() {
		t.Fatal("开关写入后项目仍是手动模式")
	}

	rec = call(t, s, http.MethodPut, "/api/reports/settings", map[string]any{"auto": true})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("缺 auto_report 字段应 400，得到 %d %s", rec.Code, rec.Body.String())
	}

	rec = call(t, s, http.MethodPut, "/api/reports/settings", map[string]any{"auto_report": false})
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT settings 关闭 = %d %s", rec.Code, rec.Body.String())
	}
	if p.AutoReportOn() {
		t.Fatal("关闭后项目仍在自动出报告")
	}
}
