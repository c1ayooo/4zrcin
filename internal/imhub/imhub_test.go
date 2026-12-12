package imhub

// IM 网关的复现测试。失败原因：掩码写回会把服务端原凭据清空；通知设置保存
// 会把 notify.json 里的 im_bot 段冲掉；聊天没绑项目却仍把消息发给模型；
// 助手草案在 IM 里被当成已确认的派发。这里只测业务层，不接真实平台。

import (
	"context"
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
