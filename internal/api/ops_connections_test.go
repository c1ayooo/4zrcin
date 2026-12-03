package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zops/ops"
	"github.com/c1ayooo/4zrcin/internal/opsledger"
)

// opsConnectionServer is a project server with the same instance-key sealer the
// hub injects. The ledger lives under the temporary project's case directory,
// so every test also proves nothing was written to the ledger database.
func opsConnectionServer(t *testing.T) *Server {
	t.Helper()
	s, _ := newBindingServer(t)
	s.OpsSealer = opsledger.NewWebShellSealer([]byte("instance-secret"))
	return s
}

type opsJSONCredential struct {
	Password   string `json:"password"`
	PrivateKey string `json:"private_key"`
	Passphrase string `json:"passphrase"`
}

type opsJSONConnection struct {
	ID           string        `json:"id"`
	Kind         string        `json:"kind"`
	Host         string        `json:"host"`
	Port         int           `json:"port"`
	Username     string        `json:"username"`
	Auth         string        `json:"auth"`
	Database     string        `json:"database"`
	Fingerprint  string        `json:"fingerprint"`
	AllowWrite   bool          `json:"allow_write"`
	TLS          string        `json:"tls"`
	Revision     int64         `json:"revision"`
	Source       opsJSONSource `json:"source"`
	SourceRunID  string        `json:"source_run_id"`
	OriginFactID string        `json:"origin_fact_id"`
	OriginRunID  string        `json:"origin_run_id"`
	SourceState  string        `json:"source_state"`
	SourceNote   string        `json:"source_note"`
	LastProbe    *struct {
		At          string `json:"at"`
		OK          bool   `json:"ok"`
		Fingerprint string `json:"fingerprint"`
		Version     string `json:"version"`
		ErrorCode   string `json:"error_code"`
	} `json:"last_probe"`
	CreatedBy  string             `json:"created_by"`
	UpdatedBy  string             `json:"updated_by"`
	CreatedAt  time.Time          `json:"created_at"`
	UpdatedAt  time.Time          `json:"updated_at"`
	Credential *opsJSONCredential `json:"credential"`
	// CredentialError is set on a list row whose sealed block the current
	// instance key cannot open; detail answers 409 instead.
	CredentialError string `json:"credential_error"`
}

type opsJSONSource struct {
	Kind     string `json:"kind"`
	FactID   string `json:"fact_id"`
	Operator string `json:"operator"`
}

type opsJSONEnvelope struct {
	Connection opsJSONConnection `json:"connection"`
}

type opsJSONList struct {
	Connections []opsJSONConnection `json:"connections"`
}

func createOpsConnection(t *testing.T, s *Server, body map[string]any) opsJSONConnection {
	t.Helper()
	rec := call(t, s, http.MethodPost, "/api/ops/connections", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	var out opsJSONEnvelope
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Connection
}

func listOpsConnections(t *testing.T, s *Server) (opsJSONList, *http.Response) {
	t.Helper()
	rec := call(t, s, http.MethodGet, "/api/ops/connections", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	var out opsJSONList
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	resp := rec.Result()
	t.Cleanup(func() { _ = resp.Body.Close() })
	return out, resp
}

func opsLedgerFile(s *Server, id string) string {
	return filepath.Join(s.CaseRoot, ".ops", "connections", id+".json")
}

// A manual connection is sealed into the case ledger and never into the
// database; the create response is an operation response, so it carries no
// credential, while list and detail hand the operator the plaintext.
func TestOpsConnectionCreateListDetailAndDelete(t *testing.T) {
	s := opsConnectionServer(t)
	before := s.Store.Revision()

	create := call(t, s, http.MethodPost, "/api/ops/connections", map[string]any{
		"kind": "ssh", "host": "10.0.0.8", "port": 22, "username": "root", "auth": "password",
		"credential": map[string]any{"password": "hunter2"},
	})
	if create.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", create.Code, create.Body)
	}
	if create.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("create response is cacheable")
	}
	if body := create.Body.String(); strings.Contains(body, "hunter2") || strings.Contains(body, `"credential"`) {
		t.Fatalf("operation response carries the credential: %s", body)
	}
	var created opsJSONEnvelope
	if err := json.Unmarshal(create.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	row := created.Connection
	if !strings.HasPrefix(row.ID, "oc_") || row.Kind != "ssh" || row.Host != "10.0.0.8" || row.Port != 22 ||
		row.Username != "root" || row.Auth != "password" || row.Revision != 1 {
		t.Fatalf("created = %+v", row)
	}
	if row.Source.Kind != "manual" || row.Source.Operator != "operator" ||
		row.CreatedBy != "operator" || row.UpdatedBy != "operator" || row.CreatedAt.IsZero() {
		t.Fatalf("provenance = %+v", row)
	}

	file := opsLedgerFile(s, row.ID)
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("ledger file: %v", err)
	}
	if strings.Contains(string(raw), "hunter2") {
		t.Fatal("ledger file holds the plaintext credential")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("ledger file mode = %o, want 600", info.Mode().Perm())
		}
	}

	list, resp := listOpsConnections(t, s)
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("list response is cacheable")
	}
	if len(list.Connections) != 1 || list.Connections[0].ID != row.ID {
		t.Fatalf("list = %+v", list.Connections)
	}
	if list.Connections[0].Credential == nil || list.Connections[0].Credential.Password != "hunter2" {
		t.Fatalf("list does not carry the plaintext password: %+v", list.Connections[0].Credential)
	}

	detail := call(t, s, http.MethodGet, "/api/ops/connections/"+row.ID, nil)
	if detail.Code != http.StatusOK || detail.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("detail = %d cache=%q %s", detail.Code, detail.Header().Get("Cache-Control"), detail.Body)
	}
	var got opsJSONEnvelope
	if err := json.Unmarshal(detail.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Connection.Credential == nil || got.Connection.Credential.Password != "hunter2" {
		t.Fatalf("detail does not carry the plaintext password: %+v", got.Connection.Credential)
	}

	del := call(t, s, http.MethodDelete, "/api/ops/connections/"+row.ID, nil)
	if del.Code != http.StatusOK || !strings.Contains(del.Body.String(), `"deleted":true`) {
		t.Fatalf("delete = %d %s", del.Code, del.Body)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("ledger file survived delete: %v", err)
	}
	if again := call(t, s, http.MethodGet, "/api/ops/connections/"+row.ID, nil); again.Code != http.StatusNotFound {
		t.Fatalf("detail after delete = %d %s", again.Code, again.Body)
	}
	if s.Store.Revision() != before {
		t.Fatalf("connection ledger changed the ledger version: %d -> %d", before, s.Store.Revision())
	}
}

// The MongoDB TLS choice is the module's closed set: the manual form stores it
// on the row, detail reports it, an update can change it, and leaving it out
// means the direct default. Nothing here redacts or invents a mode.
func TestOpsConnectionMongoDBTLS(t *testing.T) {
	s := opsConnectionServer(t)
	row := createOpsConnection(t, s, map[string]any{
		"kind": "mongodb", "host": "10.0.0.7", "port": 27017, "username": "reader", "auth": "password",
		"database": "app", "tls": "verify",
		"credential": map[string]any{"password": "secret"},
	})
	if row.TLS != "verify" {
		t.Fatalf("create tls = %q, want verify", row.TLS)
	}
	detail := call(t, s, http.MethodGet, "/api/ops/connections/"+row.ID, nil)
	if detail.Code != http.StatusOK {
		t.Fatalf("detail = %d %s", detail.Code, detail.Body)
	}
	var got opsJSONEnvelope
	if err := json.Unmarshal(detail.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Connection.TLS != "verify" {
		t.Fatalf("detail tls = %q, want verify", got.Connection.TLS)
	}

	update := call(t, s, http.MethodPut, "/api/ops/connections/"+row.ID, map[string]any{
		"kind": "mongodb", "host": "10.0.0.7", "port": 27017, "username": "reader", "auth": "password",
		"database": "app", "tls": "skip-verify", "revision": 1,
	})
	if update.Code != http.StatusOK {
		t.Fatalf("update = %d %s", update.Code, update.Body)
	}
	var updated opsJSONEnvelope
	if err := json.Unmarshal(update.Body.Bytes(), &updated); err != nil {
		t.Fatal(err)
	}
	if updated.Connection.TLS != "skip-verify" {
		t.Fatalf("updated tls = %q, want skip-verify", updated.Connection.TLS)
	}
	raw, err := os.ReadFile(opsLedgerFile(s, row.ID))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"tls": "skip-verify"`) {
		t.Fatalf("ledger row does not keep the tls choice: %s", raw)
	}

	direct := createOpsConnection(t, s, map[string]any{
		"kind": "mongodb", "host": "10.0.0.7", "port": 27017, "username": "reader", "auth": "password",
		"database":   "app",
		"credential": map[string]any{"password": "secret"},
	})
	if direct.TLS != "off" {
		t.Fatalf("omitted tls = %q, want off", direct.TLS)
	}
}

// Saving a connection checks the revision the operator based the form on: a
// stale save is refused with the conflict spelled out, and the stored row is
// untouched. The source pointer created with the row survives the edit.
func TestOpsConnectionUpdateChecksRevisionAndKeepsSource(t *testing.T) {
	s := opsConnectionServer(t)
	before := s.Store.Revision()
	row := createOpsConnection(t, s, map[string]any{
		"kind": "ssh", "host": "10.0.0.8", "port": 22, "username": "root", "auth": "password",
		"credential": map[string]any{"password": "hunter2"},
	})

	update := call(t, s, http.MethodPut, "/api/ops/connections/"+row.ID, map[string]any{
		"kind": "ssh", "host": "10.0.0.9", "port": 2222, "username": "root", "auth": "password",
		"revision": 1, "credential": map[string]any{"password": "newpass"},
	})
	if update.Code != http.StatusOK {
		t.Fatalf("update = %d %s", update.Code, update.Body)
	}
	if body := update.Body.String(); strings.Contains(body, "newpass") || strings.Contains(body, `"credential"`) {
		t.Fatalf("update response carries the credential: %s", body)
	}
	var saved opsJSONEnvelope
	if err := json.Unmarshal(update.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Connection.Revision != 2 || saved.Connection.Host != "10.0.0.9" || saved.Connection.Port != 2222 {
		t.Fatalf("saved = %+v", saved.Connection)
	}
	if saved.Connection.Source != row.Source {
		t.Fatalf("source pointer changed: %+v -> %+v", row.Source, saved.Connection.Source)
	}
	if saved.Connection.CreatedBy != "operator" || saved.Connection.UpdatedBy != "operator" {
		t.Fatalf("provenance = %+v", saved.Connection)
	}

	stale := call(t, s, http.MethodPut, "/api/ops/connections/"+row.ID, map[string]any{
		"kind": "ssh", "host": "10.0.0.10", "port": 22, "username": "root", "auth": "password",
		"revision": 1, "credential": map[string]any{"password": "stale"},
	})
	if stale.Code != http.StatusConflict {
		t.Fatalf("stale update = %d %s", stale.Code, stale.Body)
	}
	if !strings.Contains(stale.Body.String(), "已被别人改过") {
		t.Fatalf("stale update does not explain the conflict: %s", stale.Body)
	}

	list, _ := listOpsConnections(t, s)
	if len(list.Connections) != 1 || list.Connections[0].Revision != 2 ||
		list.Connections[0].Host != "10.0.0.9" || list.Connections[0].Credential == nil ||
		list.Connections[0].Credential.Password != "newpass" {
		t.Fatalf("stale save changed the row: %+v", list.Connections)
	}
	if s.Store.Revision() != before {
		t.Fatalf("connection update changed the ledger version: %d -> %d", before, s.Store.Revision())
	}
}

// An update without a credential keeps the stored one; key material round-trips
// unchanged through list and detail.
func TestOpsConnectionUpdateWithoutCredentialKeepsThePrivateKey(t *testing.T) {
	s := opsConnectionServer(t)
	_, privateKey, err := ops.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	row := createOpsConnection(t, s, map[string]any{
		"kind": "ssh", "host": "10.0.0.8", "port": 22, "username": "root", "auth": "key",
		"credential": map[string]any{"private_key": privateKey},
	})

	update := call(t, s, http.MethodPut, "/api/ops/connections/"+row.ID, map[string]any{
		"kind": "ssh", "host": "10.0.0.8", "port": 2200, "username": "root", "auth": "key",
		"revision": 1,
	})
	if update.Code != http.StatusOK {
		t.Fatalf("update = %d %s", update.Code, update.Body)
	}
	list, _ := listOpsConnections(t, s)
	if len(list.Connections) != 1 || list.Connections[0].Revision != 2 {
		t.Fatalf("list = %+v", list.Connections)
	}
	cred := list.Connections[0].Credential
	if cred == nil || cred.PrivateKey != privateKey || cred.Password != "" {
		t.Fatalf("stored private key changed: %+v", cred)
	}
	detail := call(t, s, http.MethodGet, "/api/ops/connections/"+row.ID, nil)
	var got opsJSONEnvelope
	if err := json.Unmarshal(detail.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Connection.Credential == nil || got.Connection.Credential.PrivateKey != privateKey {
		t.Fatalf("detail private key = %+v", got.Connection.Credential)
	}
}

// No sealer means no connection can be registered or read back as plaintext;
// the answer says so instead of sealing under a derivable key. A rotated
// instance key leaves the row in the ledger but answers "register again", and
// deletion still only removes the row.
func TestOpsConnectionSealerNotReadyAndRotated(t *testing.T) {
	s, _ := newBindingServer(t)
	if rec := call(t, s, http.MethodPost, "/api/ops/connections", map[string]any{
		"kind": "ssh", "host": "10.0.0.8", "port": 22, "username": "root", "auth": "password",
		"credential": map[string]any{"password": "hunter2"},
	}); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "封存") {
		t.Fatalf("create without sealer = %d %s", rec.Code, rec.Body)
	}
	if rec := call(t, s, http.MethodGet, "/api/ops/connections", nil); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("list without sealer = %d %s", rec.Code, rec.Body)
	}
	s.OpsSealer = opsledger.NewWebShellSealer(nil)
	if s.OpsSealer.Ready() {
		t.Fatal("an empty instance secret produced a ready sealer")
	}
	if rec := call(t, s, http.MethodPost, "/api/ops/connections", map[string]any{
		"kind": "ssh", "host": "10.0.0.8", "port": 22, "username": "root", "auth": "password",
		"credential": map[string]any{"password": "hunter2"},
	}); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("create with an unready sealer = %d %s", rec.Code, rec.Body)
	}

	s.OpsSealer = opsledger.NewWebShellSealer([]byte("instance-secret"))
	row := createOpsConnection(t, s, map[string]any{
		"kind": "ssh", "host": "10.0.0.8", "port": 22, "username": "root", "auth": "password",
		"credential": map[string]any{"password": "hunter2"},
	})
	s.OpsSealer = opsledger.NewWebShellSealer([]byte("rotated"))
	if rec := call(t, s, http.MethodGet, "/api/ops/connections/"+row.ID, nil); rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), "重新登记") {
		t.Fatalf("detail after rotation = %d %s", rec.Code, rec.Body)
	}
	// A row the new key can open keeps the list usable: the old row is shown
	// with its re-register reason instead of failing the whole page.
	fresh := createOpsConnection(t, s, map[string]any{
		"kind": "ssh", "host": "10.0.0.9", "port": 22, "username": "root", "auth": "password",
		"credential": map[string]any{"password": "newsecret"},
	})
	list, _ := listOpsConnections(t, s)
	if len(list.Connections) != 2 {
		t.Fatalf("list after rotation = %+v", list.Connections)
	}
	var stale, healthy *opsJSONConnection
	for i := range list.Connections {
		switch list.Connections[i].ID {
		case row.ID:
			stale = &list.Connections[i]
		case fresh.ID:
			healthy = &list.Connections[i]
		}
	}
	if stale == nil || stale.Credential != nil || !strings.Contains(stale.CredentialError, "重新登记") {
		t.Fatalf("stale row = %+v", stale)
	}
	if healthy == nil || healthy.Credential == nil || healthy.Credential.Password != "newsecret" {
		t.Fatalf("healthy row = %+v", healthy)
	}
	if rec := call(t, s, http.MethodDelete, "/api/ops/connections/"+row.ID, nil); rec.Code != http.StatusOK {
		t.Fatalf("delete after rotation = %d %s", rec.Code, rec.Body)
	}
}

// A malformed path id is caller input, not a storage failure: it answers 400
// and names the id instead of wrapping a 500.
func TestOpsConnectionInvalidIDIsCallerInput(t *testing.T) {
	s := opsConnectionServer(t)
	if rec := call(t, s, http.MethodGet, "/api/ops/connections/not-an-id", nil); rec.Code != http.StatusBadRequest ||
		!strings.Contains(rec.Body.String(), "id") {
		t.Fatalf("get invalid id = %d %s", rec.Code, rec.Body)
	}
	if rec := call(t, s, http.MethodDelete, "/api/ops/connections/not-an-id", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("delete invalid id = %d %s", rec.Code, rec.Body)
	}
	if rec := call(t, s, http.MethodPut, "/api/ops/connections/not-an-id", map[string]any{
		"kind": "ssh", "host": "10.0.0.8", "port": 22, "username": "root", "auth": "password",
		"revision": 1, "credential": map[string]any{"password": "hunter2"},
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("update invalid id = %d %s", rec.Code, rec.Body)
	}
}

// Validation is the module's, and the error names the offending field. Nothing
// reaches the ledger on a rejected request.
func TestOpsConnectionInvalidInputNamesTheField(t *testing.T) {
	s := opsConnectionServer(t)
	base := func() map[string]any {
		return map[string]any{
			"kind": "ssh", "host": "10.0.0.8", "port": 22, "username": "root", "auth": "password",
			"credential": map[string]any{"password": "hunter2"},
		}
	}
	cases := []struct {
		name  string
		body  func() map[string]any
		field string
	}{
		{"host", func() map[string]any { b := base(); b["host"] = ""; return b }, "字段 host"},
		{"port", func() map[string]any { b := base(); b["port"] = 70000; return b }, "字段 port"},
		{"kind", func() map[string]any { b := base(); b["kind"] = "telnet"; return b }, "字段 kind"},
		{"auth", func() map[string]any { b := base(); b["auth"] = "agent"; return b }, "字段 auth"},
		{"database", func() map[string]any { b := base(); b["database"] = "app"; return b }, "字段 database"},
		{"private_key", func() map[string]any {
			b := base()
			b["auth"] = "key"
			delete(b, "credential")
			return b
		}, "字段 credential.private_key"},
		{"tls", func() map[string]any { b := base(); b["tls"] = "require"; return b }, "字段 tls"},
		{"tls_kind", func() map[string]any {
			b := base()
			b["kind"] = "mysql"
			b["tls"] = "verify"
			return b
		}, "字段 tls"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := call(t, s, http.MethodPost, "/api/ops/connections", tc.body())
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("create = %d %s", rec.Code, rec.Body)
			}
			if !strings.Contains(rec.Body.String(), tc.field) {
				t.Fatalf("error does not name %q: %s", tc.field, rec.Body)
			}
		})
	}
	if list, _ := listOpsConnections(t, s); len(list.Connections) != 0 {
		t.Fatalf("rejected input reached the ledger: %+v", list.Connections)
	}
}

// Deleting one row leaves the other row and its sealed file alone.
func TestOpsConnectionDeleteOnlyRemovesTheLedgerRow(t *testing.T) {
	s := opsConnectionServer(t)
	first := createOpsConnection(t, s, map[string]any{
		"kind": "mysql", "host": "10.0.0.8", "port": 3306, "username": "app", "auth": "password",
		"database": "app", "credential": map[string]any{"password": "hunter2"},
	})
	second := createOpsConnection(t, s, map[string]any{
		"kind": "redis", "host": "10.0.0.9", "port": 6379, "auth": "password",
		"credential": map[string]any{"password": "redispass"},
	})
	if rec := call(t, s, http.MethodDelete, "/api/ops/connections/"+first.ID, nil); rec.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(opsLedgerFile(s, first.ID)); !os.IsNotExist(err) {
		t.Fatalf("deleted row file remains: %v", err)
	}
	if _, err := os.Stat(opsLedgerFile(s, second.ID)); err != nil {
		t.Fatalf("sibling row file removed: %v", err)
	}
	list, _ := listOpsConnections(t, s)
	if len(list.Connections) != 1 || list.Connections[0].ID != second.ID {
		t.Fatalf("list = %+v", list.Connections)
	}
	if rec := call(t, s, http.MethodDelete, "/api/ops/connections/oc_missing", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("delete unknown = %d %s", rec.Code, rec.Body)
	}
}
