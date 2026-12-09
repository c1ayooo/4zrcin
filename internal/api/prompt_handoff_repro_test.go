package api

import (
	"strings"
	"testing"
)

// A vuln declaration must carry the material a verifier can re-run and the
// report can turn into repro steps: the raw request block, the verbatim result
// and the evidence citations live in the profile's steps now, the narrative
// (how it works → root cause → what an attacker gets → verified conclusions)
// stays in doc — not just "write what you did" (D105).
//
// This lives in its own file because prompt_test.go carries unrelated
// in-progress edits.
func TestHandoffRequiresVulnReproMaterial(t *testing.T) {
	var b strings.Builder
	writeHandoff(&b, "")
	p := b.String()
	for _, want := range []string{"原始请求块", "逐字结果", "指向本轮证据的引用", "关键验证结论"} {
		if !strings.Contains(p, want) {
			t.Errorf("handoff prompt missing %q:\n%s", want, p)
		}
	}
	// The requirement is about content, not a new tool/step recipe: it must not
	// grow into a per-kind checklist.
	if n := strings.Count(p, "`vuln` 的 `doc`"); n != 1 {
		t.Errorf("expected exactly one vuln doc bullet, got %d:\n%s", n, p)
	}
}
