package store

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/scope"
	"github.com/chainreactors/cyber/exts/4zfence/scoperules"
)

// rewriteLedgerVersion stamps a closed ledger with the schema version an older
// build wrote. The ledger is a private file, so the test edits its meta row the
// same way a previous release left it: no DDL change, only the integer.
func rewriteLedgerVersion(t *testing.T, path string, version int) {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteURL(path, false))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var raw []byte
	if err := db.QueryRow("SELECT payload FROM meta WHERE id=1").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var meta sqliteMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	meta.Version = version
	out, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE meta SET payload=? WHERE id=1", out); err != nil {
		t.Fatal(err)
	}
}

func ledgerVersion(t *testing.T, path string) int {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteURL(path, false))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var raw []byte
	if err := db.QueryRow("SELECT payload FROM meta WHERE id=1").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var meta sqliteMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	return meta.Version
}

// Ledgers at schema 17 and earlier hold proposal rows (and, before 17, fact
// status/confidence semantics) that no longer exist, so opening them is refused:
// the build neither reads nor migrates them.
func TestLedgerSchema17IsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	s, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateIntent(model.Intent{Title: "旧项目里的意图"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	rewriteLedgerVersion(t, path, 17)

	if _, err := OpenSQLite(path); err == nil {
		t.Fatal("a schema 17 ledger was accepted")
	} else if !strings.Contains(err.Error(), "unsupported ledger schema 17") {
		t.Fatalf("refusal does not name the schema: %v", err)
	}
}

// A ledger from a future build is refused: accepting it would read rows this
// build may not understand.
func TestLedgerFutureSchemaIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	s, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	future := schemaVersion + 1
	rewriteLedgerVersion(t, path, future)
	if _, err := OpenSQLite(path); err == nil {
		t.Fatalf("a schema %d ledger was accepted", future)
	} else if !strings.Contains(err.Error(), "unsupported ledger schema "+strconv.Itoa(future)) {
		t.Fatalf("refusal does not name the schema: %v", err)
	}
}

// Schema 19 only added row kinds (scan_job, scope_rules, egress_proxy), so a
// ledger an older build wrote at schema 18 must still open and write here.
// This is the contract that makes the bump safe in one direction; the other
// direction (an 19 ledger under an 18 build) is what the version stamp refuses.
func TestLedgerSchema18StillOpensAndWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	s, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateIntent(model.Intent{Title: "十八的账本"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	rewriteLedgerVersion(t, path, schemaMinReadable)

	reopened, err := OpenSQLite(path)
	if err != nil {
		t.Fatalf("a schema %d ledger was refused: %v", schemaMinReadable, err)
	}
	defer func() { _ = reopened.Close() }()
	in, err := reopened.CreateIntent(model.Intent{Title: "写进去一条"})
	if err != nil {
		t.Fatalf("writing to a schema %d ledger failed: %v", schemaMinReadable, err)
	}
	if got, ok := reopened.GetIntent(in.ID); !ok || got.Title != "写进去一条" {
		t.Fatalf("the write did not survive: %+v ok=%v", got, ok)
	}
}

// A ledger carrying every row kind this build knows reads back whole: the
// version bump exists so these rows can never surprise a build that predates
// them.
func TestLedgerWithFenceAndScanJobRowsReadsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	s, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveScopeRules(0, scoperules.Set{
		Enabled: true, DefaultAction: scoperules.ActionRecord,
		Rules: []scoperules.Rule{{ID: "r1", Action: scoperules.ActionRecord, Method: "*", Host: "10.0.0.0/8"}},
	}, "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveEgressProxy(0, scope.EgressConfig{Enabled: true, URL: "http://127.0.0.1:8080"}, "operator"); err != nil {
		t.Fatal(err)
	}
	job, err := s.CreateScanJob(model.ScanJob{RequestID: "req-schema-19", Target: "10.0.0.1", Mode: "quick", Status: model.ScanJobStatusSubmitting})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := OpenSQLite(path)
	if err != nil {
		t.Fatalf("a ledger with the new row kinds does not open: %v", err)
	}
	defer func() { _ = reopened.Close() }()
	if row, ok := reopened.ScopeRules(); !ok || len(row.Set.Rules) != 1 {
		t.Fatalf("scope rules lost: %+v ok=%v", row, ok)
	}
	if _, ok := reopened.EgressProxy(); !ok {
		t.Fatal("egress proxy lost")
	}
	if _, ok := reopened.GetScanJob(job.ID); !ok {
		t.Fatal("scan job lost")
	}
}

// A fresh ledger is written at the current schema, and bookkeeping writes do not
// move it backwards.
func TestLedgerIsWrittenAtTheCurrentSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	s, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	in, err := s.CreateIntent(model.Intent{Title: "意图"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if v := ledgerVersion(t, path); v != schemaVersion {
		t.Fatalf("the stamp after writing an intent is %d, want %d", v, schemaVersion)
	}
	reopened, err := OpenSQLite(path)
	if err != nil {
		t.Fatalf("the current-schema ledger does not open: %v", err)
	}
	defer func() { _ = reopened.Close() }()
	if got, ok := reopened.GetIntent(in.ID); !ok || got.Title != "意图" {
		t.Fatalf("the intent did not survive: %+v", got)
	}
}
