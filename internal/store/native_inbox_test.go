package store

// The IOA-native inbox cursor is prompt-delivery bookkeeping: it must survive a
// restart (otherwise every restart replays the same native mail) and must not
// look like a fact/intent change to the decider (otherwise one peer message buys
// a model round).

import "testing"

func TestNativeInboxCursorPersistsAcrossRestartWithoutBumpingRevision(t *testing.T) {
	s := open(t)
	defer s.Close()
	rev := s.Revision()
	if got := s.NativeInboxCursor("pt_in_a"); got != "" {
		t.Fatalf("fresh cursor = %q, want empty", got)
	}
	if err := s.SetNativeInboxCursor("pt_in_a", "ioa-1"); err != nil {
		t.Fatal(err)
	}
	// Re-advancing to the stored value is a no-op, not a second write: a retried
	// prompt build must not churn the ledger for a bookkeeping value.
	if err := s.SetNativeInboxCursor("pt_in_a", "ioa-1"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetNativeInboxCursor("pt_in_a", "ioa-2"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetNativeInboxCursor("commander", "ioa-9"); err != nil {
		t.Fatal(err)
	}
	// Injection is not a graph change: the decider's wake counter must not move.
	if got := s.Revision(); got != rev {
		t.Fatalf("cursor writes bumped the revision: %d -> %d", rev, got)
	}

	path := s.Path()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got := reopened.NativeInboxCursor("pt_in_a"); got != "ioa-2" {
		t.Fatalf("cursor after restart = %q, want ioa-2", got)
	}
	if got := reopened.NativeInboxCursor("commander"); got != "ioa-9" {
		t.Fatalf("commander cursor after restart = %q, want ioa-9", got)
	}
	if got := reopened.NativeInboxCursor("never-injected"); got != "" {
		t.Fatalf("unknown participant cursor = %q, want empty", got)
	}
}

func TestNativeInboxCursorRefusesAnEmptyAdvance(t *testing.T) {
	s := open(t)
	defer s.Close()
	if err := s.SetNativeInboxCursor("", "ioa-1"); err == nil {
		t.Fatal("empty participant accepted")
	}
	if err := s.SetNativeInboxCursor("pt_in_a", ""); err == nil {
		t.Fatal("empty message id accepted (it would clear the cursor)")
	}
	if got := s.NativeInboxCursor("pt_in_a"); got != "" {
		t.Fatalf("cursor changed by a refused write: %q", got)
	}
}
