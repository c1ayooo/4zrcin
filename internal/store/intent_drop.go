package store

// Dropping of console intent drafts (docs/04).
//
// The operator's 「放弃」 on a suggestion used to live only in the browser
// session: the ledger kept the row in draft, so every reload resurrected the
// rejected suggestion and the left column's 待确认 count never shrank. Drop
// Intent is the second exit from draft, symmetric with AdoptIntent: the
// rejection is a ledger state (dropped), not a UI preference, and it records
// who pressed the button. A dropped intent is dispatch-refused like a draft
// and stays visible under the console's 已放弃 group.

import (
	"fmt"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// DropIntent moves a draft intent to dropped. Any other source status is a
// 409-class error, not a silent no-op: dropping a pending intent would erase
// real work from the queue, and dropping twice must be visible to the caller.
func (s *Store) DropIntent(id, by string) (model.Intent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Intents {
		in := &s.db.Intents[i]
		if in.ID != id {
			continue
		}
		if in.Status != model.StatusDraft {
			return detachIntent(*in), fmt.Errorf("intent %s 不是草案状态（%s），不能放弃", id, in.Status)
		}
		now := time.Now()
		in.Status = model.StatusDropped
		in.DroppedBy = by
		in.DroppedAt = &now
		in.UpdatedAt = now
		return detachIntent(*in), s.flush("intent")
	}
	return model.Intent{}, fmt.Errorf("intent %s not found", id)
}
