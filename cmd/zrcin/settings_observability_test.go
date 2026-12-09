package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/settings"
)

// 观测导出的读面：GET 带 otel_env，空实例省略。
func TestSettingsViewOtelEnvAbsentByDefault(t *testing.T) {
	h, _ := singleModelHub(t)
	view, raw := settingsGET(t, h)
	if len(view.OtelEnv) != 0 {
		t.Fatalf("empty instance otel_env = %v", view.OtelEnv)
	}
	if strings.Contains(raw, `"otel_env"`) {
		t.Fatalf("GET /api/settings carries an empty otel_env key: %s", raw)
	}
}

// 保存写进设置并在读面回显；无运行宿主时如实报「下次启动生效」，不谎称已应用。
func TestSettingsOtelEnvSaveOffline(t *testing.T) {
	h, _ := offlineRetentionHub(t)
	body := `{"base_url":"http://fast:8080","model":"fast-model",
		"otel_env":{"OTEL_EXPORTER_OTLP_ENDPOINT":"http://collector.test:4318","OTEL_SERVICE_NAME":"zrcin"}}`
	rec := settingsPUT(t, h, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("settings save = %d %s", rec.Code, rec.Body.String())
	}
	var view settings.View
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.OtelEnv["OTEL_EXPORTER_OTLP_ENDPOINT"] != "http://collector.test:4318" || view.OtelEnv["OTEL_SERVICE_NAME"] != "zrcin" {
		t.Fatalf("saved view otel_env = %v", view.OtelEnv)
	}
	if got := h.settings.OtelEnvList(); len(got) != 2 {
		t.Fatalf("stored list = %v", got)
	}

	// 再存一次模型（不带 otel_env）：已存环境不得被顺带清掉。
	rec = settingsPUT(t, h, `{"base_url":"http://fast:8080","model":"faster-model"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("second save = %d %s", rec.Code, rec.Body.String())
	}
	if env := h.settings.OtelEnv(); len(env) != 2 {
		t.Fatalf("model-only save wiped otel_env: %v", env)
	}
}

// 显式空对象是「清空全部观测导出」；未携带该键则保持不变。
func TestSettingsOtelEnvClearAndKeep(t *testing.T) {
	h, _ := offlineRetentionHub(t)
	if rec := settingsPUT(t, h, `{"base_url":"http://g:1","model":"m","otel_env":{"OTEL_SERVICE_NAME":"zrcin"}}`); rec.Code != http.StatusOK {
		t.Fatalf("first save = %d %s", rec.Code, rec.Body.String())
	}
	if rec := settingsPUT(t, h, `{"base_url":"http://g:1","model":"m"}`); rec.Code != http.StatusOK {
		t.Fatalf("keep save = %d %s", rec.Code, rec.Body.String())
	}
	if env := h.settings.OtelEnv(); len(env) != 1 {
		t.Fatalf("un-carried save changed otel_env: %v", env)
	}
	if rec := settingsPUT(t, h, `{"base_url":"http://g:1","model":"m","otel_env":{}}`); rec.Code != http.StatusOK {
		t.Fatalf("clear save = %d %s", rec.Code, rec.Body.String())
	}
	if env := h.settings.OtelEnv(); len(env) != 0 {
		t.Fatalf("explicit {} did not clear otel_env: %v", env)
	}
}

// 非 OTEL_ 键、null、非法值都在保存前拒绝：错误要说清哪个键不行。
func TestSettingsOtelEnvRejectsBadShapes(t *testing.T) {
	h, _ := offlineRetentionHub(t)
	for name, body := range map[string]string{
		"foreign key":   `{"otel_env":{"CYBER_OTEL_PROJECT":"p"}}`,
		"lowercase":     `{"otel_env":{"otel_service_name":"x"}}`,
		"empty value":   `{"otel_env":{"OTEL_SERVICE_NAME":""}}`,
		"newline":       `{"otel_env":{"OTEL_SERVICE_NAME":"a\nb"}}`,
		"null":          `{"otel_env":null}`,
		"not an object": `{"otel_env":["OTEL_SERVICE_NAME=x"]}`,
	} {
		rec := settingsPUT(t, h, body)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: save = %d %s, want 400", name, rec.Code, rec.Body.String())
		}
		if len(h.settings.OtelEnv()) != 0 {
			t.Fatalf("%s: rejected save still wrote otel_env: %v", name, h.settings.OtelEnv())
		}
	}
}
