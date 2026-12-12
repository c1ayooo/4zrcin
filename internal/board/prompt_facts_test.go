package board

import (
	"testing"
)

// Active non-note facts keep their text in ForPrompt because they are the
// decision material; notes stay redacted as clues. Ports stay out of the
// prompt, but the commander DOES get a bounded coverage slice: a host the
// ledger has seen with nothing aimed at it is the closest visible blind spot,
// and the commander is the one who plans against it. The console board keeps
// the full, unclipped coverage.
func TestForPromptKeepsActiveDecisionFactsAndRedactsNotes(t *testing.T) {
	v := View{
		RecentFacts: []Item{
			{ID: "f_vuln", Kind: "vuln", Title: "结论", Summary: "证据确凿"},
			{ID: "f_svc", Kind: "service", Title: "T", Summary: "S"},
			{ID: "f_n", Kind: "note", Title: "N", Summary: "NS"},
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
	if got.RecentFacts[2].Title != "" {
		t.Fatalf("note text leaked into the decision context: %+v", got.RecentFacts[2])
	}
	if len(got.Ports) != 0 {
		t.Fatal("prompt carries the ports aggregate")
	}
	if len(got.Coverage) == 0 {
		t.Fatal("commander prompt should carry a bounded coverage slice")
	}
}
