package store

// 4z product file. Retest ledger: append rows for 修复后复测, folded by fact
// for reads. The state machine lives in 4zreport/retest (Start/Conclude on the
// value object); this file only stores what that machine produces and never
// invents rows. flushNoRev: a retest is operations bookkeeping, not a graph
// change — it must not bump the decider's change counter or the report source
// digest.

import (
	"sort"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// AddRetest records one newly started retest. The store assigns the id when
// the caller does not have one; StartedAt defaults to now.
func (s *Store) AddRetest(r model.Retest) (model.Retest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.ID == "" {
		r.ID = s.uniqueIDLocked("rt")
	}
	if r.StartedAt.IsZero() {
		r.StartedAt = time.Now()
	}
	s.db.Retests = append(s.db.Retests, r)
	if err := s.flushNoRev(retestKind); err != nil {
		return model.Retest{}, err
	}
	return r, nil
}

// Retests returns one fact's retest history, newest first. The result is never
// nil: handlers serialize it straight into the JSON list the console reads.
func (s *Store) Retests(factID string) []model.Retest {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []model.Retest{}
	for _, r := range s.db.Retests {
		if r.FactID == factID {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	return out
}

// AllRetests returns every retest row, for the restart sweeper.
func (s *Store) AllRetests() []model.Retest {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Retest, len(s.db.Retests))
	copy(out, s.db.Retests)
	return out
}

// UpdateRetest mutates one row (a Conclude writes status/finish/note through
// it). Unknown ids are an error, not a silent grow.
func (s *Store) UpdateRetest(id string, fn func(*model.Retest)) (model.Retest, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Retests {
		if s.db.Retests[i].ID != id {
			continue
		}
		fn(&s.db.Retests[i])
		s.db.Retests[i].ID = id
		if err := s.flushNoRev(retestKind); err != nil {
			return model.Retest{}, err
		}
		return s.db.Retests[i], nil
	}
	return model.Retest{}, ErrRetestNotFound
}

// ErrRetestNotFound marks an id no retest row carries.
var ErrRetestNotFound = errRetestNotFound{}

type errRetestNotFound struct{}

func (errRetestNotFound) Error() string { return "复测记录不存在" }
