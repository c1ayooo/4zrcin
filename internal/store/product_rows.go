package store

// 4z fork-owned. The product's ledger row kinds: the webshell ledger, the
// scan-job list and the retest ledger. They are control state like operator
// requests — never woken for, never part of the content digest. The kernel
// carries three short hooks so these rows load, import and project: a case in
// appendRow, a call in visitKinds and a call in DB.clone.

import (
	"encoding/json"
	"fmt"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/scope"
)

// The fence rows are typed in the product package; aliased so the kernel's
// DB struct can name them without importing it.
type ScopeRulesRow = scope.ScopeRulesRow
type EgressRow = scope.EgressRow

// retestKind is the ledger kind of a post-fix retest row (retest.go).
const retestKind = "retest"

// appendProductRow decodes one product row during load, import or replay.
func appendProductRow(db *DB, kind string, raw []byte) error {
	switch kind {
	case "shell":
		var v model.Shell
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Shells = append(db.Shells, v)
	case "scan_job":
		var v model.ScanJob
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.ScanJobs = append(db.ScanJobs, v)
	case "scope_rules":
		var v ScopeRulesRow
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.ScopeRules = append(db.ScopeRules, v)
	case "egress_proxy":
		var v EgressRow
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Egress = append(db.Egress, v)
	case retestKind:
		var v model.Retest
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Retests = append(db.Retests, v)
	default:
		return fmt.Errorf("unknown ledger row %s", kind)
	}
	return nil
}

// visitProductKinds hands the product rows to the same visitor the kernel rows
// get, so flush, point reads and journal projection see them.
func visitProductKinds(db *DB, allowed func(string) bool, visit func(string, string, int, any)) {
	if allowed("shell") {
		for i, v := range db.Shells {
			visit("shell", v.ID, i, v)
		}
	}
	if allowed("scan_job") {
		for i, v := range db.ScanJobs {
			visit("scan_job", v.ID, i, v)
		}
	}
	// Both fence rows are singletons keyed "project".
	if allowed("scope_rules") {
		for i, v := range db.ScopeRules {
			visit("scope_rules", "project", i, v)
		}
	}
	if allowed("egress_proxy") {
		for i, v := range db.Egress {
			visit("egress_proxy", "project", i, v)
		}
	}
	if allowed(retestKind) {
		for i, v := range db.Retests {
			visit(retestKind, v.ID, i, v)
		}
	}
}

// cloneProduct copies the product rows into a detached snapshot.
func (out *DB) cloneProduct(db *DB) {
	out.Shells = append([]model.Shell(nil), db.Shells...)
	out.ScanJobs = append([]model.ScanJob(nil), db.ScanJobs...)
	out.ScopeRules = append([]ScopeRulesRow(nil), db.ScopeRules...)
	out.Egress = append([]EgressRow(nil), db.Egress...)
	out.Retests = append([]model.Retest(nil), db.Retests...)
}
