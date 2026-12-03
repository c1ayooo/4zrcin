// Package opsledger owns the project's remote-connection ledger: one sealed
// credential per SSH or database connection, kept under the case directory.
// It is project state, not evidence, and never touches the ledger database.
//
// The connection model and its validation come from the 4zops protocol library
// (package ops); this package stores what that library validated and enforces
// the revision check on updates. Credentials are sealed by the caller-injected
// ops.Sealer and the stored file holds only the sealed block. Reads that need
// plaintext open the block at the API layer; nothing here logs or prints it.
//
// The file layout follows the login-material precedent (internal/access): a
// hidden directory next to it under the case root, one JSON document per entry,
// files 0600 in a 0700 directory, written by temp file + rename so a crash
// leaves either the old row or the new one.
package opsledger

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/c1ayooo/4zops/ops"
	"github.com/c1ayooo/4zrcin/internal/store"
)

const (
	idPrefix = "oc"
	// caseDir and kindDir mirror internal/access's ".access" convention: case
	// state lives in a hidden directory under the shared case root.
	caseDir = ".ops"
	kindDir = "connections"
)

// ErrMissing reports that the ledger holds no row with the requested id.
var ErrMissing = errors.New("连接台账里没有这条连接")

// ErrInvalidID reports an id that this ledger could never have written. It is
// a caller-input problem, not a storage failure.
var ErrInvalidID = errors.New("无效的连接 id")

// Entry is one stored connection. The connection is validated by the module
// before it is written and again when the file is decoded; the credential is a
// separate sealed block and is never part of Connection.
type Entry struct {
	ID         string         `json:"id"`
	Connection ops.Connection `json:"connection"`
	Sealed     []byte         `json:"sealed"`
	// WriteSwitches records every allow-write toggle with the row itself, so
	// opening the switch and its audit line are one atomic file write.
	WriteSwitches []WriteSwitch `json:"write_switches,omitempty"`
	// SourceRunID is the run that declared this connection's fact. Origin* is
	// the fact an operator started from when filling the ledger by hand; both
	// are provenance the API annotates when the fact is withdrawn or gone.
	SourceRunID  string `json:"source_run_id,omitempty"`
	OriginFactID string `json:"origin_fact_id,omitempty"`
	OriginRunID  string `json:"origin_run_id,omitempty"`
	// LastProbe is the most recent probe attempt for this connection; it holds
	// no credential, only the public result the list shows.
	LastProbe *ProbeRecord `json:"last_probe,omitempty"`
	CreatedBy string       `json:"created_by"`
	CreatedAt time.Time    `json:"created_at"`
	UpdatedBy string       `json:"updated_by"`
	UpdatedAt time.Time    `json:"updated_at"`
}

// ProbeRecord is one probe's public outcome.
type ProbeRecord struct {
	At           time.Time `json:"at"`
	OK           bool      `json:"ok"`
	Fingerprint  string    `json:"fingerprint,omitempty"`
	Version      string    `json:"version,omitempty"`
	ErrorCode    string    `json:"error_code,omitempty"`
	ErrorMessage string    `json:"error_message,omitempty"`
}

// ledgerWriteMu serialises whole-row read-modify-write sequences. A probe
// result updates the same row as an operator edit, so they share one lock.
var ledgerWriteMu sync.Mutex

// RecordProbe replaces the row's last probe result. It never touches the
// credential and never bumps the revision: a probe is an observation, not an
// edit of the connection.
func RecordProbe(cases, id string, record ProbeRecord) (Entry, error) {
	if !validID(idPrefix, id) {
		return Entry{}, ErrInvalidID
	}
	ledgerWriteMu.Lock()
	defer ledgerWriteMu.Unlock()
	entry, err := Get(cases, id)
	if err != nil {
		return Entry{}, err
	}
	if record.At.IsZero() {
		record.At = time.Now()
	}
	entry.LastProbe = &record
	if err := write(cases, entry); err != nil {
		return Entry{}, err
	}
	return entry, nil
}

// NewID mints a ledger identity. The API mints it before sealing because the
// sealer binds the sealed block to the connection id.
func NewID() string { return store.NewID(idPrefix) }

func root(cases string) string { return filepath.Join(cases, caseDir, kindDir) }

func validID(prefix, id string) bool {
	return strings.HasPrefix(id, prefix+"_") && len(id) <= 80 && !strings.ContainsAny(id, "/\\:")
}

func path(cases, id string) (string, error) {
	if !validID(idPrefix, id) {
		return "", ErrInvalidID
	}
	return filepath.Join(root(cases), id+".json"), nil
}

// Create writes one new row starting at revision 1. The stored connection is
// rebuilt through the module so the revision cannot be set by a caller and an
// illegal combination can never reach the file.
// Origin is the provenance a landing path adds beside the connection's own
// source: the declaring run for an auto-landed fact, or the fact an operator
// prefilled a manual entry from.
type Origin struct {
	SourceRunID  string
	OriginFactID string
	OriginRunID  string
}

// Create writes one trusted row without extra provenance; operators and tests
// use it directly, landing paths use CreateWithOrigin.
func Create(cases, id string, connection ops.Connection, sealed []byte, by string) (Entry, error) {
	return CreateWithOrigin(cases, id, connection, sealed, by, Origin{})
}

func CreateWithOrigin(cases, id string, connection ops.Connection, sealed []byte, by string, origin Origin) (Entry, error) {
	ledgerWriteMu.Lock()
	defer ledgerWriteMu.Unlock()
	if strings.TrimSpace(by) == "" {
		return Entry{}, errors.New("新建连接必须记录是谁建的")
	}
	if len(sealed) == 0 {
		return Entry{}, errors.New("新建连接缺少封存凭据")
	}
	spec := connection.Spec()
	spec.Revision = 1
	stored, err := ops.NewConnection(spec)
	if err != nil {
		return Entry{}, err
	}
	file, err := path(cases, id)
	if err != nil {
		return Entry{}, err
	}
	if _, err := os.Stat(file); err == nil {
		return Entry{}, fmt.Errorf("连接 %s 已存在", id)
	} else if !os.IsNotExist(err) {
		return Entry{}, err
	}
	now := time.Now()
	entry := Entry{
		ID: id, Connection: stored, Sealed: sealed,
		SourceRunID: origin.SourceRunID, OriginFactID: origin.OriginFactID, OriginRunID: origin.OriginRunID,
		CreatedBy: by, CreatedAt: now, UpdatedBy: by, UpdatedAt: now,
	}
	if stored.AllowWrite() {
		entry.WriteSwitches = []WriteSwitch{{At: now, By: by, Enabled: true}}
	}
	if err := write(cases, entry); err != nil {
		return Entry{}, err
	}
	return entry, nil
}

// Get reads one row. A missing file answers ErrMissing; a row whose connection
// no longer validates or whose sealed block is absent fails to load instead of
// becoming a live connection.
func Get(cases, id string) (Entry, error) {
	file, err := path(cases, id)
	if err != nil {
		return Entry{}, err
	}
	raw, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return Entry{}, ErrMissing
	}
	if err != nil {
		return Entry{}, err
	}
	var entry Entry
	if err := json.Unmarshal(raw, &entry); err != nil {
		return Entry{}, fmt.Errorf("连接台账 %s 无法读取：%w", id, err)
	}
	if entry.ID != id {
		return Entry{}, fmt.Errorf("连接台账身份不匹配：%s", id)
	}
	if len(entry.Sealed) == 0 {
		return Entry{}, fmt.Errorf("连接台账 %s 缺少封存凭据", id)
	}
	return entry, nil
}

// List returns every row, oldest first. A corrupt row fails the whole read:
// silently skipping it would show a ledger that looks smaller than it is.
func List(cases string) ([]Entry, error) {
	files, err := os.ReadDir(root(cases))
	if os.IsNotExist(err) {
		return []Entry{}, nil
	}
	if err != nil {
		return nil, err
	}
	rows := make([]Entry, 0, len(files))
	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") || strings.HasPrefix(file.Name(), ".") {
			continue
		}
		id := strings.TrimSuffix(file.Name(), ".json")
		entry, err := Get(cases, id)
		if err != nil {
			return nil, err
		}
		rows = append(rows, entry)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].CreatedAt.Equal(rows[j].CreatedAt) {
			return rows[i].ID < rows[j].ID
		}
		return rows[i].CreatedAt.Before(rows[j].CreatedAt)
	})
	return rows, nil
}

// Update replaces one row under optimistic concurrency: expected must equal the
// stored revision, else the module's ErrConflict is returned and nothing is
// written. The source pointer is preserved (an operator edit does not rewrite
// where the connection came from), the revision advances by one and who saved
// it is recorded.
func Update(cases, id string, expected int64, connection ops.Connection, sealed []byte, by string) (Entry, error) {
	ledgerWriteMu.Lock()
	defer ledgerWriteMu.Unlock()
	if strings.TrimSpace(by) == "" {
		return Entry{}, errors.New("修改连接必须记录是谁改的")
	}
	if len(sealed) == 0 {
		return Entry{}, errors.New("修改连接缺少封存凭据")
	}
	current, err := Get(cases, id)
	if err != nil {
		return Entry{}, err
	}
	if err := ops.CheckRevision(current.Connection.Revision(), expected); err != nil {
		return Entry{}, err
	}
	spec := connection.Spec()
	spec.Source = current.Connection.Source()
	spec.Revision = current.Connection.Revision() + 1
	stored, err := ops.NewConnection(spec)
	if err != nil {
		return Entry{}, err
	}
	if current.Connection.AllowWrite() != stored.AllowWrite() {
		current.WriteSwitches = append(current.WriteSwitches, WriteSwitch{
			At: time.Now(), By: by, Enabled: stored.AllowWrite(),
		})
	}
	current.Connection = stored
	current.Sealed = sealed
	current.UpdatedBy = by
	current.UpdatedAt = time.Now()
	if err := write(cases, current); err != nil {
		return Entry{}, err
	}
	return current, nil
}

// Delete removes exactly one ledger file. It does not touch the target, the
// case directory or any other row.
func Delete(cases, id string) error {
	ledgerWriteMu.Lock()
	defer ledgerWriteMu.Unlock()
	if _, err := Get(cases, id); err != nil {
		return err
	}
	file, err := path(cases, id)
	if err != nil {
		return err
	}
	if err := os.Remove(file); err != nil {
		if os.IsNotExist(err) {
			return ErrMissing
		}
		return err
	}
	return nil
}

// write replaces one row atomically: a same-directory temp file with 0600, then
// rename over the target. A failed write leaves the previous row intact.
func write(cases string, entry Entry) error {
	dir := root(cases)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(entry, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(append(raw, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	target, err := path(cases, entry.ID)
	if err != nil {
		return err
	}
	return os.Rename(tmp, target)
}
