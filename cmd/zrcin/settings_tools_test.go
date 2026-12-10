package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/settings"
)

// 读面自带登记表：控制台的多选不自己持有组名单。登记表是 search、browser、
// github 与 ops 四组——record 组已随构建标签问题移除，这里按名字钉住，防止
// 报错文案或面板再把它带回来。
func TestSettingsViewCarriesOptionalToolsRegistry(t *testing.T) {
	h, _ := singleModelHub(t)
	view, raw := settingsGET(t, h)
	if len(view.OptionalTools) != 0 {
		t.Fatalf("default optional_tools = %v, want empty (all groups enabled)", view.OptionalTools)
	}
	if len(view.OptionalToolsAll) != 4 {
		t.Fatalf("optional_tools_all = %v, want exactly search, browser, github and ops", view.OptionalToolsAll)
	}
	for i, want := range []string{"search", "browser", "github", "ops"} {
		if view.OptionalToolsAll[i].Name != want {
			t.Fatalf("optional_tools_all[%d] = %q, want %q", i, view.OptionalToolsAll[i].Name, want)
		}
	}
	for _, key := range []string{`"optional_tools_all":`, `"name":"search"`} {
		if !strings.Contains(raw, key) {
			t.Fatalf("GET /api/settings lacks %s: %s", key, raw)
		}
	}
}

// 保存写进 cyber.yaml 的 agent.tools，响应报「scan 启动时装配」的重启原因；
// 离线实例如实报 saved，不谎称已应用。
func TestSettingsOptionalToolsSave(t *testing.T) {
	h, harness := offlineRetentionHub(t)
	body := `{"base_url":"http://fast:8080","model":"fast-model","optional_tools":["browser","search"]}`
	rec := settingsPUT(t, h, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("settings save = %d %s", rec.Code, rec.Body.String())
	}
	var view settings.View
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.OptionalTools) != 2 {
		t.Fatalf("saved view optional_tools = %v", view.OptionalTools)
	}
	text := readHarnessText(t, harness)
	if !strings.Contains(text, "tools:") || strings.Contains(text, "record") {
		t.Fatalf("cyber.yaml agent.tools not written:\n%s", text)
	}

	// 未携带该键的保存保持已存选择。
	rec = settingsPUT(t, h, `{"base_url":"http://fast:8080","model":"faster-model"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("second save = %d %s", rec.Code, rec.Body.String())
	}
	if got := h.settings.OptionalTools(); len(got) != 2 {
		t.Fatalf("model-only save changed optional_tools: %v", got)
	}

	// 空数组 = 全部启用（删键）。
	rec = settingsPUT(t, h, `{"base_url":"http://fast:8080","model":"fast-model","optional_tools":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("clear save = %d %s", rec.Code, rec.Body.String())
	}
	if got := h.settings.OptionalTools(); len(got) != 0 {
		t.Fatalf("empty array did not clear optional_tools: %v", got)
	}
}

// 名单外的组、null 和非数组在保存前拒绝，已存选择不动。
func TestSettingsOptionalToolsRejectsBadShapes(t *testing.T) {
	h, _ := offlineRetentionHub(t)
	if rec := settingsPUT(t, h, `{"optional_tools":["browser"]}`); rec.Code != http.StatusOK {
		t.Fatalf("seed save = %d %s", rec.Code, rec.Body.String())
	}
	for name, body := range map[string]string{
		"unknown group": `{"optional_tools":["sniper"]}`,
		"empty name":    `{"optional_tools":[""]}`,
		"whitespace":    `{"optional_tools":[" browser"]}`,
		"null":          `{"optional_tools":null}`,
		"not array":     `{"optional_tools":"browser"}`,
	} {
		rec := settingsPUT(t, h, body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: save = %d %s, want 400", name, rec.Code, rec.Body.String())
		}
	}
	if got := h.settings.OptionalTools(); len(got) != 1 || got[0] != "browser" {
		t.Fatalf("rejected saves changed optional_tools: %v", got)
	}
}
