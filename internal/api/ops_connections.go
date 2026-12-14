package api

// The project's remote-connection ledger (4zops ticket 03). The operator
// enters an SSH or database connection by hand; the credential is sealed with
// the same instance-key implementation the managed WebShell uses, and the row
// lives in the case directory, not in the ledger database. It is operator
// project state like the webshell ledger and login material, so the routes
// register once on the project mux from Register.
//
// List and detail hand back the plaintext password and private key (the user
// decided not to redact them), so their responses are no-store. Create, update
// and delete are operation responses and carry no credential. Nothing here
// logs a request body or a credential.

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/c1ayooo/4zops/ops"
	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/opsledger"
)

// OpsSealer is the shell-side contract the hub injects: the module's Sealer
// plus readiness, so an instance without a sealing key answers 503 instead of
// sealing under a derivable key.
type OpsSealer interface {
	ops.Sealer
	Ready() bool
}

// opsCredentialView is the explicit plaintext view of a sealed credential. The
// module's Credential refuses direct serialization; the two read endpoints are
// precisely the exception the user asked for, so they spell the fields out.
type opsCredentialView struct {
	Password   string `json:"password,omitempty"`
	PrivateKey string `json:"private_key,omitempty"`
	Passphrase string `json:"passphrase,omitempty"`
}

// opsConnectionView is a ledger row as the API shows it. Credential is nil on
// operation responses; the list and detail routes fill it.
type opsConnectionView struct {
	ID           string             `json:"id"`
	Kind         ops.Kind           `json:"kind"`
	Host         string             `json:"host"`
	Port         int                `json:"port"`
	Username     string             `json:"username,omitempty"`
	Auth         ops.Auth           `json:"auth"`
	Database     string             `json:"database,omitempty"`
	Fingerprint  string             `json:"fingerprint,omitempty"`
	AllowWrite   bool               `json:"allow_write"`
	TLS          ops.TLSMode        `json:"tls"`
	Revision     int64              `json:"revision"`
	Source       ops.Source         `json:"source"`
	SourceRunID  string             `json:"source_run_id,omitempty"`
	OriginFactID string             `json:"origin_fact_id,omitempty"`
	OriginRunID  string             `json:"origin_run_id,omitempty"`
	LastProbe    *opsProbeView      `json:"last_probe,omitempty"`
	CreatedBy    string             `json:"created_by"`
	UpdatedBy    string             `json:"updated_by"`
	CreatedAt    time.Time          `json:"created_at"`
	UpdatedAt    time.Time          `json:"updated_at"`
	Credential   *opsCredentialView `json:"credential,omitempty"`
	// CredentialError explains why one list row has no plaintext credential
	// (the instance key rotated). The row stays visible so the operator can
	// re-register it; detail answers 409 instead, because there is only one row
	// to act on.
	CredentialError string `json:"credential_error,omitempty"`
}

// opsProbeView is the list's copy of the last probe; it stays a view type so a
// ledger JSON tag change cannot silently alter the HTTP contract.
type opsProbeView struct {
	At           time.Time `json:"at"`
	OK           bool      `json:"ok"`
	Fingerprint  string    `json:"fingerprint,omitempty"`
	Version      string    `json:"version,omitempty"`
	ErrorCode    string    `json:"error_code,omitempty"`
	ErrorMessage string    `json:"error_message,omitempty"`
}

type opsCredentialInput struct {
	Password   string `json:"password"`
	PrivateKey string `json:"private_key"`
	Passphrase string `json:"passphrase"`
}

// opsConnectionInput is one operator form. Source and revision are
// server-owned: the source stays manual/operator (or whatever the row already
// records), and the revision is the one the form was based on for updates.
type opsConnectionInput struct {
	Kind        string              `json:"kind"`
	Host        string              `json:"host"`
	Port        int                 `json:"port"`
	Username    string              `json:"username"`
	Auth        string              `json:"auth"`
	Database    string              `json:"database"`
	Fingerprint string              `json:"fingerprint"`
	AllowWrite  bool                `json:"allow_write"`
	TLS         string              `json:"tls"`
	Revision    int64               `json:"revision"`
	Credential  *opsCredentialInput `json:"credential"`
}

func (in opsConnectionInput) spec(source ops.Source) ops.ConnectionSpec {
	return ops.ConnectionSpec{
		Kind: ops.Kind(in.Kind), Host: in.Host, Port: in.Port,
		Username: in.Username, Auth: ops.Auth(in.Auth), Database: in.Database,
		Fingerprint: in.Fingerprint, Source: source,
		AllowWrite: in.AllowWrite, TLS: ops.TLSMode(in.TLS), Revision: in.Revision,
	}
}

func (in opsConnectionInput) credential() ops.Credential {
	if in.Credential == nil {
		return ops.Credential{}
	}
	return ops.Credential{
		Password:   in.Credential.Password,
		PrivateKey: in.Credential.PrivateKey,
		Passphrase: in.Credential.Passphrase,
	}
}

func newOpsConnectionView(entry opsledger.Entry, credential *ops.Credential) opsConnectionView {
	connection := entry.Connection
	view := opsConnectionView{
		ID: entry.ID, Kind: connection.Kind(), Host: connection.Host(), Port: connection.Port(),
		Username: connection.Username(), Auth: connection.Auth(), Database: connection.Database(),
		Fingerprint: connection.Fingerprint(), AllowWrite: connection.AllowWrite(),
		TLS: connection.TLS(), Revision: connection.Revision(), Source: connection.Source(),
		SourceRunID: entry.SourceRunID, OriginFactID: entry.OriginFactID, OriginRunID: entry.OriginRunID,
		LastProbe: opsProbeViewOf(entry.LastProbe),
		CreatedBy: entry.CreatedBy, UpdatedBy: entry.UpdatedBy,
		CreatedAt: entry.CreatedAt, UpdatedAt: entry.UpdatedAt,
	}
	if credential != nil {
		view.Credential = &opsCredentialView{
			Password: credential.Password, PrivateKey: credential.PrivateKey, Passphrase: credential.Passphrase,
		}
	}
	return view
}

func opsProbeViewOf(record *opsledger.ProbeRecord) *opsProbeView {
	if record == nil {
		return nil
	}
	return &opsProbeView{
		At: record.At, OK: record.OK, Fingerprint: record.Fingerprint, Version: record.Version,
		ErrorCode: record.ErrorCode, ErrorMessage: record.ErrorMessage,
	}
}

// opsConnectionLabel is what the project action log records: kind and address,
// never a credential.
func opsConnectionLabel(entry opsledger.Entry) string {
	return fmt.Sprintf("%s %s", entry.Connection.Kind(), entry.Connection.Address())
}

// requireOpsSealer answers 503 when the instance has no sealing key; callers
// say what they were trying to do (读取/登记/修改) so the answer is precise.
func (s *Server) requireOpsSealer(w http.ResponseWriter, action string) bool {
	if s.ProductState().OpsSealer != nil && s.ProductState().OpsSealer.Ready() {
		return true
	}
	writeErr(w, http.StatusServiceUnavailable, "本实例未配置连接凭据封存，无法"+action+"连接")
	return false
}

func (s *Server) decodeOpsConnection(w http.ResponseWriter, r *http.Request) (opsConnectionInput, bool) {
	var in opsConnectionInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "连接 JSON 无效或过大")
		return opsConnectionInput{}, false
	}
	return in, true
}

func (s *Server) listOpsConnections(w http.ResponseWriter, r *http.Request) {
	s.ProductState().opsMu.Lock()
	defer s.ProductState().opsMu.Unlock()
	if !s.requireOpsSealer(w, "读取") {
		return
	}
	rows, err := opsledger.List(s.CaseRoot)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取连接台账失败："+err.Error())
		return
	}
	views := make([]opsConnectionView, 0, len(rows))
	for _, row := range rows {
		credential, err := s.ProductState().OpsSealer.Open(row.ID, row.Sealed)
		if err != nil {
			view := newOpsConnectionView(row, nil)
			view.CredentialError = "凭据无法解封：实例密钥可能已轮换，请重新登记"
			views = append(views, view)
			continue
		}
		view := newOpsConnectionView(row, &credential)
		views = append(views, view)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	writeJSON(w, http.StatusOK, map[string]any{"connections": views})
}

func (s *Server) getOpsConnection(w http.ResponseWriter, r *http.Request) {
	s.ProductState().opsMu.Lock()
	defer s.ProductState().opsMu.Unlock()
	if !s.requireOpsSealer(w, "读取") {
		return
	}
	entry, err := opsledger.Get(s.CaseRoot, r.PathValue("id"))
	switch {
	case errors.Is(err, opsledger.ErrMissing):
		writeErr(w, http.StatusNotFound, err.Error())
		return
	case errors.Is(err, opsledger.ErrInvalidID):
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	case err != nil:
		writeErr(w, http.StatusInternalServerError, "读取连接台账失败："+err.Error())
		return
	}
	credential, err := s.ProductState().OpsSealer.Open(entry.ID, entry.Sealed)
	if err != nil {
		writeErr(w, http.StatusConflict,
			fmt.Sprintf("连接 %s 的凭据无法解封：实例密钥可能已轮换，请重新登记", entry.ID))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	view := newOpsConnectionView(entry, &credential)
	writeJSON(w, http.StatusOK, map[string]any{"connection": view})
}

func (s *Server) createOpsConnection(w http.ResponseWriter, r *http.Request) {
	s.ProductState().opsMu.Lock()
	defer s.ProductState().opsMu.Unlock()
	if !s.requireOpsSealer(w, "登记") {
		return
	}
	in, ok := s.decodeOpsConnection(w, r)
	if !ok {
		return
	}
	spec := in.spec(ops.Source{Kind: ops.SourceManual, Operator: collab.OperatorID})
	credential := in.credential()
	if err := ops.Validate(spec, credential); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	connection, err := ops.NewConnection(spec)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	id := opsledger.NewID()
	sealed, err := s.ProductState().OpsSealer.Seal(id, credential)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "封存连接凭据失败："+err.Error())
		return
	}
	entry, err := opsledger.CreateWithOrigin(s.CaseRoot, id, connection, sealed, collab.OperatorID, opsledger.Origin{})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "保存连接台账失败："+err.Error())
		return
	}
	s.recordAction("ops_connection_create", entry.ID, opsConnectionLabel(entry))
	if entry.Connection.AllowWrite() {
		s.recordAction("ops_write_enabled", entry.ID, opsConnectionLabel(entry))
	}
	view := newOpsConnectionView(entry, nil)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, map[string]any{"connection": view})
}

// listOpsConnectionsFromSession is the model's read face: addresses and
// provenance are useful for reuse, but the plaintext credential is an operator
// view and never appears here.
func (s *Server) listOpsConnectionsFromSession(w http.ResponseWriter, r *http.Request) {
	if _, ok := identityOf(r); !ok {
		writeErr(w, http.StatusUnauthorized, "缺少本轮协作身份")
		return
	}
	s.ProductState().opsMu.Lock()
	defer s.ProductState().opsMu.Unlock()
	rows, err := opsledger.List(s.CaseRoot)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取连接台账失败："+err.Error())
		return
	}
	views := make([]opsConnectionView, 0, len(rows))
	for _, row := range rows {
		views = append(views, newOpsConnectionView(row, nil))
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	writeJSON(w, http.StatusOK, map[string]any{"connections": views})
}

// createOpsConnectionFromSession is the model's ledger landing path. The run
// identity supplies both the closed source kind and its run id; a body field
// cannot override either. The credential is sealed with the same instance key
// as an operator entry, and the response carries no plaintext.
func (s *Server) createOpsConnectionFromSession(w http.ResponseWriter, r *http.Request) {
	id, ok := identityOf(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "缺少本轮协作身份")
		return
	}
	if strings.TrimSpace(id.RunID) == "" {
		writeErr(w, http.StatusUnauthorized, "本轮协作身份没有 run id")
		return
	}
	s.ProductState().opsMu.Lock()
	defer s.ProductState().opsMu.Unlock()
	if !s.requireOpsSealer(w, "登记") {
		return
	}
	in, ok := s.decodeOpsConnection(w, r)
	if !ok {
		return
	}
	source := ops.Source{Kind: ops.SourceModel, RunID: strings.TrimSpace(id.RunID)}
	spec := in.spec(source)
	credential := in.credential()
	if err := ops.Validate(spec, credential); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	connection, err := ops.NewConnection(spec)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	entryID := opsledger.NewID()
	sealed, err := s.ProductState().OpsSealer.Seal(entryID, credential)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "封存连接凭据失败："+err.Error())
		return
	}
	entry, err := opsledger.CreateWithOrigin(s.CaseRoot, entryID, connection, sealed, id.ParticipantID, opsledger.Origin{SourceRunID: source.RunID})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "保存连接台账失败："+err.Error())
		return
	}
	s.recordAction("ops_connection_create", entry.ID, opsConnectionLabel(entry))
	if entry.Connection.AllowWrite() {
		s.recordAction("ops_write_enabled", entry.ID, opsConnectionLabel(entry))
	}
	view := newOpsConnectionView(entry, nil)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	writeJSON(w, http.StatusCreated, map[string]any{"connection": view})
}

func (s *Server) updateOpsConnection(w http.ResponseWriter, r *http.Request) {
	s.ProductState().opsMu.Lock()
	defer s.ProductState().opsMu.Unlock()
	if !s.requireOpsSealer(w, "修改") {
		return
	}
	in, ok := s.decodeOpsConnection(w, r)
	if !ok {
		return
	}
	id := r.PathValue("id")
	current, err := opsledger.Get(s.CaseRoot, id)
	switch {
	case errors.Is(err, opsledger.ErrMissing):
		writeErr(w, http.StatusNotFound, err.Error())
		return
	case errors.Is(err, opsledger.ErrInvalidID):
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	case err != nil:
		writeErr(w, http.StatusInternalServerError, "读取连接台账失败："+err.Error())
		return
	}
	if err := ops.CheckRevision(current.Connection.Revision(), in.Revision); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	var credential ops.Credential
	if in.Credential == nil {
		credential, err = s.ProductState().OpsSealer.Open(id, current.Sealed)
		if err != nil {
			writeErr(w, http.StatusConflict,
				fmt.Sprintf("连接 %s 的凭据无法解封：实例密钥可能已轮换，请重新登记", id))
			return
		}
	} else {
		credential = in.credential()
	}
	spec := in.spec(current.Connection.Source())
	if err := ops.Validate(spec, credential); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	connection, err := ops.NewConnection(spec)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	sealed, err := s.ProductState().OpsSealer.Seal(id, credential)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "封存连接凭据失败："+err.Error())
		return
	}
	entry, err := opsledger.Update(s.CaseRoot, id, in.Revision, connection, sealed, collab.OperatorID)
	switch {
	case errors.Is(err, ops.ErrConflict):
		writeErr(w, http.StatusConflict, err.Error())
		return
	case errors.Is(err, opsledger.ErrMissing):
		writeErr(w, http.StatusNotFound, err.Error())
		return
	case errors.Is(err, opsledger.ErrInvalidID):
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	case err != nil:
		writeErr(w, http.StatusInternalServerError, "保存连接台账失败："+err.Error())
		return
	}
	s.recordAction("ops_connection_update", entry.ID, opsConnectionLabel(entry))
	if current.Connection.AllowWrite() != entry.Connection.AllowWrite() {
		kind := "ops_write_disabled"
		if entry.Connection.AllowWrite() {
			kind = "ops_write_enabled"
		}
		s.recordAction(kind, entry.ID, opsConnectionLabel(entry))
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"connection": newOpsConnectionView(entry, nil)})
}

func (s *Server) deleteOpsConnection(w http.ResponseWriter, r *http.Request) {
	s.ProductState().opsMu.Lock()
	defer s.ProductState().opsMu.Unlock()
	id := r.PathValue("id")
	err := opsledger.Delete(s.CaseRoot, id)
	switch {
	case errors.Is(err, opsledger.ErrMissing):
		writeErr(w, http.StatusNotFound, err.Error())
		return
	case errors.Is(err, opsledger.ErrInvalidID):
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	case err != nil:
		writeErr(w, http.StatusInternalServerError, "删除连接台账失败："+err.Error())
		return
	}
	s.recordAction("ops_connection_delete", id, "")
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}
