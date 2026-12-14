package store

// Read-only views of pre-IOA message rows.
//
// IOA is the message store now: a send writes one v1 record and the ledger keeps
// no row for it. The messages table remains readable so an older ledger can still
// be inspected and so the retirement test can assert that no new row appears; it
// has no write, delivery, ack, retry or retention path left.

import (
	"sort"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// MessageByID returns one stored legacy row.
func (s *Store) MessageByID(id string) (model.Message, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, m := range s.db.Messages {
		if m.ID == id {
			return m, true
		}
	}
	return model.Message{}, false
}

// Messages returns the newest rows in send order, capped at limit. A non-positive
// limit means no cap.
func (s *Store) Messages(limit int) []model.Message {
	msgs, _ := s.MessagesPage(limit)
	return msgs
}

// MessagesPage is Messages plus the count before truncation. A caller that only
// needs the page calls Messages.
func (s *Store) MessagesPage(limit int) ([]model.Message, int) {
	return s.MessagesPageWhere(limit, nil)
}

// MessagesPageWhere is MessagesPage with a row filter applied before the page is
// cut. keep means every row.
func (s *Store) MessagesPageWhere(limit int, keep func(model.Message) bool) ([]model.Message, int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rows := make([]model.Message, 0, len(s.db.Messages))
	for _, m := range s.db.Messages {
		if keep == nil || keep(m) {
			rows = append(rows, m)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Seq < rows[j].Seq })
	total := len(rows)
	if limit > 0 && len(rows) > limit {
		rows = rows[len(rows)-limit:]
	}
	return rows, total
}
