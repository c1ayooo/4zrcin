package model

import "time"

// ScanJob is the project's own record of one scan it asked the Hub to run
// (upstream-backlog 11): which project, which target, what it asked for, and
// what the Hub answered. The Hub does not know projects — this row is the
// scoping, and the Hub's scan id on the row is what later reads and cancels
// are addressed by.
//
// Status mirrors the Hub's answer, plus two states the Hub does not have:
// submitting (the record exists, the wire answer has not come back) and
// rejected (the Hub refused the submission; Error carries its reason
// verbatim). The Hub's queued/running/completed/failed/canceled keep their
// names.
type ScanJob struct {
	ID        string `json:"id"`
	RequestID string `json:"request_id"`
	// ScanID is the Hub's id, empty until the Hub accepted the submission.
	ScanID   string `json:"scan_id,omitempty"`
	Target   string `json:"target"`
	Mode     string `json:"mode"`
	Verify   *bool  `json:"verify,omitempty"`
	Sniper   bool   `json:"sniper,omitempty"`
	Status   string `json:"status"`
	Progress string `json:"progress,omitempty"`
	// Error is the Hub's rejection or failure text, verbatim.
	Error string `json:"error,omitempty"`
	// RejectionCode is the Hub's rejection code for a rejected submission.
	RejectionCode string `json:"rejection_code,omitempty"`
	// ArtifactCursor is the Hub artifact archive position this job's raw
	// artifacts were last pulled from; pulls resume from it.
	ArtifactCursor string    `json:"artifact_cursor,omitempty"`
	SubmittedAt    time.Time `json:"submitted_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// The status set. submitting/rejected are 4zrcin's own; the rest are the
// Hub's cyber.scan.ScanStatus values.
const (
	ScanJobStatusSubmitting = "submitting"
	ScanJobStatusRejected   = "rejected"
	ScanJobStatusQueued     = "queued"
	ScanJobStatusRunning    = "running"
	ScanJobStatusCompleted  = "completed"
	ScanJobStatusFailed     = "failed"
	ScanJobStatusCanceled   = "canceled"
)

func IsScanJobStatus(s string) bool {
	switch s {
	case ScanJobStatusSubmitting, ScanJobStatusRejected, ScanJobStatusQueued,
		ScanJobStatusRunning, ScanJobStatusCompleted, ScanJobStatusFailed, ScanJobStatusCanceled:
		return true
	}
	return false
}

// ScanJobLive reports whether the job may still change on the Hub: the live
// statuses are what the operator's page refreshes on.
func ScanJobLive(s string) bool {
	switch s {
	case ScanJobStatusSubmitting, ScanJobStatusQueued, ScanJobStatusRunning:
		return true
	}
	return false
}
