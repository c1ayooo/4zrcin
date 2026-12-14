package ghmonitor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zops/github"
)

func storeFixture(t *testing.T) *Service {
	t.Helper()
	s, err := New(t.TempDir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestFindingsFoldStatusAuditAndFilters(t *testing.T) {
	s := storeFixture(t)
	older := time.Now().UTC().Add(-2 * time.Hour)
	newer := time.Now().UTC().Add(-time.Hour)
	first := github.Finding{
		ID: "aaa", QueryID: "q1", Kind: github.KindCode, Category: github.CategoryCredential,
		RuleID: "rule-1", RuleName: "GitHub Token", Severity: "high", Repo: "org/one",
		Path: "config.yml", SHA: "deadbeef", Secret: "ghp_secret", Context: "token = ghp_secret",
		Line: 3, FirstSeen: older, LastSeen: older, Status: github.StatusNew,
	}
	second := github.Finding{
		ID: "bbb", QueryID: "q2", Kind: github.KindUsers, Category: github.CategoryAsset,
		RuleName: "user", Severity: "low", Repo: "org/two", Path: "", FirstSeen: newer,
		LastSeen: newer, Status: github.StatusNew,
	}
	if err := s.Record(first); err != nil {
		t.Fatal(err)
	}
	if err := s.Record(second); err != nil {
		t.Fatal(err)
	}
	if err := s.Record(first); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStatus("aaa", github.StatusAccepted); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAudit("aaa", "safe", "未发现反制特征", "/data/github/audit/report"); err != nil {
		t.Fatal(err)
	}

	views, total, err := s.List(Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(views) != 2 {
		t.Fatalf("total=%d len=%d, want 2/2", total, len(views))
	}
	if views[0].ID != "bbb" {
		t.Fatalf("newest first: got %s", views[0].ID)
	}
	aaa := views[1]
	if aaa.Status != github.StatusAccepted || aaa.AuditLevel != "safe" || aaa.AuditSummary == "" || aaa.AuditReport == "" {
		t.Fatalf("folded patches missing: %+v", aaa)
	}
	if !aaa.FirstSeen.Equal(older) {
		t.Fatalf("repeat sighting changed FirstSeen: %s", aaa.FirstSeen)
	}

	checks := []struct {
		name      string
		in        Filter
		wantTotal int
		wantLen   int
	}{
		{"state", Filter{State: github.StatusAccepted}, 1, 1},
		{"category", Filter{Category: github.CategoryAsset}, 1, 1},
		{"query", Filter{Query: "q1"}, 1, 1},
		{"q repo", Filter{Q: "org/two"}, 1, 1},
		{"q secret", Filter{Q: "ghp_secret"}, 1, 1},
		{"limit", Filter{Limit: 1}, 2, 1},
	}
	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			got, total, err := s.List(tc.in)
			if err != nil {
				t.Fatal(err)
			}
			if total != tc.wantTotal || len(got) != tc.wantLen {
				t.Fatalf("got total=%d len=%d, want %d/%d", total, len(got), tc.wantTotal, tc.wantLen)
			}
		})
	}

	if err := s.SetStatus("missing", github.StatusNew); !errors.Is(err, ErrFindingNotFound) {
		t.Fatalf("unknown id error = %v", err)
	}
	counts, err := s.Counts()
	if err != nil {
		t.Fatal(err)
	}
	if counts.Findings != 2 || counts.Accepted != 1 || counts.New != 1 {
		t.Fatalf("unexpected counts: %+v", counts)
	}
}

func TestFindingsCompactionKeepsLatest(t *testing.T) {
	oldThreshold, oldKeep := compactThreshold, compactKeep
	compactThreshold, compactKeep = 3, 1
	defer func() { compactThreshold, compactKeep = oldThreshold, oldKeep }()

	s := storeFixture(t)
	base := time.Now().UTC().Add(-3 * time.Hour)
	for i := 0; i < 3; i++ {
		f := github.Finding{
			ID: strings.Repeat("a", i+1), QueryID: "q1", Category: github.CategoryKeyword,
			Status: github.StatusNew, FirstSeen: base.Add(time.Duration(i) * time.Hour),
		}
		if err := s.Record(f); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(filepath.Join(s.dataDir, GitHubDir, FindingsFileName))
	if err != nil {
		t.Fatal(err)
	}
	if lines := len(strings.Split(strings.TrimSpace(string(data)), "\n")); lines != 1 {
		t.Fatalf("compacted lines = %d, want 1", lines)
	}
	views, total, err := s.List(Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || views[0].ID != "aaa" {
		t.Fatalf("compaction kept the wrong row: total=%d %+v", total, views)
	}
}
