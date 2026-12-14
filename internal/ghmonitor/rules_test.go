package ghmonitor

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/c1ayooo/4zops/github"
)

func ruleFixture(t *testing.T) *Service {
	t.Helper()
	s, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func customRule() RuleEntry {
	return RuleEntry{
		Rule: github.Rule{
			ID: "acme-internal-token", Name: "Acme 内网令牌", Category: github.CategoryCredential,
			Severity: "high", Pattern: `\bacme_[a-z0-9]{32}\b`,
		},
		Enabled: true,
	}
}

// A fresh instance seeds the editable file from the embedded set: the console
// must show every builtin rule, not an empty list that looks like "nothing is
// being detected".
func TestRulesSeedFromBuiltin(t *testing.T) {
	s := ruleFixture(t)
	set, err := s.Rules()
	if err != nil {
		t.Fatal(err)
	}
	builtin := github.BuiltinRules()
	if len(set.Rules) != len(builtin) {
		t.Fatalf("seeded rules = %d, want %d", len(set.Rules), len(builtin))
	}
	for _, entry := range set.Rules {
		if !entry.Enabled {
			t.Fatalf("seeded rule %s is disabled", entry.ID)
		}
	}
	if set.BuiltinHash != BuiltinRuleHash() {
		t.Fatalf("builtin hash = %q", set.BuiltinHash)
	}
	if s.BuiltinChanged() {
		t.Fatal("a freshly seeded copy must not report builtin drift")
	}
	info, err := os.Stat(rulesPath(s.dataDir))
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("rules file mode = %o, want 600", perm)
	}
	effective, err := s.EffectiveRules()
	if err != nil {
		t.Fatal(err)
	}
	if len(effective) != len(builtin) {
		t.Fatalf("effective rules = %d", len(effective))
	}
}

// Every console edit must survive a restart; the service keeps an in-memory
// copy, so a save that only touched that copy would pass a same-process test.
func TestRulesEditsPersistAcrossReload(t *testing.T) {
	root := t.TempDir()
	s, err := New(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	created, err := s.CreateRule(customRule())
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != "acme-internal-token" {
		t.Fatalf("created = %+v", created)
	}
	if _, err := s.CreateRule(customRule()); err == nil {
		t.Fatal("duplicate rule id was accepted")
	}

	updated := customRule()
	updated.Name = "Acme 令牌（改）"
	updated.Severity = "critical"
	if _, err := s.UpdateRule(created.ID, updated); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetRuleEnabled(created.ID, false); err != nil {
		t.Fatal(err)
	}

	reopened, err := New(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	set, err := reopened.Rules()
	if err != nil {
		t.Fatal(err)
	}
	var found *RuleEntry
	for i := range set.Rules {
		if set.Rules[i].ID == created.ID {
			found = &set.Rules[i]
		}
	}
	if found == nil {
		t.Fatal("custom rule disappeared after reload")
	}
	if found.Name != "Acme 令牌（改）" || found.Severity != "critical" || found.Enabled {
		t.Fatalf("reloaded rule = %+v", *found)
	}
	effective, err := reopened.EffectiveRules()
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range effective {
		if rule.ID == created.ID {
			t.Fatal("disabled rule still runs")
		}
	}

	if err := reopened.DeleteRule(created.ID); err != nil {
		t.Fatal(err)
	}
	if err := reopened.DeleteRule(created.ID); !errors.Is(err, ErrRuleNotFound) {
		t.Fatalf("delete missing rule error = %v", err)
	}
	if _, err := reopened.SetRuleEnabled("missing", true); !errors.Is(err, ErrRuleNotFound) {
		t.Fatalf("toggle missing rule error = %v", err)
	}
	if _, err := reopened.UpdateRule("missing", customRule()); !errors.Is(err, ErrRuleNotFound) {
		t.Fatalf("update missing rule error = %v", err)
	}
}

// A pattern is validated when it is saved: a typo must fail in the dialog, not
// on the next pass where the only signal is a paused monitor.
func TestRulesRejectInvalidPatterns(t *testing.T) {
	s := ruleFixture(t)
	bad := customRule()
	bad.ID = "broken-pattern"
	bad.Pattern = `(unclosed`
	if _, err := s.CreateRule(bad); err == nil || !strings.Contains(err.Error(), "正则") {
		t.Fatalf("invalid pattern error = %v", err)
	}
	bad = customRule()
	bad.ID = "UPPER"
	if _, err := s.CreateRule(bad); err == nil {
		t.Fatal("uppercase rule id was accepted")
	}
	bad = customRule()
	bad.ID = "bad-category"
	bad.Category = "misc"
	if _, err := s.CreateRule(bad); err == nil {
		t.Fatal("unknown category was accepted")
	}
}

// The draft tester compiles and matches without touching the saved file.
func TestRuleDraftTester(t *testing.T) {
	hits, err := TestRule(`\bghp_[A-Za-z0-9]{36}\b`, 0, "a\nkey = ghp_"+strings.Repeat("a", 36)+"\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Line != 2 {
		t.Fatalf("hits = %+v", hits)
	}
	if _, err := TestRule(`(`, 0, "x"); err == nil {
		t.Fatal("broken draft pattern was accepted")
	}
}

// Restore replaces every edit; sync only appends missing builtin ids so the
// operator's edits survive a binary upgrade.
func TestRulesRestoreAndSyncBuiltin(t *testing.T) {
	s := ruleFixture(t)
	first := github.BuiltinRules()[0]
	if err := s.DeleteRule(first.ID); err != nil {
		t.Fatal(err)
	}
	edited := RuleEntry{Rule: first, Enabled: true}
	edited.Pattern = `\bAKIA[0-9A-Z]{16}\b`
	if _, err := s.CreateRule(edited); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(rulesPath(s.dataDir), []byte(`{"version":1,"builtin_hash":"stale","rules":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(s.dataDir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !reopened.BuiltinChanged() {
		t.Fatal("stale builtin hash must report drift")
	}
	added, err := reopened.SyncBuiltinRules()
	if err != nil {
		t.Fatal(err)
	}
	if added != len(github.BuiltinRules()) {
		t.Fatalf("sync added %d, want %d", added, len(github.BuiltinRules()))
	}
	if reopened.BuiltinChanged() {
		t.Fatal("sync must record the current builtin hash")
	}

	if err := reopened.RestoreBuiltinRules(); err != nil {
		t.Fatal(err)
	}
	set, err := reopened.Rules()
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Rules) != len(github.BuiltinRules()) {
		t.Fatalf("restore left %d rules", len(set.Rules))
	}
	if set.Rules[0].Pattern != github.BuiltinRules()[0].Pattern {
		t.Fatalf("restore kept the edit: %q", set.Rules[0].Pattern)
	}
}

// A corrupt rule file pauses the pass with a named error instead of silently
// running the embedded defaults under a console that shows custom rules.
func TestCorruptRulesBlockTheMonitor(t *testing.T) {
	root := t.TempDir()
	if _, err := New(root, Options{}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rulesPath(root), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := New(root, Options{})
	if err != nil {
		t.Fatalf("New must keep the console reachable: %v", err)
	}
	if _, err := s.Rules(); err == nil {
		t.Fatal("corrupt rules were reported as readable")
	}
	if _, err := s.EffectiveRules(); err == nil {
		t.Fatal("corrupt rules produced an effective set")
	}
	if s.RulesError() == "" {
		t.Fatal("RulesError is empty for a corrupt file")
	}
	// A token is present so the pass reaches the rule load instead of stopping
	// at the empty pool.
	if _, err := s.AddTokens([]github.Token{{Label: "t", Value: "ghp_test"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.runPass(t.Context(), s.Config()); err == nil || !strings.Contains(err.Error(), "检测规则") {
		t.Fatalf("pass error = %v", err)
	}
}
