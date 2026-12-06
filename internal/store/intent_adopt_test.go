package store

// Reproduction tests for the draft intent state (docs/04).
//
// Failure being guarded against: a draft must never be dispatchable or
// settle-able, and adoption must be the single exit. The first version of the
// console created drafts that the scheduler happily claimed — the acceptance
// tests here pin the store-level invariants so that cannot silently return.

import (
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

func TestDraftIntentSurvivesCreationAndIsNotClaimable(t *testing.T) {
	s := open(t)
	created, err := s.CreateIntent(model.Intent{Title: "建议：最小验证接口滥用面", Status: model.StatusDraft, CreatedBy: "op"})
	if err != nil {
		t.Fatalf("create draft: %v", err)
	}
	if created.Status != model.StatusDraft {
		t.Fatalf("draft was rewritten to %s; creation must keep the draft marker", created.Status)
	}

	if _, _, err := s.StartIntentRun(created.ID, "local", "", model.Run{}); err == nil {
		t.Fatalf("StartIntentRun accepted a draft; a suggestion must not be dispatchable")
	}

	// A plain creation with no status stays pending — the draft marker is opt-in.
	plain, err := s.CreateIntent(model.Intent{Title: "普通意图"})
	if err != nil {
		t.Fatalf("create plain: %v", err)
	}
	if plain.Status != model.StatusPending {
		t.Fatalf("plain intent status = %s, want pending", plain.Status)
	}
}

func TestAdoptIsTheOnlyExitFromDraftAndRecordsTheOperator(t *testing.T) {
	s := open(t)
	created, _ := s.CreateIntent(model.Intent{Title: "建议 A", Status: model.StatusDraft, CreatedBy: "op"})

	adopted, err := s.AdoptIntent(created.ID, "op-1")
	if err != nil {
		t.Fatalf("adopt: %v", err)
	}
	if adopted.Status != model.StatusPending {
		t.Fatalf("adopted status = %s, want pending", adopted.Status)
	}
	if adopted.AdoptedBy != "op-1" || adopted.AdoptedAt == nil {
		t.Fatalf("adoption did not record the operator identity: by=%q at=%v", adopted.AdoptedBy, adopted.AdoptedAt)
	}

	// A draft intent is dispatchable after adoption: pending behaves like any
	// other queued direction.
	claimedIntent, _, err := s.StartIntentRun(created.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatalf("StartIntentRun after adopt: %v", err)
	}
	if claimedIntent.Status != model.StatusRunning {
		t.Fatalf("claimed status = %s, want running", claimedIntent.Status)
	}

	if _, err := s.AdoptIntent(created.ID, "op-1"); err == nil || !strings.Contains(err.Error(), "不是草案状态") {
		t.Fatalf("second adopt = %v, want a 不是草案状态 refusal", err)
	}
}
