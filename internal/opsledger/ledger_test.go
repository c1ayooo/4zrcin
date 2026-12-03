package opsledger

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zops/ops"
)

func testConnection(t *testing.T, host string) ops.Connection {
	t.Helper()
	conn, err := ops.NewConnection(ops.ConnectionSpec{
		Kind: ops.KindSSH, Host: host, Port: 22, Username: "root",
		Auth: ops.AuthPassword, Source: ops.Source{Kind: ops.SourceManual, Operator: "operator"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func TestLedgerRoundTripIsAtomicAndSealed(t *testing.T) {
	cases := t.TempDir()
	sealer := NewWebShellSealer([]byte("instance-secret"))
	id := NewID()
	sealed, err := sealer.Seal(id, ops.Credential{Password: "hunter2"})
	if err != nil {
		t.Fatal(err)
	}
	created, err := Create(cases, id, testConnection(t, "10.0.0.8"), sealed, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if created.Connection.Revision() != 1 || created.CreatedBy != "operator" || created.UpdatedBy != "operator" {
		t.Fatalf("created = %+v", created)
	}
	file := filepath.Join(cases, ".ops", "connections", id+".json")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "hunter2") {
		t.Fatal("ledger file holds the plaintext credential")
	}
	entries, err := os.ReadDir(filepath.Dir(file))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != id+".json" {
		t.Fatalf("atomic write left stray files: %v", entries)
	}

	stored, err := Get(cases, id)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := sealer.Open(stored.ID, stored.Sealed)
	if err != nil || opened.Password != "hunter2" {
		t.Fatalf("sealed credential does not open: %+v, %v", opened, err)
	}

	if _, err := Update(cases, id, 0, testConnection(t, "10.0.0.9"), sealed, "operator"); !errors.Is(err, ops.ErrConflict) {
		t.Fatalf("stale update err = %v, want ErrConflict", err)
	}
	updateConn := testConnection(t, "10.0.0.9")
	updated, err := Update(cases, id, 1, updateConn, sealed, "operator")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Connection.Revision() != 2 || updated.Connection.Host() != "10.0.0.9" ||
		updated.Connection.Source() != created.Connection.Source() || updated.CreatedBy != "operator" {
		t.Fatalf("updated = %+v", updated)
	}

	rows, err := List(cases)
	if err != nil || len(rows) != 1 || rows[0].ID != id {
		t.Fatalf("list = %+v, %v", rows, err)
	}

	if err := Delete(cases, id); err != nil {
		t.Fatal(err)
	}
	if _, err := Get(cases, id); !errors.Is(err, ErrMissing) {
		t.Fatalf("get after delete = %v, want ErrMissing", err)
	}
	if rows, err := List(cases); err != nil || len(rows) != 0 {
		t.Fatalf("list after delete = %+v, %v", rows, err)
	}
	if _, err := Get(cases, "not-an-id"); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("invalid id err = %v, want ErrInvalidID", err)
	}
}

// The sealed block is bound to its connection id: moving the ciphertext onto
// another row must not open.
func TestSealerBindsCiphertextToItsConnection(t *testing.T) {
	sealer := NewWebShellSealer([]byte("instance-secret"))
	sealed, err := sealer.Seal("oc_aaaaaaa", ops.Credential{Password: "hunter2"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sealer.Open("oc_bbbbbbb", sealed); err == nil {
		t.Fatal("ciphertext opened under another connection id")
	}
	opened, err := sealer.Open("oc_aaaaaaa", sealed)
	if err != nil || opened.Password != "hunter2" {
		t.Fatalf("open = %+v, %v", opened, err)
	}
	unready := NewWebShellSealer(nil)
	if unready.Ready() {
		t.Fatal("an empty instance secret produced a ready sealer")
	}
	if _, err := unready.Seal("oc_aaaaaaa", ops.Credential{Password: "x"}); err == nil {
		t.Fatal("an unready sealer sealed a credential")
	}
}

func TestRecordProbeIsRowLocalAndDoesNotTouchRevision(t *testing.T) {
	cases := t.TempDir()
	sealer := NewWebShellSealer([]byte("instance-secret"))
	id := NewID()
	sealed, err := sealer.Seal(id, ops.Credential{Password: "hunter2"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Create(cases, id, testConnection(t, "10.0.0.8"), sealed, "operator"); err != nil {
		t.Fatal(err)
	}
	entry, err := RecordProbe(cases, id, ProbeRecord{OK: true, Fingerprint: "SHA256:abc"})
	if err != nil {
		t.Fatal(err)
	}
	if entry.Connection.Revision() != 1 || entry.LastProbe == nil || !entry.LastProbe.OK || entry.LastProbe.Fingerprint != "SHA256:abc" {
		t.Fatalf("probe row = %+v", entry)
	}
	stored, err := Get(cases, id)
	if err != nil || stored.LastProbe == nil || stored.Connection.Revision() != 1 {
		t.Fatalf("stored probe = %+v %v", stored, err)
	}
	if _, err := RecordProbe(cases, "not-an-id", ProbeRecord{OK: true}); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("invalid id = %v", err)
	}
	if _, err := RecordProbe(cases, NewID(), ProbeRecord{OK: true}); !errors.Is(err, ErrMissing) {
		t.Fatalf("missing row = %v", err)
	}
}
