package board

import (
	"strings"
	"testing"
)

// Active non-note facts keep their text in ForPrompt because they are the
// decision material; notes stay redacted as clues, and coverage/ports are
// omitted for sessions. There is no verified/unverified status to filter on: a
// fact that is not withdrawn is decision material regardless of its kind.
func TestForPromptKeepsActiveDecisionFactsAndRedactsNotes(t *testing.T) {
	v := View{
		RecentFacts: []Item{
			{ID: "f_vuln", Kind: "vuln", Title: "结论", Summary: "证据确凿"},
			{ID: "f_svc", Kind: "service", Title: "T", Summary: "S"},
			{ID: "f_n", Kind: "note", Title: "N", Summary: "NS",
				Tags: []string{"result:denied", "product:demo"}},
		},
		Ports:    []PortGroup{{Port: "1234", Members: []string{"raw service title"}}},
		Coverage: []CoverageItem{{Host: "raw host title"}},
	}
	got := ForPrompt(v)
	if len(got.RecentFacts) != 3 {
		t.Fatalf("prompt facts = %d, want 3", len(got.RecentFacts))
	}
	if got.RecentFacts[0].Title != "结论" || got.RecentFacts[0].Summary != "证据确凿" {
		t.Fatalf("active conclusion lost its text: %+v", got.RecentFacts[0])
	}
	if got.RecentFacts[1].Title != "T" || got.RecentFacts[1].Summary != "S" {
		t.Fatalf("active observation hid its text: %+v", got.RecentFacts[1])
	}
	// A clue's body stays out of the decision context, but its title and
	// recorded outcome do not: dropping both turned every dead end into the
	// same anonymous line, and the next round re-probed it (f_3uyhqjz).
	note := got.RecentFacts[2]
	if note.Title != "N" {
		t.Fatalf("note title was dropped from the decision context: %+v", note)
	}
	if strings.Contains(note.Summary, "NS") {
		t.Fatalf("note body leaked into the decision context: %q", note.Summary)
	}
	if len(note.Tags) != 1 || note.Tags[0] != "result:denied" {
		t.Fatalf("note polarity tags = %v, want only result:denied", note.Tags)
	}
	if len(got.Coverage) != 0 || len(got.Ports) != 0 {
		t.Fatal("prompt carries unfiltered fact aggregates")
	}
}
