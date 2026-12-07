package store

// Reproduction tests for dropping a console draft (docs/04).
//
// Failure being guarded against: 「放弃」 used to be browser-only state — the
// ledger kept the rejected suggestion in draft, so a reload resurrected it in
// the 待确认 group and its count. DropIntent must move the row to a persistent
// dropped state that dispatch refuses, symmetric with adoption.

import (
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

func TestDropMovesDraftToDroppedAndRecordsTheOperator(t *testing.T) {
	s := open(t)
	created, err := s.CreateIntent(model.Intent{Title: "建议 B", Status: model.StatusDraft, CreatedBy: "op"})
	if err != nil {
		t.Fatalf("create draft: %v", err)
	}

	dropped, err := s.DropIntent(created.ID, "op-1")
	if err != nil {
		t.Fatalf("drop: %v", err)
	}
	if dropped.Status != model.StatusDropped {
		t.Fatalf("dropped status = %s, want dropped", dropped.Status)
	}
	if dropped.DroppedBy != "op-1" || dropped.DroppedAt == nil {
		t.Fatalf("drop did not record the operator identity: by=%q at=%v", dropped.DroppedBy, dropped.DroppedAt)
	}

	// A dropped suggestion is as undispatchable as a draft: StartIntentRun
	// accepts pending/parked only.
	if _, _, err := s.StartIntentRun(created.ID, "local", "", model.Run{}); err == nil {
		t.Fatalf("StartIntentRun accepted a dropped intent; a rejected suggestion must not be dispatchable")
	}

	// The rejection is a terminal verdict on the suggestion: adopting it after
	// the fact must be visible, not a silent move into the queue.
	if _, err := s.AdoptIntent(created.ID, "op-1"); err == nil || !strings.Contains(err.Error(), "不是草案状态") {
		t.Fatalf("adopt after drop = %v, want a 不是草案状态 refusal", err)
	}
	if _, err := s.DropIntent(created.ID, "op-1"); err == nil || !strings.Contains(err.Error(), "不是草案状态") {
		t.Fatalf("second drop = %v, want a 不是草案状态 refusal", err)
	}
}
