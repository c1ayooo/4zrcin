package store

// IOA-native mail is not copied into the ledger: the message bodies, senders and
// reply edges stay in IOA, and the control plane only needs to remember which
// record it already put in front of a participant. That position is a delivery
// checkpoint, so it lives in Memory beside the other scheduling bookkeeping; it
// is not a mailbox, a read receipt or a fact.

import (
	"errors"
	"strings"
)

// NativeInboxCursor returns the last IOA message id already injected into the
// participant's prompt. Empty means nothing has been injected for it yet.
func (s *Store) NativeInboxCursor(participant string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db.Memory == nil || participant == "" {
		return ""
	}
	return s.db.Memory.NativeInbox[participant]
}

// SetNativeInboxCursor advances one participant's IOA delivery cursor to the
// last message id its prompt carried.
//
// The hub projects messages strictly after the supplied cursor, so the last
// rendered row is forward of the old one; this path never rewinds a cursor. It
// also refuses to clear a cursor: an empty id would mean "nothing was injected"
// and replay every native message on the next run. Re-advancing to the value
// already stored is a no-op, which keeps a retried prompt build from writing the
// ledger twice for a bookkeeping value.
//
// The write uses flushNoRev: injecting mail into a prompt must not wake the
// commander (the same rule that keeps a queued message from buying a model
// round). The returned error is the caller's only signal that the cursor did not
// reach disk; it must be logged rather than swallowed, because the message was
// still injected and a lost cursor replays it.
func (s *Store) SetNativeInboxCursor(participant, ioaMessageID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	participant = strings.TrimSpace(participant)
	ioaMessageID = strings.TrimSpace(ioaMessageID)
	if participant == "" || ioaMessageID == "" {
		return errors.New("原生命名收件游标需要参与者与 IOA 消息 id")
	}
	if s.db.Memory == nil {
		return errors.New("账本没有 memory，无法记录原生命名收件游标")
	}
	if s.db.Memory.NativeInbox[participant] == ioaMessageID {
		return nil
	}
	// Copy-on-write: the committed snapshot must not change before the flush
	// succeeds.
	mem := *s.db.Memory
	mem.NativeInbox = make(map[string]string, len(s.db.Memory.NativeInbox)+1)
	for p, id := range s.db.Memory.NativeInbox {
		mem.NativeInbox[p] = id
	}
	mem.NativeInbox[participant] = ioaMessageID
	s.db.Memory = &mem
	return s.flushNoRev("memory")
}
