package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/c1ayooo/4znotify/notify"
	"github.com/c1ayooo/4zrcin/internal/imhub"
)

// notifyHubFixture 构造一个只挂通知组件的 hub：通知 handler 只依赖这两个字段。
func notifyHubFixture(t *testing.T) *hub {
	t.Helper()
	st, err := notify.OpenStore(filepath.Join(t.TempDir(), "notify.json"))
	if err != nil {
		t.Fatal(err)
	}
	return &hub{notifyStore: st, notifier: notify.NewEngine(st, nil, nil)}
}

func notifyRequest(t *testing.T, h *hub, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	rec := httptest.NewRecorder()
	h.serveNotify(rec, req)
	return rec
}

func TestNotifyChannelCRUDAndMasking(t *testing.T) {
	h := notifyHubFixture(t)
	secret := "https://oapi.dingtalk.com/robot/send?access_token=supersecret"

	// 新建：必填缺失被拒。
	if rec := notifyRequest(t, h, http.MethodPost, "/api/notify/channels",
		map[string]any{"name": "", "kind": "dingtalk", "config": map[string]any{}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("空名称应 400，得到 %d", rec.Code)
	}
	// 新建：非法 kind 被拒。
	if rec := notifyRequest(t, h, http.MethodPost, "/api/notify/channels",
		map[string]any{"name": "x", "kind": "nope", "config": map[string]any{}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("非法 kind 应 400，得到 %d", rec.Code)
	}
	// 新建：合法 dingtalk 通道。
	rec := notifyRequest(t, h, http.MethodPost, "/api/notify/channels", map[string]any{
		"name": "告警群", "kind": "dingtalk", "enabled": true,
		"config": map[string]any{"webhook": secret, "secret": "SECxxx"},
		"events": []string{"vuln_recorded"}, "min_severity": "high",
		"mode": "realtime",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("新建应 200，得到 %d：%s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID     string         `json:"id"`
		Config map[string]any `json:"config"`
		Secret []string       `json:"secret_keys"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.ID == "" || len(created.Secret) == 0 {
		t.Fatalf("应返回 id 与 secret_keys：%s", rec.Body.String())
	}
	// 回显必须是掩码，不能把凭据原样吐给浏览器。
	if got, _ := created.Config["webhook"].(string); got == secret {
		t.Fatal("webhook 凭据未掩码")
	}

	// 更新：掩码值原样回传=保留原值（凭据不丢）。
	rec = notifyRequest(t, h, http.MethodPut, "/api/notify/channels/"+created.ID, map[string]any{
		"name": "告警群2", "enabled": true, "mode": "digest",
		"config": created.Config, "events": []string{"vuln_recorded", "run_failed"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("更新应 200，得到 %d：%s", rec.Code, rec.Body.String())
	}
	stored := h.notifyStore.View().Channels[0]
	if stored.Name != "告警群2" || stored.Mode != notify.ModeDigest {
		t.Fatalf("更新未生效：%+v", stored)
	}
	if got, _ := stored.Config["webhook"].(string); got != secret {
		t.Fatal("掩码回传应保留库中原凭据")
	}

	// 删除。
	rec = notifyRequest(t, h, http.MethodDelete, "/api/notify/channels/"+created.ID, nil)
	if rec.Code != http.StatusOK || len(h.notifyStore.View().Channels) != 0 {
		t.Fatalf("删除应 200 且清空列表，得到 %d", rec.Code)
	}
}

func TestNotifyChannelUpdateRejectsDestinationSwapWithoutSecrets(t *testing.T) {
	h := notifyHubFixture(t)
	rec := notifyRequest(t, h, http.MethodPost, "/api/notify/channels", map[string]any{
		"name": "w", "kind": "dingtalk", "enabled": true,
		"config": map[string]any{"webhook": "https://a.example/robot/send?access_token=x", "secret": "SEC1"},
	})
	var created struct {
		ID     string         `json:"id"`
		Config map[string]any `json:"config"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	// 只改目标地址、凭据保持掩码：必须被拒，否则真凭据会被发到新地址。
	rec = notifyRequest(t, h, http.MethodPut, "/api/notify/channels/"+created.ID, map[string]any{
		"enabled": true, "config": map[string]any{
			"webhook": "https://evil.example/robot/send?access_token=y", "secret": created.Config["secret"],
		},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("改地址不重新表态凭据应 400，得到 %d：%s", rec.Code, rec.Body.String())
	}
}

// 失败原因：/api/notify/im 过去只读 im_bot，飞书已在通知通道配好却仍要求
// 在 IM 面板重填；若直接回传通道密钥又绕过掩码。这里锁住 API 的来源回显
// 与「密钥不出现在响应里」。
func TestNotifyIMPayloadDerivesFeishuFromChannel(t *testing.T) {
	h := notifyHubFixture(t)
	h.im = imhub.New(context.Background(), h.notifyStore, nil, nil, t.TempDir())
	const secret = "channel-secret-abcdef"
	f := h.notifyStore.View()
	f.Channels = []notify.ChannelConfig{{
		ID: "nfeishu01", Name: "飞书安全报告", Kind: notify.KindFeishu, Enabled: true,
		Config: map[string]any{"mode": "app", "app_id": "cli_from_channel", "app_secret": secret},
	}}
	if err := h.notifyStore.Save(f); err != nil {
		t.Fatal(err)
	}

	rec := notifyRequest(t, h, http.MethodGet, "/api/notify/im", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/notify/im 应 200，得到 %d：%s", rec.Code, rec.Body.String())
	}
	if bytes.Contains(rec.Body.Bytes(), []byte(secret)) {
		t.Fatal("/api/notify/im 不能回传通知通道的明文密钥")
	}
	var payload struct {
		Feishu struct {
			Source          string `json:"source"`
			SourceChannelID string `json:"source_channel_id"`
			AppID           string `json:"app_id"`
			SecretSet       bool   `json:"app_secret_set"`
		} `json:"feishu"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Feishu.Source != imhub.FeishuSourceNotifyChannel || payload.Feishu.SourceChannelID != "nfeishu01" {
		t.Fatalf("飞书应标记为沿用通知通道，得到 %+v", payload.Feishu)
	}
	if payload.Feishu.AppID != "cli_from_channel" || !payload.Feishu.SecretSet {
		t.Fatalf("应回显脱敏 App ID 与已配置标记，得到 %+v", payload.Feishu)
	}
}

func TestNotifyMetaEventDetails(t *testing.T) {
	h := notifyHubFixture(t)
	rec := notifyRequest(t, h, http.MethodGet, "/api/notify/meta", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("meta 应 200，得到 %d", rec.Code)
	}
	var meta struct {
		EventKinds   []map[string]string `json:"event_kinds"`
		EventDetails map[string][]struct {
			Key   string `json:"key"`
			Label string `json:"label"`
		} `json:"event_details"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	list, ok := meta.EventDetails["github_finding"]
	if !ok || len(list) == 0 {
		t.Fatalf("event_details 应声明 github_finding，得到 %v", meta.EventDetails)
	}
	if list[0].Key != "category" || list[0].Label != "类别" {
		t.Fatalf("目录首项应为 category/类别，得到 %+v", list[0])
	}
	found := false
	for _, k := range meta.EventKinds {
		if k["id"] == "github_finding" {
			found = true
		}
	}
	if !found {
		t.Fatal("event_kinds 应包含 github_finding")
	}
}

func TestNotifyChannelDetailsValidation(t *testing.T) {
	h := notifyHubFixture(t)
	base := map[string]any{
		"name": "x", "kind": "dingtalk", "enabled": true,
		"config": map[string]any{"webhook": "https://oapi.dingtalk.com/robot/send?access_token=x", "secret": "SEC1"},
	}
	// 非法 key：400，且错误里要列出可选值。
	bad := map[string]any{"details": []string{"repo", "bogus"}}
	for k, v := range base {
		bad[k] = v
	}
	rec := notifyRequest(t, h, http.MethodPost, "/api/notify/channels", bad)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("未知 details key 应 400，得到 %d：%s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte("repo")) {
		t.Fatalf("错误里应列出可选值，得到 %s", rec.Body.String())
	}

	// 空数组合法。
	empty := map[string]any{"details": []string{}}
	for k, v := range base {
		empty[k] = v
	}
	if rec := notifyRequest(t, h, http.MethodPost, "/api/notify/channels", empty); rec.Code != http.StatusOK {
		t.Fatalf("空 details 应 200，得到 %d：%s", rec.Code, rec.Body.String())
	}

	// 合法子集：保存并回显。
	good := map[string]any{"details": []string{"repo", "path"}}
	for k, v := range base {
		good[k] = v
	}
	rec = notifyRequest(t, h, http.MethodPost, "/api/notify/channels", good)
	if rec.Code != http.StatusOK {
		t.Fatalf("合法 details 应 200，得到 %d：%s", rec.Code, rec.Body.String())
	}
	var dto struct {
		Details []string `json:"details"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &dto)
	if len(dto.Details) != 2 || dto.Details[0] != "repo" {
		t.Fatalf("回显 details 应原样，得到 %v", dto.Details)
	}
	if got := h.notifyStore.View().Channels[len(h.notifyStore.View().Channels)-1].Details; len(got) != 2 {
		t.Fatalf("库内应保存 details，得到 %v", got)
	}
}

func TestNotifyMetaAndDeliveries(t *testing.T) {
	h := notifyHubFixture(t)
	rec := notifyRequest(t, h, http.MethodGet, "/api/notify/meta", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("meta 应 200，得到 %d", rec.Code)
	}
	var meta struct {
		EventKinds []map[string]string `json:"event_kinds"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &meta)
	if len(meta.EventKinds) == 0 {
		t.Fatal("meta 应下发事件类型枚举")
	}
	rec = notifyRequest(t, h, http.MethodGet, "/api/notify/deliveries", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("deliveries 应 200，得到 %d", rec.Code)
	}
}

// auto_report 已退役（生成开关在项目清单）。通道能力决定它能不能接收一份
// 报告：飞书要应用模式且配了知识库空间，群机器人要声明 AutoReporter。把通知
// 通道当成"打开/关闭自动报告"的开关会重新制造两个真值来源。
func TestAutoReportCapableOnlyDestinations(t *testing.T) {
	cases := []struct {
		name string
		c    notify.ChannelConfig
		want bool
	}{
		{"飞书应用模式带知识库", notify.ChannelConfig{Kind: notify.KindFeishu,
			Config: map[string]any{"mode": "app", "wiki_space": "CyberSecurity"}}, true},
		{"飞书应用模式没配知识库", notify.ChannelConfig{Kind: notify.KindFeishu,
			Config: map[string]any{"mode": "app", "wiki_space": "  "}}, false},
		{"飞书群机器人", notify.ChannelConfig{Kind: notify.KindFeishu,
			Config: map[string]any{"mode": "webhook", "webhook": "https://x"}}, false},
		{"钉钉拆条直投", notify.ChannelConfig{Kind: notify.KindDingTalk,
			Config: map[string]any{"webhook": "https://x"}}, true},
		{"企微拆条直投", notify.ChannelConfig{Kind: notify.KindWeCom,
			Config: map[string]any{"webhook": "https://x"}}, true},
		{"通用 webhook 不是报告目的地", notify.ChannelConfig{Kind: notify.KindWebhook,
			Config: map[string]any{"url": "https://x"}}, false},
		{"telegram 不是报告目的地", notify.ChannelConfig{Kind: notify.KindTelegram,
			Config: map[string]any{"bot_token": "1:x", "chat_id": "1"}}, false},
	}
	for _, tc := range cases {
		if got := autoReportCapable(tc.c); got != tc.want {
			t.Errorf("%s: autoReportCapable = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// 旧的 auto_report 键不能再被写回通道配置：留着它会让 4znotify 的 Validate
// 在清空知识库（或把飞书切回群机器人）时报一个表单里看不到的错。
func TestNotifySaveDropsRetiredAutoReport(t *testing.T) {
	h := notifyHubFixture(t)
	rec := notifyRequest(t, h, http.MethodPost, "/api/notify/channels", map[string]any{
		"name": "告警群", "kind": "dingtalk", "enabled": true,
		"config": map[string]any{
			"webhook":     "https://oapi.dingtalk.com/robot/send?access_token=x",
			"auto_report": true,
		},
		"events": []string{"vuln_recorded"}, "mode": "realtime",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("新建通道应 200，得到 %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID     string         `json:"id"`
		Config map[string]any `json:"config"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if _, ok := created.Config["auto_report"]; ok {
		t.Fatalf("退役的 auto_report 仍被写入：%v", created.Config)
	}

	// 局部更新同样丢弃：请求体带回来也不能落库。
	rec = notifyRequest(t, h, http.MethodPut, "/api/notify/channels/"+created.ID, map[string]any{
		"name": "告警群", "kind": "dingtalk", "enabled": true,
		"config": map[string]any{"auto_report": true},
		"events": []string{"vuln_recorded"}, "mode": "realtime",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("更新通道应 200，得到 %d %s", rec.Code, rec.Body.String())
	}
	h.notifyStore.View().Channels[0].Config["auto_report"] = true // 模拟旧配置文件里的历史键
	rec = notifyRequest(t, h, http.MethodPut, "/api/notify/channels/"+created.ID, map[string]any{
		"name": "告警群", "kind": "dingtalk", "enabled": true,
		"config": map[string]any{}, "events": []string{"vuln_recorded"}, "mode": "realtime",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("再更新通道应 200，得到 %d %s", rec.Code, rec.Body.String())
	}
	if _, ok := h.notifyStore.View().Channels[0].Config["auto_report"]; ok {
		t.Fatal("更新后历史 auto_report 仍留在存储里")
	}
}
