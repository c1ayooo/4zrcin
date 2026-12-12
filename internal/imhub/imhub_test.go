package imhub

// IM 网关的复现测试。失败原因：掩码写回会把服务端原凭据清空；通知设置保存
// 会把 notify.json 里的 im_bot 段冲掉；聊天没绑项目却仍把消息发给模型；
// 助手草案在 IM 里被当成已确认的派发；im_bot 没填飞书时不得要求重复配置，
// 也不能把沿用的通知通道密钥写回 im_bot 或回显给浏览器。这里只测业务层，
// 不接真实平台。

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4znotify/notify"
)

func testHub(t *testing.T, turn TurnFunc) (*Hub, *notify.Store, *[]string) {
	t.Helper()
	store, err := notify.OpenStore(filepath.Join(t.TempDir(), "notify.json"))
	if err != nil {
		t.Fatal(err)
	}
	var sent []string
	h := New(context.Background(), store, turn, func() []ProjectOption {
		return []ProjectOption{{ID: "p-1", Name: "测试项目"}}
	}, t.TempDir())
	h.SetSender(func(_, _, text string) error {
		sent = append(sent, text)
		return nil
	})
	return h, store, &sent
}

func TestConfigMaskKeepsSecretsAndReplacesBindings(t *testing.T) {
	current := Config{
		Feishu:   FeishuConfig{Enabled: true, AppID: "cli_old", AppSecret: "secret"},
		Bindings: map[string]string{ChatKey("feishu", "old"): "p-1"},
	}
	next := current.Apply(map[string]any{
		"feishu":   map[string]any{"app_id": "cli_new", "app_secret": SecretMask},
		"bindings": map[string]any{ChatKey("feishu", "new"): "p-1"},
	})
	if next.Feishu.AppSecret != "secret" || next.Feishu.AppID != "cli_new" {
		t.Fatalf("掩码应保留原凭据，得到 %+v", next.Feishu)
	}
	if _, ok := next.Bindings[ChatKey("feishu", "old")]; ok {
		t.Fatal("绑定表应整份替换，旧聊天不该留着")
	}
	cleared := current.Apply(map[string]any{"feishu": map[string]any{"app_secret": ""}})
	if cleared.Feishu.AppSecret != "" {
		t.Fatal("显式空串应清除凭据")
	}
}

func TestNotifySettingsSaveKeepsIMConfig(t *testing.T) {
	store, err := notify.OpenStore(filepath.Join(t.TempDir(), "notify.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Bindings: map[string]string{ChatKey("dingtalk", "cid1"): "p-1"}}
	if err := Save(store, cfg); err != nil {
		t.Fatal(err)
	}
	// 通知设置保存走同一份 Store 的整份 File，IM 段必须原样带过去。
	f := store.View()
	f.BaseURL = "https://console.example"
	if err := store.Save(f); err != nil {
		t.Fatal(err)
	}
	if got := Load(store).Bindings[ChatKey("dingtalk", "cid1")]; got != "p-1" {
		t.Fatalf("IM 绑定被通知设置保存冲掉了：%q", got)
	}
}

// 失败原因：im_bot 没有飞书凭证时，前端只能重新填一遍 App ID/Secret；
// 若回显把通知通道的密钥明文吐出来又等于绕过掩码。派生只发生在服务内部，
// API 只拿到来源与 *_set。
func TestFeishuDerivesFromNotifyChannelWithoutLeakingSecret(t *testing.T) {
	store, err := notify.OpenStore(filepath.Join(t.TempDir(), "notify.json"))
	if err != nil {
		t.Fatal(err)
	}
	const secret = "channel-secret-123456"
	f := store.View()
	f.Channels = []notify.ChannelConfig{{
		ID: "nfeishu01", Name: "飞书安全报告", Kind: notify.KindFeishu, Enabled: true,
		Config: map[string]any{"mode": "app", "app_id": "cli_from_channel", "app_secret": secret},
	}}
	if err := store.Save(f); err != nil {
		t.Fatal(err)
	}

	cfg := LoadEffective(store)
	if cfg.Feishu.AppID != "cli_from_channel" || cfg.Feishu.AppSecret != secret {
		t.Fatalf("应从通知通道派生飞书凭证，得到 %+v", cfg.Feishu)
	}
	if cfg.FeishuSource != FeishuSourceNotifyChannel || cfg.FeishuSourceID != "nfeishu01" || cfg.FeishuSourceName != "飞书安全报告" {
		t.Fatalf("来源信息应指向通知通道，得到 %s/%s/%s", cfg.FeishuSource, cfg.FeishuSourceID, cfg.FeishuSourceName)
	}

	raw, err := json.Marshal(cfg.Payload(""))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secret) {
		t.Fatal("Payload 不能回传明文密钥")
	}
	var payload struct {
		Feishu struct {
			Source          string `json:"source"`
			AppID           string `json:"app_id"`
			SecretSet       bool   `json:"app_secret_set"`
			SourceChannelID string `json:"source_channel_id"`
		} `json:"feishu"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Feishu.Source != FeishuSourceNotifyChannel || payload.Feishu.SourceChannelID != "nfeishu01" {
		t.Fatalf("回显应带来源，得到 %+v", payload.Feishu)
	}
	if payload.Feishu.AppID != "cli_from_channel" || !payload.Feishu.SecretSet {
		t.Fatalf("回显应带脱敏 App ID 与已配置标记，得到 %+v", payload.Feishu)
	}

	// 独立配置优先：im_bot 一旦填了凭证，不再从通知通道派生。
	if err := Save(store, Config{Feishu: FeishuConfig{AppID: "cli_own", AppSecret: "own-secret"}}); err != nil {
		t.Fatal(err)
	}
	own := LoadEffective(store)
	if own.FeishuSource != FeishuSourceIMBot || own.Feishu.AppID != "cli_own" {
		t.Fatalf("独立配置应优先，得到 %+v", own)
	}
}

// 失败原因：保存 IM 开关时前端只提交 enabled，若服务端拿生效视图合并，
// 派生的 app_id/app_secret 会被写进 im_bot，通道日后改凭据 IM 却仍用旧值。
func TestSetConfigNeverPersistsDerivedFeishuCredentials(t *testing.T) {
	h, store, _ := testHub(t, nil)
	f := store.View()
	f.Channels = []notify.ChannelConfig{{
		ID: "nfeishu01", Kind: notify.KindFeishu, Enabled: true,
		Config: map[string]any{"mode": "app", "app_id": "cli_from_channel", "app_secret": "channel-secret"},
	}}
	if err := store.Save(f); err != nil {
		t.Fatal(err)
	}
	if _, err := h.SetConfig(map[string]any{"feishu": map[string]any{"enabled": false}}); err != nil {
		t.Fatal(err)
	}
	saved := Load(store)
	if saved.Feishu.AppID != "" || saved.Feishu.AppSecret != "" {
		t.Fatalf("派生凭证不应写回 im_bot，得到 %+v", saved.Feishu)
	}
}

func TestHandleTextUsesBindingAndReportsDraftButNeverDispatches(t *testing.T) {
	var gotProject, gotText string
	h, store, sent := testHub(t, func(projectID, text string) (TurnResult, error) {
		gotProject, gotText = projectID, text
		return TurnResult{Reply: "现在是暂停状态。", DraftIDs: []string{"d-1"}}, nil
	})
	cfg := Config{Bindings: map[string]string{ChatKey("feishu", "oc-1"): "p-1"}}
	if err := Save(store, cfg); err != nil {
		t.Fatal(err)
	}
	h.HandleText("feishu", "oc-1", "u-1", "m-1", "看看进度")
	if gotProject != "p-1" || gotText != "看看进度" {
		t.Fatalf("助手回合拿错了项目或文本：%s / %s", gotProject, gotText)
	}
	if len(*sent) != 2 || (*sent)[0] != "收到，正在处理…" {
		t.Fatalf("应先给处理中回执，得到 %v", *sent)
	}
	reply := (*sent)[1]
	if !strings.Contains(reply, "现在是暂停状态。") || !strings.Contains(reply, "1 条意图草案") {
		t.Fatalf("回复缺正文或草案提示：%s", reply)
	}
	if !strings.Contains(reply, "确认后才会派发") {
		t.Fatalf("IM 里必须说清草案未派发：%s", reply)
	}
}

func TestUnboundChatAsksForProjectInsteadOfRunningModel(t *testing.T) {
	called := false
	h, _, sent := testHub(t, func(_, _ string) (TurnResult, error) {
		called = true
		return TurnResult{}, nil
	})
	h.HandleText("telegram", "123", "u", "", "跑一下")
	if called {
		t.Fatal("没绑项目就不该开助手回合")
	}
	if len(*sent) != 1 || !strings.Contains((*sent)[0], "/project") {
		t.Fatalf("应告诉操作员先绑定项目：%v", *sent)
	}
}

func TestProjectCommandBindsAndUnbinds(t *testing.T) {
	h, _, sent := testHub(t, nil)
	h.HandleText("wecom", "wx-1", "u", "", "/project")
	if len(*sent) != 1 || !strings.Contains((*sent)[0], "p-1") {
		t.Fatalf("列项目失败：%v", *sent)
	}
	h.HandleText("wecom", "wx-1", "u", "", "/project p-1")
	if h.binding("wecom", "wx-1") != "p-1" {
		t.Fatal("绑定没落盘")
	}
	h.HandleText("wecom", "wx-1", "u", "", "/project off")
	if h.binding("wecom", "wx-1") != "" {
		t.Fatal("解绑没生效")
	}
}
