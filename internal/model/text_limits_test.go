package model

import (
	"strings"
	"testing"
)

// 展示槽位的长度上限是一份只数字数不看内容的格式契约（与「每步必须有标题」
// 同类）。恰好等于上限必须通过；超一字被拒，且报错逐项列出槽位、字数与上限。
// doc、步骤的 request/result、sample、boundary、accounts 承载原文，不设上限。
func TestWritingLimitViolations(t *testing.T) {
	at := func(limit int) string { return strings.Repeat("测", limit) }
	over := func(limit int) string { return strings.Repeat("测", limit+1) }

	// 恰好等于上限：全部通过，零违规。
	clean := VulnDetails{
		VulnType: "越权（IDOR）",
		Impact:   at(WritingLimitImpact),
		Steps: []VulnStep{
			{Title: at(WritingLimitStepTitle), Context: at(WritingLimitStepContext), Request: strings.Repeat("GET /x ", 4000), Result: strings.Repeat("HTTP/1.1 200 OK\n", 9000)},
		},
		Harms: []string{at(WritingLimitHarm)},
		Fixes: []string{at(WritingLimitFix)},
	}
	if viols := WritingLimitViolations(at(WritingLimitTitle), at(WritingLimitSummary), at(WritingLimitSeverityNote), &clean); len(viols) != 0 {
		t.Fatalf("at-limit text was rejected: %v", viols)
	}

	// 各槽位各超一字：逐项点名，报错带槽位、字数与上限。
	p := VulnDetails{
		Impact: over(WritingLimitImpact),
		Steps: []VulnStep{
			{Title: at(WritingLimitStepTitle), Context: at(WritingLimitStepContext)},
			{Title: over(WritingLimitStepTitle), Context: over(WritingLimitStepContext)},
		},
		Harms: []string{at(WritingLimitHarm), over(WritingLimitHarm)},
		Fixes: []string{over(WritingLimitFix)},
	}
	viols := WritingLimitViolations(over(WritingLimitTitle), over(WritingLimitSummary), over(WritingLimitSeverityNote), &p)
	got := FormatTextViolations(viols)
	for _, want := range []string{
		"title", "summary", "severity_note",
		"profile.impact",
		"profile.steps[1].title", "profile.steps[1].context",
		"profile.harms[1]", "profile.fixes[0]",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("violations %q do not name %s", got, want)
		}
	}
	for _, want := range []string{
		"49 字（上限 48）", "121 字（上限 120）", "201 字（上限 200）",
		"81 字（上限 80）", "41 字（上限 40）", "101 字（上限 100）",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("violations %q do not carry the count %q", got, want)
		}
	}
	// 恰好等于上限的槽位不出现在报错里（第 0 步与 harms[0] 都合规）。
	if strings.Contains(got, "steps[0]") || strings.Contains(got, "harms[0]") {
		t.Fatalf("violations name at-limit slots: %q", got)
	}

	// nil 剖面不算违规：旧事实只有标题/摘要/定级依据三条展示槽位。
	if viols := WritingLimitViolations(at(WritingLimitTitle), at(WritingLimitSummary), "", nil); len(viols) != 0 {
		t.Fatalf("nil profile reported violations: %v", viols)
	}
}
