package opsledger

// Structured, append-only audit for database operations. It lives next to the
// connection ledger under .ops, so the main ledger and its version are
// untouched. Query text and affected rows are fields, not prose: the operator
// interface reads and reruns a record without parsing an action summary.
//
// The files contain no credentials. Query text may contain data the operator
// chose to read or write; that is the point of the record.

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/c1ayooo/4zrcin/internal/store"
)

const (
	queryHistoryFile = "query-history.jsonl"
	queryIDPrefix    = "oq"
	defaultHistory   = 50
	maxHistory       = 200
)

// ErrInvalidQueryID reports an id this store could never have written.
var ErrInvalidQueryID = errors.New("无效的查询记录 id")

// QueryRecord is one query attempt, successful or not. ReadOnly is the
// driver's classification; Affected is meaningful only for a write and is
// kept as 0 for a read or a refusal. ErrorCode is the receipt code, so a
// refused write is distinguishable from a syntax error.
type QueryRecord struct {
	ID           string    `json:"id"`
	ConnectionID string    `json:"connection_id"`
	At           time.Time `json:"at"`
	By           string    `json:"by"`
	NodeID       string    `json:"node_id,omitempty"`
	Statement    string    `json:"statement"`
	ReadOnly     bool      `json:"read_only"`
	Affected     int64     `json:"affected"`
	ErrorCode    string    `json:"error_code,omitempty"`
	ErrorMessage string    `json:"error_message,omitempty"`
	RerunOf      string    `json:"rerun_of,omitempty"`
}

// WriteSwitch is one allow-write toggle. Enabling and disabling are both
// recorded in the connection row, so the switch and its audit line are one
// atomic write.
type WriteSwitch struct {
	At      time.Time `json:"at"`
	By      string    `json:"by"`
	Enabled bool      `json:"enabled"`
}

var historyMu sync.Mutex

func historyPath(cases, name string) string {
	return filepath.Join(cases, caseDir, name)
}

func validConnectionID(id string) bool { return validID(idPrefix, id) }

func validQueryID(id string) bool { return validID(queryIDPrefix, id) }

// AppendQuery adds one record. The caller mints the id and fills At/By; this
// store rejects an id or connection it could never have written and refuses to
// pretend a partial write succeeded.
func AppendQuery(cases string, record QueryRecord) error {
	if !validConnectionID(record.ConnectionID) {
		return ErrInvalidID
	}
	if !validQueryID(record.ID) {
		return ErrInvalidQueryID
	}
	if strings.TrimSpace(record.By) == "" {
		return errors.New("查询记录必须记录是谁发起的")
	}
	if strings.TrimSpace(record.Statement) == "" {
		return errors.New("查询记录必须有语句原文")
	}
	if record.At.IsZero() {
		record.At = time.Now()
	}
	return appendHistory(cases, queryHistoryFile, record)
}

func appendHistory(cases, name string, value any) error {
	line, err := json.Marshal(value)
	if err != nil {
		return err
	}
	line = append(line, '\n')

	historyMu.Lock()
	defer historyMu.Unlock()
	dir := filepath.Join(cases, caseDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file := filepath.Join(dir, name)
	f, err := os.OpenFile(file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(line); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// Queries returns one connection's history, newest first. A missing file is an
// empty history; a corrupt line fails the read instead of being skipped.
func Queries(cases, connectionID string, limit int) ([]QueryRecord, error) {
	if !validConnectionID(connectionID) {
		return nil, ErrInvalidID
	}
	if limit <= 0 {
		limit = defaultHistory
	}
	if limit > maxHistory {
		limit = maxHistory
	}
	records, err := readRecords[QueryRecord](cases, queryHistoryFile)
	if err != nil {
		return nil, err
	}
	return latestFor(records, limit, func(record QueryRecord) bool {
		return record.ConnectionID == connectionID
	}), nil
}

// FindQuery returns one record scoped to its connection. The query id alone is
// not enough: a rerun must not cross connections.
func FindQuery(cases, connectionID, queryID string) (QueryRecord, error) {
	if !validConnectionID(connectionID) {
		return QueryRecord{}, ErrInvalidID
	}
	if !validQueryID(queryID) {
		return QueryRecord{}, ErrInvalidQueryID
	}
	records, err := readRecords[QueryRecord](cases, queryHistoryFile)
	if err != nil {
		return QueryRecord{}, err
	}
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].ID == queryID && records[i].ConnectionID == connectionID {
			return records[i], nil
		}
	}
	return QueryRecord{}, ErrInvalidQueryID
}

func latestFor[T any](records []T, limit int, match func(T) bool) []T {
	out := make([]T, 0, limit)
	for i := len(records) - 1; i >= 0 && len(out) < limit; i-- {
		if match(records[i]) {
			out = append(out, records[i])
		}
	}
	return out
}

func readRecords[T any](cases, name string) ([]T, error) {
	historyMu.Lock()
	defer historyMu.Unlock()
	file := historyPath(cases, name)
	f, err := os.Open(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 512*1024)
	var records []T
	line := 0
	for scanner.Scan() {
		line++
		var record T
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			return nil, fmt.Errorf("%s 第 %d 行无法解析：%w", file, line, err)
		}
		records = append(records, record)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return records, nil
}

// NewQueryID mints a history identity. The API calls it before appending so a
// rerun can name the record it repeats.
func NewQueryID() string { return store.NewID(queryIDPrefix) }
