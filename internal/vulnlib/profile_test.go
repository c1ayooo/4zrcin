package vulnlib

import (
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// The write-up, the rationale and the claim versions live in the library file:
// the library outlives the project, so these are the only copies left to read
// after a delete, and a restart must not lose them.
func TestWriteUpSurvivesTheLibraryFile(t *testing.T) {
	dir := t.TempDir()
	lib, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	in := Entry{
		ProjectID: "p_1", SourceID: "f_1", Title: "越权读订单", Severity: model.SeverityHigh,
		SeverityNote: "高：可读全部订单", ClaimVersion: 3,
		Profile: &model.VulnDetails{Impact: "读出全部订单", Assets: []string{"api.example"},
			Steps: []model.VulnStep{{Title: "一步", Evidence: []string{"e_1"}}}},
		Review: &Review{Verdict: "pass", CreatedAt: time.Now(), ClaimVersion: 2},
	}
	if _, err := lib.Upsert(in); err != nil {
		t.Fatal(err)
	}
	// Upsert flushes on every write; a fresh handle reads what is on disk.
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	rows := again.List("p_1", "", 10)
	if len(rows) != 1 {
		t.Fatalf("entries after reload = %d, want 1", len(rows))
	}
	got := rows[0]
	if got.SeverityNote != in.SeverityNote || got.ClaimVersion != 3 || got.Profile == nil || got.Profile.Impact != "读出全部订单" ||
		len(got.Profile.Steps) != 1 || got.Profile.Steps[0].Evidence[0] != "e_1" {
		t.Fatalf("the write-up did not survive the file round trip: %+v", got)
	}
	if got.Review == nil || got.Review.ClaimVersion != 2 {
		t.Fatalf("the review lost the version it proved: %+v", got.Review)
	}
}
