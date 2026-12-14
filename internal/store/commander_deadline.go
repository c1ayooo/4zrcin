package store

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// CommanderDeadline is the time box the commander set for itself: the moment it
// asked to be woken for and the note it left for that moment. It is scheduling
// state for the commander's next round, like the delivery checkpoints it lives
// beside in Memory: not a fact, not a goal definition (that is the operator's),
// and not part of the content digest.
type CommanderDeadline struct {
	DueAt time.Time `json:"due_at"`
	Note  string    `json:"note,omitempty"`
	SetAt time.Time `json:"set_at"`
	// SetByRun is the commander round that set it; empty when the operator did.
	SetByRun string `json:"set_by_run,omitempty"`
}

// CommanderDeadlineNoteLimit bounds the note: it is one reminder line, read in
// the round the deadline wakes.
const CommanderDeadlineNoteLimit = 200

// CommanderDeadline returns the time box the commander set for itself.
func (s *Store) CommanderDeadline() (CommanderDeadline, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db.Memory == nil || s.db.Memory.CommanderDeadline == nil {
		return CommanderDeadline{}, false
	}
	return *s.db.Memory.CommanderDeadline, true
}

// SetCommanderDeadline replaces the commander's time box. A project has one: a
// new deadline replaces the old one in the same write, so there is never a
// window with two.
func (s *Store) SetCommanderDeadline(due time.Time, note, runID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db.Memory == nil {
		return fmt.Errorf("指挥官截止时间需要账本")
	}
	if due.IsZero() {
		return fmt.Errorf("截止时间不能为空")
	}
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > CommanderDeadlineNoteLimit {
		return fmt.Errorf("备注不能超过 %d 个字符", CommanderDeadlineNoteLimit)
	}
	mem := *s.db.Memory
	mem.CommanderDeadline = &CommanderDeadline{
		DueAt: due, Note: note, SetAt: time.Now(), SetByRun: strings.TrimSpace(runID),
	}
	s.db.Memory = &mem
	return s.flushNoRev("memory")
}

// ClearCommanderDeadline removes the time box. Clearing none is not an error:
// the state the caller asked for is the state the ledger already has.
func (s *Store) ClearCommanderDeadline() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db.Memory == nil || s.db.Memory.CommanderDeadline == nil {
		return nil
	}
	mem := *s.db.Memory
	mem.CommanderDeadline = nil
	s.db.Memory = &mem
	return s.flushNoRev("memory")
}
