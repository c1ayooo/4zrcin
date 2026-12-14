package settings

// 可选工具组：harness 的 agent.tools 决定
// 启用哪些可选能力组，留空（键不存在）= 全部启用。4zrcin 把这一项写进操作员
// 的 cyber.yaml，运行时文档由 RuntimeConfig 原样带下去（agent 是共享段，Hub
// 与 scan 都读到）。上游对名单外的名字静默忽略，所以保存前在这里拒绝，而不是
// 写一个永远不生效的组名。
//
// 名单是上游 pkg/assembly 的 optionalToolEnabled 调用点：search（extensions.go）、
// browser（browser.go）。record（record_linked.go）不提供：扩展要 record 构建
// 标签并链接原生库 librecord，当前构建里永远不生效，提供它只会误导操作员。
// github 是 4zops 的 GitHub 情报扩展（检索与文件审计门），ops 是同一模块的
// 连接登记工具（参与者面封存凭据），与上两组一样按名装配。
// 上游加组时同步这里。

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// OptionalToolsIn reads the optional_tools key out of a raw PUT body.
// carried=false keeps the stored selection; an explicit null is rejected —
// "all groups enabled" is spelled [], never null.
func OptionalToolsIn(body []byte) (groups []string, carried bool, err error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, false, err
	}
	value, ok := raw["optional_tools"]
	if !ok {
		return nil, false, nil
	}
	if strings.TrimSpace(string(value)) == "null" {
		return nil, true, fmt.Errorf("optional_tools 不能是 null：全部启用要给空数组")
	}
	if err := json.Unmarshal(value, &groups); err != nil {
		return nil, true, fmt.Errorf("optional_tools 不是字符串数组：%w", err)
	}
	return groups, true, nil
}

// OptionalToolsChanged reports whether the incoming selection differs from the
// stored one. A save that changes nothing must not restart the host.
func OptionalToolsChanged(stored, incoming []string) bool {
	if len(stored) != len(incoming) {
		return true
	}
	for i := range incoming {
		if stored[i] != incoming[i] {
			return true
		}
	}
	return false
}

// OptionalToolInfo is one registry entry as the console renders it.
type OptionalToolInfo struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

// OptionalToolsRegistry is the engine's optional capability groups.
var OptionalToolsRegistry = []OptionalToolInfo{
	{Name: "search", Label: "搜索（Tavily / DuckDuckGo 网页检索）"},
	{Name: "browser", Label: "浏览器（Playwright 会话）"},
	{Name: "github", Label: "GitHub 情报（检索与文件审计）"},
	{Name: "ops", Label: "连接登记（SSH / 数据库连接台账）"},
}

// ValidateOptionalTools rejects names the harness would silently ignore, plus
// shapes that cannot be a group name. Names are taken verbatim: a value that
// needs trimming is caller sloppiness, not a group name.
func ValidateOptionalTools(groups []string) error {
	seen := map[string]bool{}
	for _, group := range groups {
		if group == "" || group != strings.TrimSpace(group) {
			return fmt.Errorf("工具组名不能为空或带首尾空白")
		}
		if group != strings.ToLower(group) || strings.ContainsAny(group, " \t/") {
			return fmt.Errorf("工具组名 %q 不是合法的小写名字", group)
		}
		known := false
		for _, entry := range OptionalToolsRegistry {
			if entry.Name == group {
				known = true
				break
			}
		}
		if !known {
			return fmt.Errorf("未知的工具组 %q；可选组只有 search、browser、github、ops", group)
		}
		if seen[group] {
			return fmt.Errorf("工具组 %q 重复", group)
		}
		seen[group] = true
	}
	return nil
}

// OptionalTools reads the enabled groups from the operator's cyber.yaml
// (agent.tools). Empty/absent means the harness default: every group enabled.
func (s *Store) OptionalTools() []string {
	if s == nil || s.harness == "" {
		return nil
	}
	_, doc, err := s.readDocument()
	if err != nil {
		return nil
	}
	agent := mapGet(doc, "agent")
	tools := mapGet(agent, "tools")
	if tools == nil || tools.Kind != yaml.SequenceNode {
		return nil
	}
	var out []string
	for _, item := range tools.Content {
		if v := strings.TrimSpace(scalar(item)); v != "" {
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

// SetOptionalTools rewrites agent.tools. An empty selection deletes the key, so
// the wire state and the file agree on "all groups enabled". Every other
// section and every other agent key is preserved (readDocument keeps the node
// graph, comments included).
func (s *Store) SetOptionalTools(groups []string) error {
	if err := ValidateOptionalTools(groups); err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	root, doc, err := s.readDocument()
	if err != nil {
		return err
	}
	agent := ensureMapping(doc, "agent")
	cleaned := make([]string, 0, len(groups))
	for _, group := range groups {
		if v := strings.TrimSpace(group); v != "" {
			cleaned = append(cleaned, v)
		}
	}
	sort.Strings(cleaned)
	if len(cleaned) == 0 {
		mapDelete(agent, "tools")
	} else {
		seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, group := range cleaned {
			seq.Content = append(seq.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: group})
		}
		mapSet(agent, "tools", seq)
	}
	return s.writeHarnessDocument(root)
}
