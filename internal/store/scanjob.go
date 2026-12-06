package store

// The scan-job ledger (upstream-backlog 11). A row is project-scoped control
// state in the same class as the webshell ledger: the Hub does not know
// projects, so this row is the only place "which project asked for this scan"
// lives. It never wakes the commander (flushNoRev) and never enters the
// content digest.
//
// The row is written before the submission goes out and again from the Hub's
// answer, so a crash between the two leaves a submitting row that honestly
// says "the answer never came back" instead of a fake queued state.

import (
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// ErrScanJobMissing reports an id that names no row; the API layer maps it.
var ErrScanJobMissing = errors.New("扫描作业不存在")

// scanJobIdentity is fixed at creation: the request id is the idempotency key
// the Hub already saw, and a different target/mode/options is a different job.
func scanJobIdentity(j model.ScanJob) string {
	return j.RequestID + "\x00" + j.Target + "\x00" + j.Mode + "\x00" + scanJobOptionsKey(j)
}

func scanJobOptionsKey(j model.ScanJob) string {
	key := "sniper=" + boolKey(j.Sniper)
	if j.Verify != nil {
		key += ";verify=" + boolKey(*j.Verify)
	}
	return key
}

func boolKey(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// validateScanJob checks one row the way every write path sees it. The shape
// is the contract: a created row is a submission not yet answered (no Hub id,
// no failure text), a rejected row carries the Hub's reason, and every
// hub-backed status names a scan that exists — a "running" row without a scan
// id would be exactly the fake live state the operator page must never show.
func validateScanJob(j model.ScanJob) error {
	if strings.TrimSpace(j.RequestID) == "" {
		return errors.New("扫描作业缺少幂等键 request_id")
	}
	if strings.TrimSpace(j.Target) == "" {
		return errors.New("扫描作业缺少目标")
	}
	if strings.TrimSpace(j.Mode) == "" {
		return errors.New("扫描作业缺少模式")
	}
	if !model.IsScanJobStatus(j.Status) {
		return errors.New("扫描作业状态只能是 submitting/rejected/queued/running/completed/failed/canceled（收到 " + j.Status + "）")
	}
	switch j.Status {
	case model.ScanJobStatusSubmitting:
		if j.ScanID != "" {
			return errors.New("提交中的作业还不能有 Hub 侧 scan_id")
		}
	case model.ScanJobStatusRejected:
		if j.ScanID != "" {
			return errors.New("被拒绝的作业不可能已有 Hub 侧 scan_id")
		}
		if strings.TrimSpace(j.Error) == "" || strings.TrimSpace(j.RejectionCode) == "" {
			return errors.New("被拒绝的作业必须带 Hub 的拒绝码与原因")
		}
	default:
		if strings.TrimSpace(j.ScanID) == "" {
			return errors.New(j.Status + " 的作业缺少 Hub 侧 scan_id")
		}
	}
	return nil
}

// scanJobTransitions is the state machine the ledger accepts. Hub answers move
// a row forward; terminal rows stay put except for the archive cursor. A
// rejected row is over: its answer came back and was recorded.
var scanJobTransitions = map[string]map[string]bool{
	// The accept path lands on whatever the Hub's answer says: an idempotent
	// replay of an old submission can come back already completed or canceled.
	model.ScanJobStatusSubmitting: {
		model.ScanJobStatusQueued:     true,
		model.ScanJobStatusRunning:    true,
		model.ScanJobStatusCompleted:  true,
		model.ScanJobStatusFailed:     true,
		model.ScanJobStatusCanceled:   true,
		model.ScanJobStatusRejected:   true, // refused
		model.ScanJobStatusSubmitting: true,
	},
	model.ScanJobStatusQueued: {
		model.ScanJobStatusQueued:    true,
		model.ScanJobStatusRunning:   true,
		model.ScanJobStatusCompleted: true,
		model.ScanJobStatusFailed:    true,
		model.ScanJobStatusCanceled:  true,
	},
	model.ScanJobStatusRunning: {
		model.ScanJobStatusRunning:   true,
		model.ScanJobStatusCompleted: true,
		model.ScanJobStatusFailed:    true,
		model.ScanJobStatusCanceled:  true,
	},
	model.ScanJobStatusCompleted: {model.ScanJobStatusCompleted: true},
	model.ScanJobStatusFailed:    {model.ScanJobStatusFailed: true},
	model.ScanJobStatusCanceled:  {model.ScanJobStatusCanceled: true},
	model.ScanJobStatusRejected:  {model.ScanJobStatusRejected: true},
}

// CreateScanJob adds the pre-submission row: status submitting, no Hub id.
func (s *Store) CreateScanJob(job model.ScanJob) (model.ScanJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	job.Status = strings.TrimSpace(job.Status)
	if job.Status != model.ScanJobStatusSubmitting {
		return model.ScanJob{}, errors.New("扫描作业必须以 submitting 落账，再等 Hub 的回答")
	}
	if err := validateScanJob(job); err != nil {
		return model.ScanJob{}, err
	}
	now := time.Now()
	job.ID = s.uniqueIDLocked("sc")
	job.SubmittedAt, job.UpdatedAt = now, now
	s.db.ScanJobs = append(s.db.ScanJobs, job)
	if err := s.flushNoRev("scan_job"); err != nil {
		return model.ScanJob{}, err
	}
	return job, nil
}

// UpdateScanJob records the Hub's answer (or the archive cursor). The identity
// fields and the state machine are checked before anything commits; an invalid
// answer restores the row.
func (s *Store) UpdateScanJob(id string, fn func(*model.ScanJob)) (model.ScanJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.ScanJobs {
		if s.db.ScanJobs[i].ID != id {
			continue
		}
		before := s.db.ScanJobs[i]
		fn(&s.db.ScanJobs[i])
		after := s.db.ScanJobs[i]
		after.UpdatedAt = time.Now()
		if scanJobIdentity(after) != scanJobIdentity(before) {
			s.db.ScanJobs[i] = before
			return model.ScanJob{}, errors.New("扫描作业的身份字段（request_id/target/mode/options）不可改")
		}
		if !scanJobTransitions[before.Status][after.Status] {
			s.db.ScanJobs[i] = before
			return model.ScanJob{}, errors.New("扫描作业不能从 " + before.Status + " 转到 " + after.Status)
		}
		if err := validateScanJob(after); err != nil {
			s.db.ScanJobs[i] = before
			return model.ScanJob{}, err
		}
		s.db.ScanJobs[i] = after
		if err := s.flushNoRev("scan_job"); err != nil {
			s.db.ScanJobs[i] = before
			return model.ScanJob{}, err
		}
		return after, nil
	}
	return model.ScanJob{}, ErrScanJobMissing
}

// ListScanJobs returns every row in submission order, so a refresh does not
// reshuffle the list the operator is reading.
func (s *Store) ListScanJobs() []model.ScanJob {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.ScanJob, len(s.db.ScanJobs))
	copy(out, s.db.ScanJobs)
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].SubmittedAt.Equal(out[j].SubmittedAt) {
			return out[i].SubmittedAt.Before(out[j].SubmittedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// GetScanJob resolves one row by id.
func (s *Store) GetScanJob(id string) (model.ScanJob, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, job := range s.db.ScanJobs {
		if job.ID == id {
			return job, true
		}
	}
	return model.ScanJob{}, false
}
