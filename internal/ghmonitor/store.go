package ghmonitor

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/c1ayooo/4zops/github"
)

// FindingsFileName is the append-only lead journal. It is instance-level:
// nothing here is a project fact or an evidence record.
const FindingsFileName = "findings.jsonl"

// Compaction bounds. They are variables so the rewrite can be exercised
// without writing fifty thousand lines in a test.
var (
	compactThreshold = 50000
	compactKeep      = 20000
)

// ErrFindingNotFound is returned by status/audit patches for an unknown id.
var ErrFindingNotFound = errors.New("线索不存在")

// FindingView is the console shape: the finding plus its workflow/audit
// patch. The original secret is included on purpose; it is copied by the
// operator, not rendered in the list by the console.
type FindingView struct {
	github.Finding
	AuditLevel   string `json:"audit_level"`
	AuditSummary string `json:"audit_summary"`
	AuditReport  string `json:"audit_report"`
}

type auditPatch struct {
	Level   string `json:"level"`
	Summary string `json:"summary"`
	Report  string `json:"report"`
}

type findingEntry struct {
	Finding github.Finding
	Audit   *auditPatch
}

// journalLine is one append. finding lines carry the full snapshot; status
// and audit lines are patches keyed by the finding id.
type journalLine struct {
	Type    string          `json:"type"`
	At      time.Time       `json:"at"`
	Finding *github.Finding `json:"finding,omitempty"`
	ID      string          `json:"id,omitempty"`
	Status  string          `json:"status,omitempty"`
	Level   string          `json:"level,omitempty"`
	Summary string          `json:"summary,omitempty"`
	Report  string          `json:"report,omitempty"`
}

// Filter is the console's lead-list query. State matches the current folded
// status; q is a case-insensitive substring over the readable fields.
type Filter struct {
	Category string
	State    string
	Query    string
	Q        string
	Limit    int
}

// Counts is the meta page's stats projection.
type Counts struct {
	Findings      int
	New           int
	Accepted      int
	FalsePositive int
}

func findingsPath(dataDir string) string {
	return filepath.Join(dataDir, GitHubDir, FindingsFileName)
}

func (s *Service) appendLine(line journalLine) error {
	s.storeMu.Lock()
	defer s.storeMu.Unlock()
	line.At = time.Now().UTC()
	data, err := json.Marshal(line)
	if err != nil {
		return fmt.Errorf("序列化线索记录失败：%w", err)
	}
	path := findingsPath(s.dataDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("创建线索目录失败：%w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("打开线索文件失败：%w", err)
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		_ = f.Close()
		return fmt.Errorf("写入线索文件失败：%w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("关闭线索文件失败：%w", err)
	}
	_ = os.Chmod(path, 0o600)
	return s.compactLocked()
}

// Record appends one finding. A repeated id keeps the earliest FirstSeen but
// otherwise becomes the newest observation, so an evicted seen key that comes
// back does not invent a new lead.
func (s *Service) Record(f github.Finding) error {
	now := time.Now().UTC()
	if f.FirstSeen.IsZero() {
		f.FirstSeen = now
	}
	if f.LastSeen.IsZero() {
		f.LastSeen = f.FirstSeen
	}
	if f.Status == "" {
		f.Status = github.StatusNew
	}
	copyFinding := f
	return s.appendLine(journalLine{Type: "finding", Finding: &copyFinding})
}

// SetStatus appends a workflow patch. Only statuses the console can set are
// accepted; "baseline" is written by the monitor and never through this API.
func (s *Service) SetStatus(id, status string) error {
	switch status {
	case github.StatusNew, github.StatusAccepted, github.StatusFalsePositive:
	default:
		return fmt.Errorf("不支持的线索状态 %q", status)
	}
	s.storeMu.Lock()
	defer s.storeMu.Unlock()
	entries, err := s.readFoldedLocked()
	if err != nil {
		return err
	}
	entry, ok := entries[id]
	if !ok {
		return ErrFindingNotFound
	}
	_ = entry
	return s.appendLineLocked(journalLine{Type: "status", ID: id, Status: status})
}

// SetAudit appends the audit verdict beside the finding id.
func (s *Service) SetAudit(id, level, summary, report string) error {
	s.storeMu.Lock()
	defer s.storeMu.Unlock()
	entries, err := s.readFoldedLocked()
	if err != nil {
		return err
	}
	if _, ok := entries[id]; !ok {
		return ErrFindingNotFound
	}
	return s.appendLineLocked(journalLine{Type: "audit", ID: id, Level: level, Summary: summary, Report: report})
}

// Find returns one folded lead by id.
func (s *Service) Find(id string) (FindingView, bool, error) {
	s.storeMu.Lock()
	defer s.storeMu.Unlock()
	entries, err := s.readFoldedLocked()
	if err != nil {
		return FindingView{}, false, err
	}
	entry, ok := entries[id]
	if !ok {
		return FindingView{}, false, nil
	}
	return toView(*entry), true, nil
}

// List folds the journal, applies the filters, sorts newest-first and caps
// the page. total is the filtered count before the limit, so the console can
// say how many leads it is not showing.
func (s *Service) List(filter Filter) ([]FindingView, int, error) {
	views, err := s.filtered(filter)
	if err != nil {
		return nil, 0, err
	}
	total := len(views)
	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	if len(views) > limit {
		views = views[:limit]
	}
	if views == nil {
		views = []FindingView{}
	}
	return views, total, nil
}

// Count is the simple filtered count used by meta stats and tests.
func (s *Service) Count(filter Filter) int {
	views, err := s.filtered(filter)
	if err != nil {
		return 0
	}
	return len(views)
}

// Counts folds the journal once and reports the meta page's four numbers.
func (s *Service) Counts() (Counts, error) {
	s.storeMu.Lock()
	defer s.storeMu.Unlock()
	entries, err := s.readFoldedLocked()
	if err != nil {
		return Counts{}, err
	}
	var out Counts
	out.Findings = len(entries)
	for _, entry := range entries {
		switch entry.Finding.Status {
		case github.StatusNew:
			out.New++
		case github.StatusAccepted:
			out.Accepted++
		case github.StatusFalsePositive:
			out.FalsePositive++
		}
	}
	return out, nil
}

func (s *Service) filtered(filter Filter) ([]FindingView, error) {
	s.storeMu.Lock()
	defer s.storeMu.Unlock()
	entries, err := s.readFoldedLocked()
	if err != nil {
		return nil, err
	}
	views := make([]FindingView, 0, len(entries))
	needle := strings.ToLower(strings.TrimSpace(filter.Q))
	for _, entry := range entries {
		v := toView(*entry)
		if filter.Category != "" && v.Category != filter.Category {
			continue
		}
		if filter.State != "" && v.Status != filter.State {
			continue
		}
		if filter.Query != "" && v.QueryID != filter.Query {
			continue
		}
		if needle != "" && !matchesNeedle(v, needle) {
			continue
		}
		views = append(views, v)
	}
	sort.Slice(views, func(i, j int) bool {
		if views[i].FirstSeen.Equal(views[j].FirstSeen) {
			return views[i].ID < views[j].ID
		}
		return views[i].FirstSeen.After(views[j].FirstSeen)
	})
	return views, nil
}

func matchesNeedle(v FindingView, needle string) bool {
	return containsFold(v.ID, needle) || containsFold(v.QueryID, needle) ||
		containsFold(v.RuleID, needle) || containsFold(v.RuleName, needle) ||
		containsFold(v.Category, needle) || containsFold(v.Severity, needle) ||
		containsFold(v.Repo, needle) || containsFold(v.Path, needle) ||
		containsFold(v.Ref, needle) || containsFold(v.SHA, needle) ||
		containsFold(v.URL, needle) || containsFold(v.Secret, needle) ||
		containsFold(v.Context, needle) || containsFold(v.Status, needle)
}

func containsFold(value, needle string) bool {
	return strings.Contains(strings.ToLower(value), needle)
}

func toView(entry findingEntry) FindingView {
	view := FindingView{Finding: entry.Finding}
	if entry.Audit != nil {
		view.AuditLevel = entry.Audit.Level
		view.AuditSummary = entry.Audit.Summary
		view.AuditReport = entry.Audit.Report
	}
	return view
}

// readFoldedLocked folds finding/status/audit lines by id. Unparseable lines
// are skipped rather than stopping every read: the journal may have been
// interrupted mid-write, and the rest is still usable evidence.
func (s *Service) readFoldedLocked() (map[string]*findingEntry, error) {
	data, err := os.ReadFile(findingsPath(s.dataDir))
	if errors.Is(err, os.ErrNotExist) {
		return map[string]*findingEntry{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取线索文件失败：%w", err)
	}
	return foldJournal(data), nil
}

func foldJournal(data []byte) map[string]*findingEntry {
	entries := map[string]*findingEntry{}
	for _, raw := range bytes.Split(data, []byte{'\n'}) {
		line := bytes.TrimSpace(raw)
		if len(line) == 0 {
			continue
		}
		var row journalLine
		if err := json.Unmarshal(line, &row); err != nil {
			continue
		}
		switch row.Type {
		case "finding":
			if row.Finding == nil || row.Finding.ID == "" {
				continue
			}
			entry, ok := entries[row.Finding.ID]
			if !ok {
				entry = &findingEntry{}
				entries[row.Finding.ID] = entry
			} else if !row.Finding.FirstSeen.IsZero() && entry.Finding.FirstSeen.Before(row.Finding.FirstSeen) {
				// Keep the earliest observation: a later sighting is a
				// confirmation, not a new lead.
				row.Finding.FirstSeen = entry.Finding.FirstSeen
			}
			entry.Finding = *row.Finding
			if row.Level != "" {
				entry.Audit = &auditPatch{Level: row.Level, Summary: row.Summary, Report: row.Report}
			}
		case "status":
			entry, ok := entries[row.ID]
			if !ok {
				continue
			}
			entry.Finding.Status = row.Status
		case "audit":
			entry, ok := entries[row.ID]
			if !ok {
				continue
			}
			entry.Audit = &auditPatch{Level: row.Level, Summary: row.Summary, Report: row.Report}
		}
	}
	return entries
}

// appendLineLocked is appendLine without the lock, for callers that already
// validated the target under storeMu.
func (s *Service) appendLineLocked(line journalLine) error {
	line.At = time.Now().UTC()
	data, err := json.Marshal(line)
	if err != nil {
		return fmt.Errorf("序列化线索记录失败：%w", err)
	}
	path := findingsPath(s.dataDir)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("打开线索文件失败：%w", err)
	}
	if _, err := f.Write(append(data, '\n')); err != nil {
		_ = f.Close()
		return fmt.Errorf("写入线索文件失败：%w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("关闭线索文件失败：%w", err)
	}
	_ = os.Chmod(path, 0o600)
	return s.compactLocked()
}

// compactLocked rewrites an oversized journal as the latest folded snapshot.
// Any bytes appended by another process after the snapshot are copied over
// verbatim before the rename, so an external writer is not silently dropped.
func (s *Service) compactLocked() error {
	path := findingsPath(s.dataDir)
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("读取线索文件失败：%w", err)
	}
	lines := 0
	for _, raw := range bytes.Split(data, []byte{'\n'}) {
		if len(bytes.TrimSpace(raw)) > 0 {
			lines++
		}
	}
	if lines < compactThreshold {
		return nil
	}
	entries := foldJournal(data)
	ordered := make([]findingEntry, 0, len(entries))
	for _, entry := range entries {
		ordered = append(ordered, *entry)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Finding.FirstSeen.Equal(ordered[j].Finding.FirstSeen) {
			return ordered[i].Finding.ID < ordered[j].Finding.ID
		}
		return ordered[i].Finding.FirstSeen.After(ordered[j].Finding.FirstSeen)
	})
	if len(ordered) > compactKeep {
		ordered = ordered[:compactKeep]
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".findings-compact-*")
	if err != nil {
		return fmt.Errorf("创建线索压缩临时文件失败：%w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("设置线索压缩文件权限失败：%w", err)
	}
	for _, entry := range ordered {
		line := journalLine{Type: "finding", Finding: &entry.Finding, At: time.Now().UTC()}
		if entry.Audit != nil {
			line.Level, line.Summary, line.Report = entry.Audit.Level, entry.Audit.Summary, entry.Audit.Report
		}
		raw, err := json.Marshal(line)
		if err != nil {
			_ = tmp.Close()
			return fmt.Errorf("序列化压缩线索失败：%w", err)
		}
		if _, err := tmp.Write(append(raw, '\n')); err != nil {
			_ = tmp.Close()
			return fmt.Errorf("写入压缩线索失败：%w", err)
		}
	}
	if len(data) > 0 {
		if f, err := os.Open(path); err == nil {
			if _, err := f.Seek(int64(len(data)), io.SeekStart); err == nil {
				_, _ = io.Copy(tmp, f)
			}
			_ = f.Close()
		}
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭压缩线索失败：%w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("替换压缩线索失败：%w", err)
	}
	return nil
}
