package store

// Adoption of console intent drafts (docs/04).
//
// The console assistant writes suggestions as draft intents. A draft is a plan
// with provenance, never an authorization: it is invisible to dispatch
// (StartIntentRun only accepts pending/parked), it does not settle, and the
// commander does not see it as work. AdoptIntent is the one exit from draft:
// the operator's explicit confirm moves it into the pending queue and records
// who pressed the button.

import (
	"fmt"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// AdoptIntent moves a draft intent to pending. Any other source status is a
// 409-class error, not a silent no-op: adopting a running intent would mean
// nothing, and adopting twice must be visible to the caller.
func (s *Store) AdoptIntent(id, by string) (model.Intent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Intents {
		in := &s.db.Intents[i]
		if in.ID != id {
			continue
		}
		if in.Status != model.StatusDraft {
			return detachIntent(*in), fmt.Errorf("intent %s 不是草案状态（%s），不能采用", id, in.Status)
		}
		now := time.Now()
		in.Status = model.StatusPending
		in.AdoptedBy = by
		in.AdoptedAt = &now
		in.UpdatedAt = now
		return detachIntent(*in), s.flush("intent")
	}
	return model.Intent{}, fmt.Errorf("intent %s not found", id)
}
