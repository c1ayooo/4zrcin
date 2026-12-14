package store

import (
	"path/filepath"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// A scan job row is the project's own record of what it asked the Hub to run:
// it is created before the submission goes out (status submitting), then
// updated from the Hub's answer. The operator's page reads only this
// project's ledger, so the rows themselves are the scoping.

func submittingJob(target string) model.ScanJob {
	return model.ScanJob{RequestID: "scq_abc1234", Target: target, Mode: "quick",
		Status: model.ScanJobStatusSubmitting}
}

func TestScanJobsRecordSubmissionThenAnswerAndSurviveRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	s := openLedger(t, path)

	created, err := s.CreateScanJob(submittingJob("127.0.0.1:8000"))
	if err != nil {
		t.Fatal(err)
	}
	if created.Status != model.ScanJobStatusSubmitting || created.ScanID != "" || created.SubmittedAt.IsZero() {
		t.Fatalf("created row = %+v", created)
	}

	// The Hub accepted: the row carries the Hub's id from then on.
	accepted, err := s.UpdateScanJob(created.ID, func(j *model.ScanJob) {
		j.ScanID = "hub-scan-1"
		j.Status = model.ScanJobStatusQueued
	})
	if err != nil {
		t.Fatal(err)
	}
	if accepted.ScanID != "hub-scan-1" || accepted.Status != model.ScanJobStatusQueued {
		t.Fatalf("accepted row = %+v", accepted)
	}

	// The archive cursor advances on pulls; the identity fields do not move.
	if _, err := s.UpdateScanJob(created.ID, func(j *model.ScanJob) {
		j.Status = model.ScanJobStatusRunning
		j.Progress = "fingerprint 3/10"
		j.ArtifactCursor = "c42"
	}); err != nil {
		t.Fatal(err)
	}

	reopened := openLedger(t, path)
	row, ok := reopened.GetScanJob(created.ID)
	if !ok || row.ScanID != "hub-scan-1" || row.Status != model.ScanJobStatusRunning || row.Progress != "fingerprint 3/10" || row.ArtifactCursor != "c42" {
		t.Fatalf("row after restart = %+v ok=%v", row, ok)
	}
	rows := reopened.ListScanJobs()
	if len(rows) != 1 || rows[0].ID != created.ID || rows[0].RequestID != "scq_abc1234" {
		t.Fatalf("list = %+v", rows)
	}
}

// A rejected submission stays in the ledger with the Hub's reason: an operator
// who submitted against a Hub without scan nodes must be able to read why,
// including after a restart.
func TestScanJobsRecordRejectionWithReason(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	s := openLedger(t, path)

	created, err := s.CreateScanJob(submittingJob("127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	row, err := s.UpdateScanJob(created.ID, func(j *model.ScanJob) {
		j.Status = model.ScanJobStatusRejected
		j.RejectionCode = "FAILED_PRECONDITION"
		j.Error = "no scan execution nodes connected; connect a cyber-scan agent with --server-url"
	})
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != model.ScanJobStatusRejected || row.Error == "" || row.RejectionCode == "" {
		t.Fatalf("rejected row = %+v", row)
	}
	if _, err := s.UpdateScanJob(created.ID, func(j *model.ScanJob) { j.Status = model.ScanJobStatusRunning }); err == nil {
		t.Fatal("a rejected row moved to running")
	}
	reopened := openLedger(t, path)
	gone, _ := reopened.GetScanJob(created.ID)
	if gone.Error != row.Error {
		t.Fatalf("rejection reason lost over restart: %+v", gone)
	}
}

// The shape is the contract: a created row is a submission not yet answered;
// every hub-backed status names a scan that exists. Rows that fail the shape
// or jump between unrelated states are refused, so the ledger cannot hold a
// "running" row without a scan.
func TestScanJobsRefuseImpossibleRows(t *testing.T) {
	s := openLedger(t, filepath.Join(t.TempDir(), "ledger.sqlite"))

	if _, err := s.CreateScanJob(model.ScanJob{RequestID: "x", Target: "", Mode: "quick", Status: model.ScanJobStatusSubmitting}); err == nil {
		t.Fatal("an empty target was accepted")
	}
	if _, err := s.CreateScanJob(model.ScanJob{RequestID: "", Target: "1.2.3.4", Mode: "quick", Status: model.ScanJobStatusSubmitting}); err == nil {
		t.Fatal("a row without an idempotency key was accepted")
	}
	if _, err := s.CreateScanJob(func() model.ScanJob {
		j := submittingJob("1.2.3.4")
		j.Status = model.ScanJobStatusRunning
		return j
	}()); err == nil {
		t.Fatal("a row was created in a hub state that does not exist yet")
	}

	created, err := s.CreateScanJob(submittingJob("1.2.3.4"))
	if err != nil {
		t.Fatal(err)
	}
	// submitting → queued requires the Hub's scan id; without it the row would
	// claim a job nobody can look up or cancel.
	if _, err := s.UpdateScanJob(created.ID, func(j *model.ScanJob) { j.Status = model.ScanJobStatusQueued }); err == nil {
		t.Fatal("queued accepted without a scan id")
	}
	// Identity is fixed at creation: the request id is the idempotency key the
	// Hub saw, and a different target would be a different job.
	if _, err := s.UpdateScanJob(created.ID, func(j *model.ScanJob) { j.Target = "5.6.7.8" }); err == nil {
		t.Fatal("target moved after creation")
	}
	// terminal → running jumps are refused; same-state and state-adjacent
	// moves (a completed row whose cursor advances) still work.
	done, err := s.UpdateScanJob(created.ID, func(j *model.ScanJob) {
		j.ScanID = "hub-2"
		j.Status = model.ScanJobStatusCompleted
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateScanJob(done.ID, func(j *model.ScanJob) { j.Status = model.ScanJobStatusRunning }); err == nil {
		t.Fatal("a completed scan moved back to running")
	}
	if _, err := s.UpdateScanJob(done.ID, func(j *model.ScanJob) { j.ArtifactCursor = "c9" }); err != nil {
		t.Fatalf("cursor update on a completed row: %v", err)
	}
	if row, _ := s.GetScanJob(done.ID); row.Status != model.ScanJobStatusCompleted {
		t.Fatalf("row = %+v", row)
	}
	if _, err := s.UpdateScanJob("sc_missing", func(j *model.ScanJob) { j.Status = model.ScanJobStatusFailed }); err == nil {
		t.Fatal("an unknown id updated silently")
	}
}
