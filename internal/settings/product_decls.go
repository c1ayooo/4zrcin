package settings

// 4z fork-owned. Declarations 4zrcin had added to the kernel's settings.go,
// connectivity.go, hotconfig.go and runtime.go, moved out so those files stay
// byte-identical to Saker upstream apart from the registered hooks. The two
// helpers that needed the old harness fork's section registry
// (validateNodeDocument, collectDeclaredSecrets) are not carried: Saker's
// harness exposes no such registry, and the Hub validates on its own at start.

import (
	"fmt"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// AuditRuntimeConfig materialises the document the local audit process reads:
// the model connection and nothing else. cyber-audit declares no product
// section, so the same strict validator that rejects an undeclared section in
// the Hub rejects the scan document there ("unknown configuration field
// ioa.client") and the audit exits before its first model call.
//
// The path is fixed (audit.yaml), unlike the Hub's and the scan's
// content-addressed documents. Those need their name to change so the
// supervisor notices a new configuration; every audit launch is a fresh process
// with explicit arguments and needs nothing of the kind. Two callers keep their
// arguments for the life of the host, though: the session-side GitHub tool
// reads ZRCIN_AUDIT_ARGS once, from the environment the host was launched with
// (4zops/github/tool), and the in-process audit runner takes its arguments at
// boot. A content-addressed name left both on the model the host started with,
// through every settings save and account-chain switch. Rewriting one file on
// each model change — the way the operator's own file is rewritten
// (writeFileAtomic) — is what makes those audits follow.
func (s *Store) AuditRuntimeConfig(dir string) (string, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	root, err := s.runtimeDocument()
	if err != nil {
		return "", err
	}
	data, err := yaml.Marshal(projectAuditDocument(root))
	if err != nil {
		return "", fmt.Errorf("编码审计运行配置失败")
	}
	path, err := filepath.Abs(filepath.Join(dir, "audit.yaml"))
	if err != nil {
		return "", err
	}
	if err := writeFileAtomic(path, data); err != nil {
		return "", err
	}
	return path, nil
}

// projectAuditDocument keeps the llm root of the runtime document. It is the
// one section audit needs from the operator's file: everything else a run uses
// arrives as flags (workdir, report dir, data dir, timeout) or CYBER_* env.
// llm is validated against the same Option struct the scan reads, so a key the
// scan accepts is accepted here too.
func projectAuditDocument(root *yaml.Node) *yaml.Node {
	doc := documentRoot(root)
	out := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	if doc != nil && doc.Kind == yaml.MappingNode {
		if llm := mapGet(doc, "llm"); llm != nil {
			out.Content = append(out.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "llm"}, llm)
		}
	}
	return &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{out}}
}

// productMapping returns the operator's `<key>` section: top-level first (the
// layout every harness binary accepts), falling back to the legacy nested
// `extensions.<key>` block so a pre-migration file still reads. A malformed
// shape is reported, never rewritten: it is the operator's text.
func productMapping(doc *yaml.Node, key string) (*yaml.Node, error) {
	if section := mapGet(doc, key); section != nil {
		if section.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("cyber.yaml 的 %s 段必须是映射", key)
		}
		return section, nil
	}
	extensions := mapGet(doc, "extensions")
	if extensions == nil || extensions.Kind != yaml.MappingNode {
		return nil, nil
	}
	section := mapGet(extensions, key)
	if section == nil {
		return nil, nil
	}
	if section.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("cyber.yaml 的 extensions.%s 段必须是映射", key)
	}
	return section, nil
}

// applyGuardrailOnError stores the LLM judge's failure policy
// (guardrail.on_error: allow, review or block). An empty value leaves the
// stored one alone. It reports whether the document changed.
func applyGuardrailOnError(guardrail *yaml.Node, raw string, usesLLM bool) (bool, error) {
	onError := strings.TrimSpace(raw)
	if onError == "" {
		return false, nil
	}
	if !usesLLM {
		return false, fmt.Errorf("%w：on_error 仅适用于 provider=llm 或 hybrid", ErrGuardrailConfig)
	}
	switch onError {
	case "allow", "review", "block":
	default:
		return false, fmt.Errorf("%w：on_error 只允许 allow、review、block", ErrGuardrailConfig)
	}
	if scalar(mapGet(guardrail, "on_error")) != onError {
		setScalar(guardrail, "on_error", onError)
		return true, nil
	}
	return false, nil
}
