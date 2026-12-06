package store

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/scope"
	"github.com/chainreactors/cyber/exts/4zfence/scoperules"
)

func sampleRowSet() scoperules.Set {
	return scoperules.Set{
		Enabled: true, DefaultAction: scoperules.ActionRecord, Shadow: true,
		Rules: []scoperules.Rule{
			{ID: "in-range", Action: scoperules.ActionRecord, Method: "*", Host: "10.0.0.0/8", PathPrefix: "/"},
		},
	}
}

// The scope-rule table is project control state with the documents' editing
// contract: an unconfigured project reads as absent, a save compares the
// revision the caller read, and identical text is a no-op that does not bump
// the revision a second console would race against.
func TestSaveScopeRulesRevisionsAndConflict(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	s := openLedger(t, path)

	if _, ok := s.ScopeRules(); ok {
		t.Fatal("unconfigured project must read as absent")
	}
	if rev := s.ScopeRulesRevision(); rev != 0 {
		t.Fatalf("unconfigured revision = %d, want 0", rev)
	}

	first, err := s.SaveScopeRules(0, sampleRowSet(), "operator")
	if err != nil {
		t.Fatal(err)
	}
	if first.Revision != 1 || first.UpdatedBy != "operator" {
		t.Fatalf("first save = %+v", first)
	}

	// A stale revision is a conflict, never a silent overwrite: two consoles
	// editing one table must not lose an edit.
	if _, err := s.SaveScopeRules(0, sampleRowSet(), "operator"); !errors.Is(err, ErrDocumentConflict) {
		t.Fatalf("stale save = %v, want ErrDocumentConflict", err)
	}

	// Identical content is not a new revision: the row the caller holds stays
	// current, so a second save of the same table succeeds instead of fighting.
	same, err := s.SaveScopeRules(first.Revision, sampleRowSet(), "operator")
	if err != nil {
		t.Fatal(err)
	}
	if same.Revision != first.Revision {
		t.Fatalf("unchanged save bumped revision to %d", same.Revision)
	}

	changed := sampleRowSet()
	changed.DefaultAction = scoperules.ActionBlock
	next, err := s.SaveScopeRules(same.Revision, changed, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if next.Revision != first.Revision+1 || next.Set.DefaultAction != scoperules.ActionBlock {
		t.Fatalf("second save = %+v", next)
	}
	if got, _ := s.ScopeRules(); got.Set.DefaultAction != scoperules.ActionBlock {
		t.Fatalf("read-back = %+v", got)
	}
}

// An invalid table must not land in the ledger even if a caller skips the API
// validation: the store is the last line that keeps invalid fence state
// unrepresentable.
func TestSaveScopeRulesRefusesInvalidSet(t *testing.T) {
	s := openLedger(t, filepath.Join(t.TempDir(), "ledger.sqlite"))
	bad := sampleRowSet()
	bad.Rules[0].Action = "drop"
	if _, err := s.SaveScopeRules(0, bad, "operator"); err == nil {
		t.Fatal("invalid action accepted by the store")
	}
	if _, ok := s.ScopeRules(); ok {
		t.Fatal("refused save left a row behind")
	}
}

func TestSaveEgressProxyRevisions(t *testing.T) {
	s := openLedger(t, filepath.Join(t.TempDir(), "ledger.sqlite"))

	if _, ok := s.EgressProxy(); ok {
		t.Fatal("unconfigured project must read as absent")
	}
	row, err := s.SaveEgressProxy(0, scope.EgressConfig{Enabled: true, URL: "socks5://user:secret@proxy.example.com:1080"}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if row.Revision != 1 || !row.Config.Enabled {
		t.Fatalf("first save = %+v", row)
	}
	if _, err := s.SaveEgressProxy(0, row.Config, "operator"); !errors.Is(err, ErrDocumentConflict) {
		t.Fatalf("stale save = %v, want ErrDocumentConflict", err)
	}
	// The credentials keep working across saves: the config is stored whole.
	got, _ := s.EgressProxy()
	if got.Config.URL != "socks5://user:secret@proxy.example.com:1080" {
		t.Fatalf("read-back = %+v", got)
	}
	// Disabled is a stored state the operator kept, not a deletion.
	off, err := s.SaveEgressProxy(got.Revision, scope.EgressConfig{Enabled: false, URL: got.Config.URL}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if off.Revision != 2 || off.Config.Enabled {
		t.Fatalf("disabled save = %+v", off)
	}
	// An invalid URL must not land.
	if _, err := s.SaveEgressProxy(off.Revision, scope.EgressConfig{Enabled: true, URL: "http://***@proxy.example.com:3128"}, "operator"); err == nil {
		t.Fatal("masked credentials accepted as a real endpoint")
	}
}

// Both rows survive a restart: the ledger is the only copy.
func TestScopeFenceRowsSurviveRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	s := openLedger(t, path)
	saved, err := s.SaveScopeRules(0, sampleRowSet(), "operator")
	if err != nil {
		t.Fatal(err)
	}
	egress, err := s.SaveEgressProxy(0, scope.EgressConfig{Enabled: true, URL: "http://127.0.0.1:8080"}, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := OpenSQLitePooled(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	got, ok := reopened.ScopeRules()
	if !ok || got.Revision != saved.Revision || got.UpdatedBy != "operator" {
		t.Fatalf("scope rules after restart = %+v ok=%v", got, ok)
	}
	if len(got.Set.Rules) != 1 || got.Set.Rules[0].Host != "10.0.0.0/8" {
		t.Fatalf("scope rules rows after restart = %+v", got.Set.Rules)
	}
	if _, ok := reopened.EgressProxy(); !ok {
		t.Fatal("egress row lost after restart")
	}
	if rev := reopened.ScopeRulesRevision(); rev != saved.Revision {
		t.Fatalf("revision after restart = %d, want %d", rev, saved.Revision)
	}
	_ = egress
}
