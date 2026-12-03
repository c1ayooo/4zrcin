package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 账号链的校验、存储、投影与 harness 镜像。Route 为空时一切行为与今天
// 一致，由本包既有测试守卫；这里只测新增路径。

func validRoute() Route {
	return Route{
		Connections: []Connection{
			{ID: "conn-a", Label: "A 家", BaseURL: "https://a.example.com/v1", Provider: "openai", Model: "model-a", ContextWindow: 128000},
			{ID: "conn-b", Label: "B 家", BaseURL: "https://b.example.com/v1", Model: "model-b"},
		},
		Keys: []Key{
			{ID: "k1", ConnectionID: "conn-a", Label: "A1 主号", APIKey: "sk-aaaa-1111"},
			{ID: "k2", ConnectionID: "conn-a", Label: "A2 备用", APIKey: "sk-aaaa-2222"},
			{ID: "k3", ConnectionID: "conn-b", Label: "B1", APIKey: "sk-bbbb-3333"},
		},
	}
}

func TestRouteValidateAcceptsValidRoute(t *testing.T) {
	if err := validRoute().Validate(); err != nil {
		t.Fatalf("valid route rejected: %v", err)
	}
}

func TestRouteValidateRejections(t *testing.T) {
	pin := validRoute()
	pin.Pinned = "k2"
	if err := pin.Validate(); err != nil {
		t.Fatalf("pinned route rejected: %v", err)
	}
	pin.StrictPin = true
	if err := pin.Validate(); err != nil {
		t.Fatalf("strict pinned route rejected: %v", err)
	}
	cases := []struct {
		name string
		mut  func(*Route)
		want string
	}{
		{"no keys", func(r *Route) { r.Keys = nil }, "至少一个"},
		{"dup connection id", func(r *Route) { r.Connections[1].ID = "conn-a" }, "id 重复"},
		{"dup connection label", func(r *Route) { r.Connections[1].Label = "A 家" }, "名称重复"},
		{"dup key id", func(r *Route) { r.Keys[2].ID = "k1" }, "id 重复"},
		{"dup key label in connection", func(r *Route) { r.Keys[1].Label = "A1 主号" }, "名称重复"},
		{"dup secret in connection", func(r *Route) { r.Keys[1].APIKey = "sk-aaaa-1111" }, "相同"},
		{"chain not contiguous", func(r *Route) {
			r.Keys[1], r.Keys[2] = r.Keys[2], r.Keys[1] // a b a 顺序
		}, "连续"},
		{"unknown connection", func(r *Route) { r.Keys[0].ConnectionID = "conn-x" }, "未知连接"},
		{"bad base_url", func(r *Route) { r.Connections[0].BaseURL = "not a url" }, "base_url"},
		{"empty model", func(r *Route) { r.Connections[0].Model = "" }, "模型"},
		{"bad provider", func(r *Route) { r.Connections[0].Provider = "gemini" }, "协议"},
		{"negative window", func(r *Route) { r.Connections[0].ContextWindow = -1 }, "负"},
		{"pinned unknown", func(r *Route) { r.Pinned = "k9" }, "pinned"},
		{"pinned disabled", func(r *Route) { r.Keys[1].Disabled = true; r.Pinned = "k2" }, "pinned"},
		{"new key without secret", func(r *Route) { r.Keys = append(r.Keys, Key{ID: "k4", ConnectionID: "conn-b", Label: "B2"}) }, "必须带"},
		{"strict without pin", func(r *Route) { r.StrictPin = true }, "strict_pin"},
		{"all keys disabled", func(r *Route) {
			for i := range r.Keys {
				r.Keys[i].Disabled = true
			}
		}, "至少一个"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := validRoute()
			tc.mut(&r)
			err := r.Validate()
			if err == nil {
				t.Fatalf("expected rejection containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not mention %q", err.Error(), tc.want)
			}
		})
	}
}

// 采用规则：路由从无到有的第一次保存，链上第一个号可不带 Key，继承当前生效 Key。
func TestSetRouteAdoptsCurrentKeyOnFirstSave(t *testing.T) {
	dir := t.TempDir()
	harness := filepath.Join(dir, "cyber.yaml")
	body := `llm:
    active_profile: main
    providers:
        - id: main
          provider: openai
          base_url: https://old.example.com/v1
          api_key: sk-legacy-key
          model: old-model
`
	if err := os.WriteFile(harness, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := LoadAt(filepath.Join(dir, "settings.json"), harness)
	if err != nil {
		t.Fatal(err)
	}
	r := validRoute()
	r.Keys[0].APIKey = "" // 第一个号不带 Key → 继承
	if err := store.SetRoute(r); err != nil {
		t.Fatalf("SetRoute: %v", err)
	}
	got, ok := store.Route()
	if !ok || got.Keys[0].APIKey != "sk-legacy-key" {
		t.Fatalf("adoption failed: ok=%v key=%q", ok, got.Keys[0].APIKey)
	}
}

// 空 Key 表示保留已存值（按 key id 合并）；全新 Key 不带 Key 是错误。
func TestSetRouteKeepsStoredSecrets(t *testing.T) {
	dir := t.TempDir()
	store, err := LoadAt(filepath.Join(dir, "settings.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetRoute(validRoute()); err != nil {
		t.Fatal(err)
	}
	r := validRoute()
	r.Keys[1].APIKey = "" // 保留
	r.Keys[2].APIKey = "sk-bbbb-3333"
	r.Keys = append(r.Keys, Key{ID: "k4", ConnectionID: "conn-b", Label: "B2"}) // 新号无 Key → 拒绝
	err = store.SetRoute(r)
	if err == nil || !strings.Contains(err.Error(), "必须带") {
		t.Fatalf("new key without secret: err=%v", err)
	}
	// 只保留，不加新号
	r.Keys = r.Keys[:3]
	if err := store.SetRoute(r); err != nil {
		t.Fatalf("keep stored secret: %v", err)
	}
	got, _ := store.Route()
	if got.Keys[1].APIKey != "sk-aaaa-2222" {
		t.Fatalf("stored secret not kept: %q", got.Keys[1].APIKey)
	}
}

// 只保存模型时，已存的路由不丢。
func TestSaveModelKeepsRoute(t *testing.T) {
	dir := t.TempDir()
	store, err := LoadAt(filepath.Join(dir, "settings.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetRoute(validRoute()); err != nil {
		t.Fatal(err)
	}
	route, ok := store.Route()
	if !ok {
		t.Fatal("route lost before model save")
	}
	m, err := route.Project("k3")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(File{Model: m}); err != nil {
		t.Fatal(err)
	}
	got, ok := store.Route()
	if !ok || len(got.Keys) != 3 {
		t.Fatalf("route lost on model save: ok=%v keys=%d", ok, len(got.Keys))
	}
}

// 投影 = 连接字段 + 号 secret；经现有 Save 写入 harness 文件后只有活动条目变化。
func TestRouteProjectAndHarnessMirror(t *testing.T) {
	dir := t.TempDir()
	harness := filepath.Join(dir, "cyber.yaml")
	body := `# 操作员注释必须保留
llm:
    active_profile: main
    providers:
        - id: main
          provider: openai
          base_url: https://old.example.com/v1
          api_key: sk-legacy-key
          model: old-model
        - id: manual
          provider: anthropic
          base_url: https://manual.example.com
          api_key: sk-manual
          model: manual-model
agent:
    tools_enabled: true
`
	if err := os.WriteFile(harness, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := LoadAt(filepath.Join(dir, "settings.json"), harness)
	if err != nil {
		t.Fatal(err)
	}
	r := validRoute()
	if err := store.SetRoute(r); err != nil {
		t.Fatal(err)
	}
	// k3 属于 conn-b：投影字段来自 conn-b，secret 来自 k3。
	route, ok := store.Route()
	if !ok {
		t.Fatal("route lost")
	}
	m, err := route.Project("k3")
	if err != nil {
		t.Fatal(err)
	}
	if m.BaseURL != "https://b.example.com/v1" || m.Model != "model-b" || m.Provider != "" || m.APIKey != "sk-bbbb-3333" || m.ContextWindow != 0 {
		t.Fatalf("projection = %+v", m)
	}
	if err := store.Save(File{Model: m}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(harness)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, want := range []string{
		"# 操作员注释必须保留",
		"base_url: https://b.example.com/v1",
		"api_key: sk-bbbb-3333",
		"model: model-b",
		"active_profile: main",
		"id: manual",
		"base_url: https://manual.example.com",
		"api_key: sk-manual",
		"tools_enabled: true",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("harness file lost %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "https://old.example.com") || strings.Contains(text, "old-model") {
		t.Fatalf("active entry not rewritten:\n%s", text)
	}
}

func TestSecretValuesIncludeRouteKeys(t *testing.T) {
	dir := t.TempDir()
	store, err := LoadAt(filepath.Join(dir, "settings.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetRoute(validRoute()); err != nil {
		t.Fatal(err)
	}
	secrets := store.SecretValues()
	for _, want := range []string{"sk-aaaa-1111", "sk-aaaa-2222", "sk-bbbb-3333"} {
		found := false
		for _, s := range secrets {
			if s == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("SecretValues missing %q: %v", want, secrets)
		}
	}
}

func TestKeyHint(t *testing.T) {
	if got := KeyHint(""); got != "" {
		t.Fatalf("empty hint = %q", got)
	}
	if got := KeyHint("sk-aaaa-1111"); got != "····1111" {
		t.Fatalf("hint = %q", got)
	}
}
