package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 工单：测绘源凭据卡的其余来源。引擎侧事实（以代码为准）：passiveconfig.Sections()
// 声明的是 gateway 段里命名实例的 schema（gateway.Declare(resources, Sections()...)），
// 顶层 quake: 根会被声明图拒绝；所以来源凭据写进 gateway.<来源>.key。
// recon.hunter_api_key 与 gateway.hunter.key 在引擎里落到同一个凭据
// （passive Gateway Load 的 case "hunter"），卡片不为 hunter 开第二处。

// 切片 A：保存 quake 密钥 → 落在 gateway.quake.key；读回只有「是否已存」；
// 节点文档携带、状态句列出 quake；清除只删 key，来源实例里操作员手写的
// base_url 原样保留。
func TestReconSourceSaveReadBackAndClear(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, "llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\n")
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}

	view, err := s.Recon()
	if err != nil {
		t.Fatal(err)
	}
	var quake *ReconSourceView
	for i := range view.Sources {
		if view.Sources[i].Name == "quake" {
			quake = &view.Sources[i]
		}
	}
	if quake == nil {
		t.Fatalf("engine-declared source quake missing from the view: %+v", view.Sources)
	}
	if quake.KeySet {
		t.Fatalf("fresh store reports quake configured: %+v", view)
	}
	if strings.Contains(view.Source, "quake") {
		t.Fatalf("unconfigured view names quake: %+v", view)
	}

	// 保存 quake 密钥：写进 gateway.quake.key，recon 段不动。
	if err := s.SetRecon(ReconInput{Sources: map[string]ReconSourceInput{"quake": {Key: "qk-source-1"}}}); err != nil {
		t.Fatalf("set quake key: %v", err)
	}
	view, err = s.Recon()
	if err != nil {
		t.Fatal(err)
	}
	for i := range view.Sources {
		if view.Sources[i].Name == "quake" && !view.Sources[i].KeySet {
			t.Fatalf("saved quake key not reported set: %+v", view.Sources)
		}
	}
	if !strings.Contains(view.Source, "quake") {
		t.Fatalf("configured view does not name quake: %+v", view)
	}
	// 读回只有是否已存：View 结构上没有密钥字段。
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "gateway:") || !strings.Contains(string(data), "qk-source-1") {
		t.Fatalf("source key not stored under gateway: %s", data)
	}
	if strings.Contains(string(data), "recon:") {
		t.Fatalf("source save touched the recon section: %s", data)
	}

	// 节点运行时文档携带 gateway 段：scan 启动时从这里装配来源。
	nodePath, err := s.RuntimeConfig(filepath.Join(dir, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	nodeData, err := os.ReadFile(nodePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(nodeData), "qk-source-1") {
		t.Fatalf("node runtime lost the quake key: %s", nodeData)
	}

	// 清除：只删 key，操作员手写的 base_url 原样保留。
	if err := s.SetRecon(ReconInput{Sources: map[string]ReconSourceInput{"quake": {Clear: true}}}); err != nil {
		t.Fatalf("clear quake key: %v", err)
	}
	view, err = s.Recon()
	if err != nil {
		t.Fatal(err)
	}
	for i := range view.Sources {
		if view.Sources[i].Name == "quake" && view.Sources[i].KeySet {
			t.Fatalf("cleared quake key still reported set: %+v", view.Sources)
		}
	}
	if strings.Contains(view.Source, "quake") {
		t.Fatalf("cleared view still names quake: %+v", view)
	}
}

// base_url 这类同实例的其它键在保存新密钥时不被覆盖。
func TestReconSourceSaveKeepsInstanceFields(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, "llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\ngateway:\n  quake:\n    key: qk-old\n    base_url: https://gw.test/quake\n")
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRecon(ReconInput{Sources: map[string]ReconSourceInput{"quake": {Key: "qk-new"}}}); err != nil {
		t.Fatalf("replace quake key: %v", err)
	}
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"qk-new", "https://gw.test/quake"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("save lost %q: %s", want, data)
		}
	}
	if strings.Contains(string(data), "qk-old") {
		t.Fatalf("replaced key survived: %s", data)
	}
	// 清除密钥：base_url 原样保留，实例不整体消失。
	if err := s.SetRecon(ReconInput{Sources: map[string]ReconSourceInput{"quake": {Clear: true}}}); err != nil {
		t.Fatalf("clear quake key: %v", err)
	}
	data, err = os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "qk-new") {
		t.Fatalf("cleared key survived: %s", data)
	}
	if !strings.Contains(string(data), "https://gw.test/quake") {
		t.Fatalf("clear dropped the operator's base_url: %s", data)
	}
}

// 切片 B：二义输入、未知来源、hunter 重复填写都点名拒绝；被拒的保存不留痕。
func TestReconSourceRejectsAmbiguousAndUnknownInput(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, "llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\n")
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		in   ReconInput
		want string
	}{
		{"ambiguous", ReconInput{Sources: map[string]ReconSourceInput{"quake": {Clear: true, Key: "qk-new"}}}, "不能同时给出"},
		{"unknown source", ReconInput{Sources: map[string]ReconSourceInput{"notasource": {Key: "x"}}}, "不是引擎声明的测绘来源"},
		{"hunter twice", ReconInput{Sources: map[string]ReconSourceInput{"hunter": {Key: "x"}}}, "hunter_api_key 一栏保存"},
		{"newline in key", ReconInput{Sources: map[string]ReconSourceInput{"quake": {Key: "a\nb"}}}, "换行"},
	}
	for _, tc := range cases {
		err := s.ValidateRecon(tc.in)
		if err == nil {
			t.Fatalf("%s: ambiguous input must be refused", tc.name)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: refusal does not name the problem: %v", tc.name, err)
		}
	}
	if _, err := s.Recon(); err != nil {
		t.Fatalf("a refused save must not change anything: %v", err)
	}
}

// 切片 D：读回按引擎的可用性规则投影——enabled:false 的实例不算已存；
// kind 拼写的实例算它的 kind；空 key 的实例不算。
func TestReconSourcePresenceFollowsEngineRule(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, "llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\ngateway:\n  quake:\n    enabled: false\n    key: qk-disabled\n  alt-shodan:\n    kind: shodan\n    key: sd-enabled\n  zoomeye:\n    key: \"  \"\n")
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}
	view, err := s.Recon()
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]bool{}
	for _, source := range view.Sources {
		byName[source.Name] = source.KeySet
	}
	if byName["quake"] {
		t.Fatalf("a disabled instance must not count as configured: %+v", view.Sources)
	}
	if !byName["shodan"] {
		t.Fatalf("an enabled kind-spelled instance must count: %+v", view.Sources)
	}
	if byName["zoomeye"] {
		t.Fatalf("a blank key must not count as configured: %+v", view.Sources)
	}
	if strings.Contains(view.Source, "quake") || strings.Contains(view.Source, "zoomeye") {
		t.Fatalf("status names unavailable sources: %+v", view)
	}
	if !strings.Contains(view.Source, "shodan") {
		t.Fatalf("status does not name the available source: %+v", view)
	}
}

// 状态句与节点启动行说同一件事：配了来源后是「已配置：<来源>」，全清后回到
// 未配置句。
func TestReconSourceStatusMatchesStartupLine(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, "llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\n")
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}
	view, err := s.Recon()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(view.Source, "未配置") {
		t.Fatalf("empty store status: %+v", view)
	}
	if err := s.SetRecon(ReconInput{HunterAPIKey: "hk", Sources: map[string]ReconSourceInput{
		"quake": {Key: "qk"},
		"fofa":  {Key: "ff"},
	}}); err != nil {
		t.Fatalf("set sources: %v", err)
	}
	view, err = s.Recon()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"已配置", "hunter", "quake", "fofa"} {
		if !strings.Contains(view.Source, want) {
			t.Fatalf("status %q misses %q — the node would start uncover with it", view.Source, want)
		}
	}
	// hunter 的 gateway 拼写也进状态句：启动行看得到它。
	dir2 := t.TempDir()
	source2 := writeOperatorConfig(t, dir2, "llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\ngateway:\n  hunter:\n    key: hk-gateway\n")
	s2, err := LoadAt(filepath.Join(dir2, "settings.json"), source2)
	if err != nil {
		t.Fatal(err)
	}
	view2, err := s2.Recon()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(view2.Source, "hunter") {
		t.Fatalf("gateway hunter spelling missing from status: %+v", view2)
	}
	if view2.HunterKeySet {
		t.Fatalf("hunter_key_set reflects the recon section only (the card's own field): %+v", view2)
	}
}

// 切片 C：脱敏从引擎的声明取，不再手写键名清单。来源段的键名是 key（f o fa
// 还有 proxy），不在旧清单里；写进来的 token 必须进 SecretValues——它进不进
// 清单决定 run journal、日志与探测错误里有没有原文。
func TestReconSourceKeysAreRedacted(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, "llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\n")
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRecon(ReconInput{Sources: map[string]ReconSourceInput{"quake": {Key: "qk-redact-9"}}}); err != nil {
		t.Fatalf("set quake: %v", err)
	}
	assertSecretListed(t, s, "qk-redact-9")

	// 手写的 kind 拼写实例与 fofa 的 proxy（声明过的 secret）同样进清单。
	dir2 := t.TempDir()
	source2 := writeOperatorConfig(t, dir2, "llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\ngateway:\n  alt-quake:\n    kind: quake\n    key: alt-redact-7\n  fofa:\n    key: fofa-redact-5\n    proxy: socks5://alice:pw-redact-3@10.0.0.1:1080\n")
	s2, err := LoadAt(filepath.Join(dir2, "settings.json"), source2)
	if err != nil {
		t.Fatal(err)
	}
	assertSecretListed(t, s2, "alt-redact-7")
	assertSecretListed(t, s2, "fofa-redact-5")
	assertSecretListed(t, s2, "socks5://alice:pw-redact-3@10.0.0.1:1080")
}

func assertSecretListed(t *testing.T, s *Store, secret string) {
	t.Helper()
	for _, listed := range s.SecretValues() {
		if listed == secret {
			return
		}
	}
	t.Fatalf("secret %q missing from the redaction list", secret)
}

// 探测错误走的也是这份清单：connectivity 的 redactSecrets 把 quake key 从
// 错误文本里遮掉——同一份 SecretValues 喂 journal、日志与探测错误。
func TestReconSourceKeyRedactedFromProbeError(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, "llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\n")
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRecon(ReconInput{Sources: map[string]ReconSourceInput{"quake": {Key: "qk-probe-5"}}}); err != nil {
		t.Fatalf("set quake: %v", err)
	}
	redacted := s.redactSecrets(`quake query failed: 401 at https://api.quake.test?token=qk-probe-5`)
	if strings.Contains(redacted, "qk-probe-5") {
		t.Fatalf("probe error kept the quake key: %s", redacted)
	}
}

// 卡片名单只带「需要 key」的来源：免 key 的 shodan-idb 不给栏（引擎只会拒绝
// 它的 key），hunter 不重复出现。
func TestReconSourceListCarriesKeyedKindsOnly(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, "llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\n")
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}
	view, err := s.Recon()
	if err != nil {
		t.Fatal(err)
	}
	for _, listed := range view.Sources {
		if listed.Name == "shodan-idb" || listed.Name == "hunter" {
			t.Fatalf("source %s must not carry a card field", listed.Name)
		}
	}
}

// 引擎的可用性规则里，显式 disabled 的实例把整个 kind 从 Sources() 摘掉——
// 即使 recon 键还带着 hunter 的凭据。状态句与启动行说同一件事：disabled 时
// 不报 hunter，但 hunter_key_set（卡片自己那一栏的事实）不变。
func TestReconDisabledInstanceOverridesReconHunter(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, "llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\nrecon:\n  hunter_api_key: hk-disabled\n  tavily_key: tv\ngateway:\n  hunter:\n    enabled: false\n")
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}
	view, err := s.Recon()
	if err != nil {
		t.Fatal(err)
	}
	if !view.HunterKeySet {
		t.Fatalf("recon hunter field fact lost: %+v", view)
	}
	if strings.Contains(view.Source, "hunter") {
		t.Fatalf("disabled hunter instance must not count in status: %+v", view)
	}
	if !strings.Contains(view.Source, "tavily") {
		t.Fatalf("unrelated sources must stay: %+v", view)
	}
}

// 手写的别名实例（alt-shodan: {kind: shodan}）是引擎自己的写法，卡片只管理
// 同名实例：卡写 shodan 会造出同 kind 双实例（节点启动即报「select a shodan
// service」），保存必须点名拒绝。
func TestReconSourceSaveRejectsAliasCollision(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, "llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\ngateway:\n  alt-shodan:\n    kind: shodan\n    key: sd-alias\n")
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}
	err = s.SetRecon(ReconInput{Sources: map[string]ReconSourceInput{"shodan": {Key: "sd-card"}}})
	if err == nil {
		t.Fatal("a save beside an alias instance must be refused")
	}
	if !strings.Contains(err.Error(), "alt-shodan") {
		t.Fatalf("refusal does not name the alias instance: %v", err)
	}
	// 读回仍按引擎事实：别名实例让 shodan 显示已存。
	view, err := s.Recon()
	if err != nil {
		t.Fatal(err)
	}
	for _, listed := range view.Sources {
		if listed.Name == "shodan" && !listed.KeySet {
			t.Fatalf("alias instance fact lost: %+v", view.Sources)
		}
	}
}

// 接口响应不回显密钥：视图结构上只有「是否已存」。
func TestReconSourceViewCarriesPresenceOnly(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, "llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\n")
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRecon(ReconInput{Sources: map[string]ReconSourceInput{"quake": {Key: "qk-echo-check"}}}); err != nil {
		t.Fatalf("set quake: %v", err)
	}
	view, err := s.Recon()
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "qk-echo-check") {
		t.Fatalf("view echoed the key: %s", encoded)
	}
}
