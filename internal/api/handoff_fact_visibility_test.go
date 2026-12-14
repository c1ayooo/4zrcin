package api

import (
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// The handoff brief is an ordinary dispatch's fact view, not a second rendering
// rule: a live assertion reads its body, a withdrawn one keeps its identity but
// not its text, and a changed claim is called out instead of printed. The id and
// claim version stay in every case.
func TestHandoffFactsUseTheSameVisibilityRuleAsDispatch(t *testing.T) {
	fact := model.Fact{
		ID: "f_1", Kind: "vuln", Title: "疑似越权", Summary: "LIVE-BODY",
		ClaimVersion: 3, EvidenceIDs: []string{"e_1"},
	}
	db := store.DB{
		Facts: []model.Fact{fact},
		Evidence: []model.Evidence{
			{ID: "e_1", URI: "cases/x/e_1.txt"},
		},
	}
	h := model.Handoff{
		Facts:             []string{fact.ID},
		FactVersions:      map[string]uint64{fact.ID: 2},
		FactClaimVersions: map[string]uint64{fact.ID: fact.ClaimVersion},
	}

	got := handoffSection(db, model.Intent{ID: "in_1"}, h, handoffAuthorization{})
	for _, want := range []string{fact.ID, "断言 v3", "LIVE-BODY"} {
		if !strings.Contains(got, want) {
			t.Fatalf("handoff lost %q:\n%s", want, got)
		}
	}
	// A fact has no review state to print: the one state word is the withdrawal
	// marker, and a live row must not carry it.
	if strings.Contains(got, "已撤回") {
		t.Fatalf("a live cited fact reads as withdrawn:\n%s", got)
	}

	// The claim moved after the handoff was written: name the versions and tell
	// the reader to re-read by id, never print the old body as if it still held.
	moved := h
	moved.FactClaimVersions = map[string]uint64{fact.ID: 2}
	got = handoffSection(db, model.Intent{ID: "in_1"}, moved, handoffAuthorization{})
	if !strings.Contains(got, "引用已过期") || !strings.Contains(got, "当前断言 v3") {
		t.Fatalf("a changed claim is not called out:\n%s", got)
	}
	if strings.Contains(got, "LIVE-BODY") {
		t.Fatalf("a changed claim printed the current body:\n%s", got)
	}

	// Withdrawal is the same class: keep the receipt's identity, do not present
	// the retracted text as usable.
	withdrawn := fact
	retractedAt := time.Now()
	withdrawn.RetractedAt = &retractedAt
	withdrawnDB := store.DB{Facts: []model.Fact{withdrawn}, Evidence: db.Evidence}
	got = handoffSection(withdrawnDB, model.Intent{ID: "in_1"}, h, handoffAuthorization{})
	if !strings.Contains(got, "已撤回") || strings.Contains(got, "LIVE-BODY") {
		t.Fatalf("a withdrawn cited fact was presented as usable:\n%s", got)
	}
}
