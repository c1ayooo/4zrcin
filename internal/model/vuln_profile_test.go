package model

import (
	"strings"
	"testing"
)

// The limits count runes per slot and name each one by its field path; empty
// slots and a missing write-up are not violations, and the slots that carry
// source text (doc, a step's request/result, sample, boundary, accounts) have
// no limit at all.
func TestWritingLimitViolationsNameEachSlot(t *testing.T) {
	if viols := WritingLimitViolations("", "", "", nil); len(viols) != 0 {
		t.Fatalf("empty content must be within limits: %v", viols)
	}
	long := func(n int) string { return strings.Repeat("字", n) }
	profile := &VulnDetails{
		Impact:   long(WritingLimitImpact + 1),
		Harms:    []string{long(WritingLimitHarm), long(WritingLimitHarm + 1)},
		Fixes:    []string{long(WritingLimitFix + 1)},
		Accounts: long(5000),
		Sample:   long(5000),
		Steps: []VulnStep{
			{Title: long(WritingLimitStepTitle + 1), Context: long(WritingLimitStepContext + 1), Request: long(5000), Result: long(5000)},
			{Title: "合规步骤"},
		},
	}
	viols := WritingLimitViolations(long(WritingLimitTitle+1), long(WritingLimitSummary+1), long(WritingLimitSeverityNote+1), profile)
	var slots []string
	for _, v := range viols {
		slots = append(slots, v.Slot)
	}
	want := []string{"title", "summary", "severity_note", "profile.impact", "profile.harms[1]", "profile.fixes[0]", "profile.steps[0].title", "profile.steps[0].context"}
	if strings.Join(slots, ",") != strings.Join(want, ",") {
		t.Fatalf("slots = %v, want %v", slots, want)
	}
	if got := viols[0].String(); got != "title 49 字（上限 48）" {
		t.Fatalf("violation text = %q", got)
	}
	if got := FormatTextViolations(viols[:2]); got != "title 49 字（上限 48）、summary 121 字（上限 120）" {
		t.Fatalf("formatted = %q", got)
	}
}
