package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 工单 06：测绘源凭据卡。凭据走引擎 recon 段（hunter_api_key / tavily_key +
// proxy + limit，引擎声明图接受的全部键）；recon 是共享段，Hub 与节点文档都
// 携带，在线推送才能把新密钥送到节点；密钥读回只有「是否已存」（View 结构上
// 没有密钥字段，投影不可能回显）；空段不留壳。
func TestReconCardSaveReadBackAndClear(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, "llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\n")
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}

	// 未配置：卡上如实显示「未配置」，不是编造的可用状态。
	view, err := s.Recon()
	if err != nil {
		t.Fatal(err)
	}
	if view.HunterKeySet || view.TavilyKeySet || !strings.Contains(view.Source, "未配置") {
		t.Fatalf("default view = %+v", view)
	}

	// 保存 hunter 密钥与代理、限额：落在操作员文档的顶层 recon 段。
	in := ReconInput{HunterAPIKey: "hk-123", TavilyKey: "tv-456", Proxy: strPtr("socks5://127.0.0.1:1080"), Limit: intPtr(50)}
	if err := s.SetRecon(in); err != nil {
		t.Fatalf("set recon: %v", err)
	}
	view, err = s.Recon()
	if err != nil {
		t.Fatal(err)
	}
	if !view.HunterKeySet || !view.TavilyKeySet || view.Proxy != "socks5://127.0.0.1:1080" || view.Limit == nil || *view.Limit != 50 {
		t.Fatalf("saved view = %+v", view)
	}
	if strings.Contains(view.Source, "未配置") {
		t.Fatalf("configured view still says unconfigured: %+v", view)
	}

	// 节点运行时文档携带 recon 段（产品段顶层）；Hub 文档也携带（共享段，推送用）。
	nodePath, err := s.RuntimeConfig(filepath.Join(dir, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	nodeData, err := os.ReadFile(nodePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"recon:", "hunter_api_key: hk-123", "tavily_key: tv-456", "proxy: socks5://127.0.0.1:1080", "limit: 50"} {
		if !strings.Contains(string(nodeData), want) {
			t.Fatalf("node runtime lost %q: %s", want, nodeData)
		}
	}
	hubPath, err := s.RuntimeConfig(filepath.Join(dir, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	hubData, err := os.ReadFile(hubPath)
	if err != nil {
		t.Fatal(err)
	}
	// recon is a shared section now: the Hub document carries it so an
	// UpdateConfig push can deliver the key to the node without a restart.
	if !strings.Contains(string(hubData), "recon:") || !strings.Contains(string(hubData), "hunter_api_key: hk-123") {
		t.Fatalf("hub document lost the recon section: %s", hubData)
	}
	sections, err := s.SharedProductSections()
	if err != nil {
		t.Fatal(err)
	}
	if got := sections["recon"]["hunter_api_key"]; got != "hk-123" {
		t.Fatalf("push payload lost the recon key: %v", sections)
	}

	// 空输入不动已存值；differs 如实报「没变」。
	if changed, err := s.ReconDiffers(ReconInput{}); err != nil || changed {
		t.Fatalf("empty input differs = %v (%v)", changed, err)
	}

	// 只改限额：密钥保留。
	if err := s.SetRecon(ReconInput{Limit: intPtr(0)}); err != nil {
		t.Fatalf("limit-only save: %v", err)
	}
	view, err = s.Recon()
	if err != nil {
		t.Fatal(err)
	}
	if !view.HunterKeySet || !view.TavilyKeySet || view.Limit == nil || *view.Limit != 0 {
		t.Fatalf("limit-only save lost keys: %+v", view)
	}

	// 清 hunter 密钥：键删除，其余保留。
	if err := s.SetRecon(ReconInput{ClearHunterKey: true}); err != nil {
		t.Fatalf("clear hunter: %v", err)
	}
	view, err = s.Recon()
	if err != nil {
		t.Fatal(err)
	}
	if view.HunterKeySet || !view.TavilyKeySet {
		t.Fatalf("after clear hunter = %+v", view)
	}
	data, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "hunter_api_key") {
		t.Fatalf("cleared key survived in the document: %s", data)
	}

	// 清掉全部：recon 段整体消失，不留空壳。
	if err := s.SetRecon(ReconInput{ClearTavilyKey: true, Proxy: strPtr(""), ClearLimit: true}); err != nil {
		t.Fatalf("clear rest: %v", err)
	}
	view, err = s.Recon()
	if err != nil {
		t.Fatal(err)
	}
	if view.HunterKeySet || view.TavilyKeySet || view.Proxy != "" || view.Limit != nil {
		t.Fatalf("fully cleared view = %+v", view)
	}
	data, err = os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "recon:") {
		t.Fatalf("cleared recon section left a husk: %s", data)
	}
}

// 打码的代理保存沿用已存凭据（照模型连接代理的先例）；掩码后无已存凭据是错误，
// 不是静默剥掉。
func TestReconProxyMaskRoundTrip(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, "llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\n")
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRecon(ReconInput{Proxy: strPtr("socks5://alice:secret@10.0.0.1:1080")}); err != nil {
		t.Fatalf("set proxy: %v", err)
	}
	view, err := s.Recon()
	if err != nil {
		t.Fatal(err)
	}
	if view.Proxy != "socks5://***@10.0.0.1:1080" {
		t.Fatalf("stored proxy not masked on read: %+v", view)
	}
	// 掩码回传：换主机、保留凭据。
	if err := s.SetRecon(ReconInput{Proxy: strPtr("socks5://***@10.0.0.9:1080")}); err != nil {
		t.Fatalf("masked save: %v", err)
	}
	nodePath, err := s.RuntimeConfig(filepath.Join(dir, "runtime"))
	if err != nil {
		t.Fatal(err)
	}
	nodeData, err := os.ReadFile(nodePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(nodeData), "socks5://alice:secret@10.0.0.9:1080") {
		t.Fatalf("masked save dropped the stored credentials: %s", nodeData)
	}
	// 掩码回传但从未存过凭据：错误点名，不静默剥凭据。
	if err := s.SetRecon(ReconInput{ClearHunterKey: true, ClearTavilyKey: true, Proxy: strPtr(""), ClearLimit: true}); err != nil {
		t.Fatalf("clear all: %v", err)
	}
	err = s.SetRecon(ReconInput{Proxy: strPtr("socks5://***@10.0.0.2:1080")})
	if err == nil {
		t.Fatal("a mask without stored credentials must be refused")
	}
	if !strings.Contains(err.Error(), "掩码") {
		t.Fatalf("refusal does not name the mask: %v", err)
	}
}

// 外壳的校验是引擎的那一份：声明图拒绝的键（比如引擎已不再接受的 credentials
// 映射）在保存时以引擎原话拒绝；读路径把它报出来，不当未配置，保存也不得落笔。
func TestReconRejectsUndeclaredKeys(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, "llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\n")
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRecon(ReconInput{HunterAPIKey: "hk"}); err != nil {
		t.Fatalf("plain save: %v", err)
	}
	profile, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	poisoned := strings.Replace(string(profile), "hunter_api_key: hk", "hunter_api_key: hk\n    credentials:\n      shodan: x", 1)
	if err := os.WriteFile(source, []byte(poisoned), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Recon(); err == nil {
		t.Fatal("a section the engine would reject must be reported on read")
	}
	if err := s.SetRecon(ReconInput{Limit: intPtr(3)}); err == nil {
		t.Fatal("a save onto a poisoned section must be refused")
	}
}

// 同一键的「清除」与「新值」同时给出是二义输入：点名拒绝，不静默挑一边。
func TestReconRejectsClearAndSetTogether(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, "llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\n")
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRecon(ReconInput{HunterAPIKey: "hk"}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	for _, in := range []ReconInput{
		{ClearHunterKey: true, HunterAPIKey: "hk-new"},
		{ClearTavilyKey: true, TavilyKey: "tv-new"},
		{ClearLimit: true, Limit: intPtr(7)},
	} {
		if err := s.ValidateRecon(in); err == nil {
			t.Fatalf("ambiguous input must be refused: %+v", in)
		} else if !strings.Contains(err.Error(), "不能同时给出") {
			t.Fatalf("refusal does not name the ambiguity: %v", err)
		}
	}
	view, err := s.Recon()
	if err != nil || !view.HunterKeySet {
		t.Fatalf("a refused save must not change anything: %+v (%v)", view, err)
	}
}

func strPtr(value string) *string { return &value }
func intPtr(value int) *int       { return &value }

// The config-service payload keeps product sections under extensions. A
// top-level recon key is not a DistributeConfig proto field, so UpdateConfig
// would reject the push and the source would still need a restart. The card
// writes engine-declared source keys into gateway instances, so the gateway
// section must ride the same push or saving a source key would do nothing.
func TestReconConnectConfigCarriesReconUnderExtensions(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, "llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\n")
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRecon(ReconInput{HunterAPIKey: "hk-hot", Sources: map[string]ReconSourceInput{"quake": {Key: "qk-hot"}}}); err != nil {
		t.Fatalf("set recon: %v", err)
	}
	config, err := s.ReconConnectConfig(s.Effective())
	if err != nil {
		t.Fatalf("build config: %v", err)
	}
	if _, topLevel := config["recon"]; topLevel {
		t.Fatalf("recon must ride extensions, not a top-level proto field: %v", config)
	}
	extensions, ok := config["extensions"].(map[string]any)
	if !ok {
		t.Fatalf("extensions = %T %v", config["extensions"], config["extensions"])
	}
	recon, ok := extensions["recon"].(map[string]any)
	if !ok || recon["hunter_api_key"] != "hk-hot" {
		t.Fatalf("extensions.recon = %v", extensions["recon"])
	}
	gateway, ok := extensions["gateway"].(map[string]any)
	if !ok {
		t.Fatalf("extensions.gateway = %v", extensions["gateway"])
	}
	if quake, _ := gateway["quake"].(map[string]any); quake["key"] != "qk-hot" {
		t.Fatalf("extensions.gateway.quake = %v", gateway["quake"])
	}
	if _, ok := config["llm"]; !ok {
		t.Fatalf("payload lost the model connection: %v", config)
	}
}

// Adding or replacing a key can hot-apply; explicitly removing one cannot,
// because the shared push preserves an empty incoming secret.
func TestReconClearsKeysOnlyForExplicitRemoval(t *testing.T) {
	if ReconClearsKeys(ReconInput{HunterAPIKey: "new-key", Sources: map[string]ReconSourceInput{"fofa": {Key: "new-key"}}}) {
		t.Fatal("a non-clearing save must take the hot path")
	}
	if !ReconClearsKeys(ReconInput{ClearHunterKey: true}) {
		t.Fatal("clear_hunter_key must keep the restart path")
	}
	if !ReconClearsKeys(ReconInput{Sources: map[string]ReconSourceInput{"fofa": {Clear: true}}}) {
		t.Fatal("a source clear must keep the restart path")
	}
}

// recon 的两个键是凭据：SecretValues 是 run journal 与探测错误的脱敏清单，
// 键必须进清单——进不进清单决定日志里有没有原文。
func TestReconKeysAreRedacted(t *testing.T) {
	dir := t.TempDir()
	source := writeOperatorConfig(t, dir, "llm:\n  base_url: http://gateway.test/v1\n  model: route\n  api_key: key\n")
	s, err := LoadAt(filepath.Join(dir, "settings.json"), source)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRecon(ReconInput{HunterAPIKey: "hk-redact-1", TavilyKey: "tv-redact-2"}); err != nil {
		t.Fatalf("set recon: %v", err)
	}
	secrets := s.SecretValues()
	found := 0
	for _, secret := range secrets {
		if secret == "hk-redact-1" || secret == "tv-redact-2" {
			found++
		}
	}
	if found != 2 {
		t.Fatalf("recon keys missing from the redaction list (%d found): %v", found, secrets)
	}
}
