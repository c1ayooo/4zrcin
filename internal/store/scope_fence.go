package store

// The project fence rows (docs/upstream-backlog.md #12): the machine-matchable
// scope-rule table and the egress binding, one row each, keyed "project".
// They are control state in the shell class: durable, never part of the
// content digest, never a wake reason — an operator edit changes what the
// next dispatch carries, not what the decider should react to. The rows keep
// the documents' revision contract so two consoles cannot silently overwrite
// each other; the journal history is not retained for them (the revision and
// updated_by on the row are the audit line).

import (
	"bytes"
	"encoding/json"
	"errors"
	"time"

	"github.com/c1ayooo/4zrcin/internal/scope"
	"github.com/chainreactors/cyber/exts/4zfence/scoperules"
)

// Ledger kinds of the two rows. Row ids are fixed ("project"): a second row
// would make "which table rides the next dispatch" ambiguous.
const (
	scopeRulesKind  = "scope_rules"
	egressKind      = "egress_proxy"
	scopeRulesRowID = "project"
	egressRowID     = "project"
)

// ScopeRules returns the stored rule table. ok is false for the unconfigured
// project: the state where no extension rides the turn.
func (s *Store) ScopeRules() (scope.ScopeRulesRow, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.db.ScopeRules) == 0 {
		return scope.ScopeRulesRow{}, false
	}
	return s.db.ScopeRules[0], true
}

// ScopeRulesRevision is the current row's revision, 0 when unconfigured — the
// expected value a first save compares against.
func (s *Store) ScopeRulesRevision() uint64 {
	row, ok := s.ScopeRules()
	if !ok {
		return 0
	}
	return row.Revision
}

// SaveScopeRules writes the next revision of the rule table. expected is the
// revision the caller read (0 for a first save): a mismatch is a conflict,
// not a silent overwrite. The table is validated here too — the API layer
// reports field errors first, the store refuses anything that slipped past.
func (s *Store) SaveScopeRules(expected uint64, set scoperules.Set, by string) (scope.ScopeRulesRow, error) {
	if errs := scope.ValidateScopeRules(set); len(errs) > 0 {
		return scope.ScopeRulesRow{}, errors.New(fenceErrorsText(errs))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, found := s.scopeRulesRevisionLocked()
	if found && current != expected {
		return s.db.ScopeRules[0], ErrDocumentConflict
	}
	if !found && expected != 0 {
		return scope.ScopeRulesRow{}, ErrDocumentConflict
	}
	if found && scopeSetEqual(s.db.ScopeRules[0].Set, set) {
		return s.db.ScopeRules[0], nil
	}
	next := scope.ScopeRulesRow{
		Revision: current + 1, UpdatedAt: time.Now(), UpdatedBy: by, Set: set,
	}
	if found {
		s.db.ScopeRules[0] = next
	} else {
		s.db.ScopeRules = []scope.ScopeRulesRow{next}
	}
	if err := s.flushNoRev(scopeRulesKind); err != nil {
		return scope.ScopeRulesRow{}, err
	}
	return next, nil
}

// EgressProxy returns the stored egress binding. ok is false for the
// unconfigured project.
func (s *Store) EgressProxy() (scope.EgressRow, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.db.Egress) == 0 {
		return scope.EgressRow{}, false
	}
	return s.db.Egress[0], true
}

// SaveEgressProxy writes the next revision of the egress binding.
func (s *Store) SaveEgressProxy(expected uint64, config scope.EgressConfig, by string) (scope.EgressRow, error) {
	if err := scope.ValidateEgressURL(config.URL); err != nil {
		return scope.EgressRow{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, found := s.egressRevisionLocked()
	if found && current != expected {
		return s.db.Egress[0], ErrDocumentConflict
	}
	if !found && expected != 0 {
		return scope.EgressRow{}, ErrDocumentConflict
	}
	if found && s.db.Egress[0].Config == config {
		return s.db.Egress[0], nil
	}
	next := scope.EgressRow{
		Revision: current + 1, UpdatedAt: time.Now(), UpdatedBy: by, Config: config,
	}
	if found {
		s.db.Egress[0] = next
	} else {
		s.db.Egress = []scope.EgressRow{next}
	}
	if err := s.flushNoRev(egressKind); err != nil {
		return scope.EgressRow{}, err
	}
	return next, nil
}

func (s *Store) scopeRulesRevisionLocked() (uint64, bool) {
	if len(s.db.ScopeRules) > 0 {
		return s.db.ScopeRules[0].Revision, true
	}
	return 0, false
}

func (s *Store) egressRevisionLocked() (uint64, bool) {
	if len(s.db.Egress) > 0 {
		return s.db.Egress[0].Revision, true
	}
	return 0, false
}

// scopeSetEqual compares two rule tables by their wire form: the JSON the
// node would receive is the only identity that matters.
func scopeSetEqual(a, b scoperules.Set) bool {
	ra, erra := json.Marshal(a)
	rb, errb := json.Marshal(b)
	return erra == nil && errb == nil && bytes.Equal(ra, rb)
}

func fenceErrorsText(errs []scope.FieldError) string {
	out := ""
	for i, e := range errs {
		if i > 0 {
			out += "；"
		}
		out += e.Error()
	}
	return out
}
