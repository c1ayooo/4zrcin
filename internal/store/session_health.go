package store

// Session-health recording for a live run.
//
// Compaction and acceptance are the two typed signals the board and the
// commander need while a run is still in flight: compaction says the session's
// memory is now lossy, and an eval_end verdict says whether the harness
// evaluator accepted the work. Both are harness status events, not ledger
// graph changes, so they are written with flushNoRev: a bookkeeping pulse must
// not bump the decider's change counter and buy a model round (D79, the same
// contract as RecordRunHandoffDone).
//
// These are increments, not per-event snapshots: a run created to continue the
// same session already carries the count inherited from its predecessor (the
// API seeds it in planRun), so the row reads "this session compacted N times".

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// NoteCompaction records one completed harness compaction on a run. The caller
// decides what counts as completed: a typed compact_end detail with no error.
// A stale run id is an error the caller logs, never a silent skip.
func (s *Store) NoteCompaction(id string, at time.Time) (model.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		r := &s.db.Runs[i]
		if r.ID != id {
			continue
		}
		if at.IsZero() {
			at = time.Now()
		}
		r.Compactions++
		r.LastCompactionAt = &at
		// The typed event is the same proof the settled result carries, so the
		// row stops saying "not compacted" as soon as it is observed; a crash
		// before settlement then still leaves the lossy-memory flag behind.
		r.Compacted = true
		return detachRun(*r), s.flushNoRev("run")
	}
	return model.Run{}, fmt.Errorf("run %s not found", id)
}

// NoteAcceptance records one eval_end verdict on a run: the last acceptance
// check's time moves, and a non-accepting verdict extends the dry-round count
// while an accepting one resets it. eval_start/eval_error never reach this
// method because they carry no verdict.
func (s *Store) NoteAcceptance(id string, at time.Time, pass bool) (model.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		r := &s.db.Runs[i]
		if r.ID != id {
			continue
		}
		if at.IsZero() {
			at = time.Now()
		}
		r.LastAcceptanceAt = &at
		if pass {
			r.DryEvalRounds = 0
		} else {
			r.DryEvalRounds++
		}
		return detachRun(*r), s.flushNoRev("run")
	}
	return model.Run{}, fmt.Errorf("run %s not found", id)
}

// RecommendHandoff records a deterministic session-health trigger on the run.
// It is idempotent: repeating the same trigger writes nothing, and a second
// independent trigger appends its reason instead of replacing the first. The
// commander decides what to do with it; this method only makes the
// recommendation durable.
func (s *Store) RecommendHandoff(id, reason string) (model.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		r := &s.db.Runs[i]
		if r.ID != id {
			continue
		}
		reason = strings.TrimSpace(reason)
		changed := !r.HandoffRecommended
		r.HandoffRecommended = true
		if reason != "" && !slices.Contains(r.HandoffReasons, reason) {
			r.HandoffReasons = append(r.HandoffReasons, reason)
			changed = true
		}
		if !changed {
			return detachRun(*r), nil
		}
		return detachRun(*r), s.flushNoRev("run")
	}
	return model.Run{}, fmt.Errorf("run %s not found", id)
}
