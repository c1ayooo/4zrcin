package skills

// 4z fork-owned. The frontmatter reader the skills library needs. The control
// plane imports no harness package (the kernel vendors what it uses), so this
// is the one copy of the harness's own reader, cyber-harness
// agent/skills/embed.go (ParseFrontmatter, splitRaw), with the same split
// rules: a block opened by "---" on the first line and closed by a line
// starting with "---"; no block, or no closing line, means the whole file is
// body. A malformed block is tolerated the same way the engine tolerates it.

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// frontmatter holds the two frontmatter fields the library reads.
type frontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

func parseFrontmatter(raw string) (frontmatter, string) {
	yamlBlock, body := splitRaw(raw)
	if yamlBlock == "" {
		return frontmatter{}, body
	}
	var fm frontmatter
	_ = yaml.Unmarshal([]byte(yamlBlock), &fm)
	return fm, body
}

func splitRaw(raw string) (yamlBlock string, body string) {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	if !strings.HasPrefix(normalized, "---\n") {
		return "", raw
	}
	end := strings.Index(normalized[4:], "\n---")
	if end < 0 {
		return "", raw
	}
	yamlBlock = normalized[4 : 4+end]
	body = normalized[4+end:]
	body = strings.TrimPrefix(body, "\n---")
	body = strings.TrimPrefix(body, "---")
	body = strings.TrimPrefix(body, "\n")
	return yamlBlock, body
}
