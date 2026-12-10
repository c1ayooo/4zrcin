package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chainreactors/cyber/pkg/assembly"
	cfg "github.com/chainreactors/cyber/pkg/config"
	"gopkg.in/yaml.v3"
)

// OptionalToolsRegistry 是设置页多选的名单来源：上游每个 optionalToolEnabled
// 调用点对应一组。上游加组时这里同步；名单外的键写进 agent.tools 会被引擎
// 静默忽略，所以保存前拒绝。
func TestOptionalToolsRegistryMatchesHarnessCallSites(t *testing.T) {
	names := map[string]bool{}
	for _, tool := range OptionalToolsRegistry {
		if tool.Name == "" {
			t.Fatal("registry has an unnamed group")
		}
		if names[tool.Name] {
			t.Fatalf("duplicate group %q", tool.Name)
		}
		names[tool.Name] = true
	}
	// 名单是 search、browser、github 与 ops：record 的调用点在 record_linked.go 的
	// record 构建标签后面（要链接 librecord），出厂构建永远不生效，不进登记表。
	for _, want := range []string{"search", "browser", "github", "ops"} {
		if !names[want] {
			t.Fatalf("registry misses %q (harness pkg/assembly gates a group on it)", want)
		}
	}
	if names["record"] {
		t.Fatal(`registry must not offer "record": the group never activates without the record build tag + librecord`)
	}
}

// 名单外的组、空名和非法形状在保存前拒绝：上游对未知名字静默忽略，写下去
// 只会让操作员以为关掉了什么。
func TestValidateOptionalTools(t *testing.T) {
	if err := ValidateOptionalTools([]string{"search", "browser"}); err != nil {
		t.Fatalf("known groups rejected: %v", err)
	}
	for name, group := range map[string]string{"unknown": "sniper", "empty": "", "space": " browser"} {
		if err := ValidateOptionalTools([]string{group}); err == nil {
			t.Fatalf("%s group accepted: %q", name, group)
		}
	}
	if err := ValidateOptionalTools([]string{"search", "search"}); err == nil {
		t.Fatal("duplicate groups accepted")
	}
}

// 空选择 = 删除 agent.tools 键 = 引擎的「全部启用」缺省。这是多选空态的
// 服务端语义，写文件后读回必须一致。
func TestSetOptionalToolsRoundTripsThroughHarnessParser(t *testing.T) {
	dir := t.TempDir()
	harness := filepath.Join(dir, "cyber.yaml")
	store, err := LoadAt(filepath.Join(dir, "settings.json"), harness)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetOptionalTools([]string{"browser", "search"}); err != nil {
		t.Fatal(err)
	}
	got := store.OptionalTools()
	if len(got) != 2 || got[0] != "browser" || got[1] != "search" {
		t.Fatalf("OptionalTools() = %v", got)
	}

	// 上游自己的解析路径读回：LoadConfigDocument 的 agent.tools 就是引擎运行
	// 时拿到的 OptionalTools。
	data, err := os.ReadFile(harness)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := yaml.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	option := &cfg.Option{Sections: assembly.DocumentSections()}
	if err := cfg.LoadConfigDocument(document, option); err != nil {
		t.Fatalf("harness loader rejected the document: %v", err)
	}
	if len(option.Tools) != 2 || option.Tools[0] != "browser" || option.Tools[1] != "search" {
		t.Fatalf("harness-parsed agent.tools = %v, want [browser search]", option.Tools)
	}

	// 空选择删键：读回为空（= 全部启用），文件里不再有 tools。
	if err := store.SetOptionalTools(nil); err != nil {
		t.Fatal(err)
	}
	if got := store.OptionalTools(); len(got) != 0 {
		t.Fatalf("nil selection left tools = %v", got)
	}
	if err := store.SetOptionalTools([]string{}); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(harness)
	if err != nil {
		t.Fatal(err)
	}
	var bare map[string]any
	if err := yaml.Unmarshal(data, &bare); err != nil {
		t.Fatal(err)
	}
	if agent, ok := bare["agent"].(map[string]any); ok {
		if _, present := agent["tools"]; present {
			t.Fatalf("empty selection kept agent.tools: %v", agent["tools"])
		}
	}
}

// agent 段的其他键（heartbeat、eval 等）与操作员文件的其他段在保存后原样保留。
func TestSetOptionalToolsPreservesOtherSections(t *testing.T) {
	dir := t.TempDir()
	harness := filepath.Join(dir, "cyber.yaml")
	store, err := LoadAt(filepath.Join(dir, "settings.json"), harness)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(harness, []byte("llm:\n    provider: openai\nagent:\n    heartbeat: 30\n    tools:\n        - record\nmcp:\n    mcpServers: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.SetOptionalTools([]string{"browser"}); err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(harness)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"provider: openai", "heartbeat: 30", "mcp:", "- browser"} {
		if !strings.Contains(string(text), want) {
			t.Fatalf("saved file lost %q:\n%s", want, text)
		}
	}
	if strings.Contains(string(text), "record") {
		t.Fatalf("old tools entry survived:\n%s", text)
	}
}

// 没有 harness 路径（无 home 目录的部署）时写入如实报错，不静默成功。
func TestSetOptionalToolsRequiresHarnessPath(t *testing.T) {
	store, err := LoadAt(filepath.Join(t.TempDir(), "settings.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetOptionalTools([]string{"search"}); err == nil {
		t.Fatal("write without a harness path succeeded")
	}
}
