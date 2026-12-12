package ledger

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// The declared grade is the first hop of the severity chain: a writer's
// `severity` line must land on the stored fact unchanged, because every later
// projection (library entry, report snapshot) copies from the fact.
func ingestSeverity(t *testing.T, body string, want int) []model.Fact {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	g := &Ingestor{Store: st, MaxEvidence: 5}
	caseRoot := t.TempDir()
	work := filepath.Join(caseRoot, "in_x")
	writeFile(t, filepath.Join(work, HandoffDir, HandoffFile), body)
	if n := g.OnFinish("run_1", "in_x", caseRoot, work, time.Now().Add(-time.Minute)); n != want {
		t.Fatalf("declared = %d, want %d", n, want)
	}
	return st.ListFacts("in_x", 0)
}

func TestDeclaredCriticalSeverityLandsOnTheFact(t *testing.T) {
	facts := ingestSeverity(t,
		`{"kind":"vuln","title":"越权读订单","severity":"critical","summary":"普通用户可读全部订单"}`+"\n", 1)
	if len(facts) != 1 {
		t.Fatalf("facts = %d, want 1", len(facts))
	}
	if got := facts[0].Severity; got != model.SeverityCritical {
		t.Fatalf("fact severity = %q, want %q", got, model.SeverityCritical)
	}
}

// An unrecognised grade must lose the grade, not the conclusion: a typo in
// `severity` cannot delete a finding that the evidence supports.
func TestUnknownSeverityKeepsTheFactAndDropsOnlyTheGrade(t *testing.T) {
	facts := ingestSeverity(t,
		`{"kind":"vuln","title":"A","severity":"info"}`+"\n"+
			`{"kind":"vuln","title":"B","severity":"unknown"}`+"\n", 2)
	if len(facts) != 2 {
		t.Fatalf("facts = %d, want 2", len(facts))
	}
	for _, f := range facts {
		if f.Severity != "" {
			t.Fatalf("fact %s kept an illegal grade %q", f.ID, f.Severity)
		}
	}
}

// A vuln declared without a grade or a profile is the shape a hurried writer
// leaves behind, and it is also the shape that reads worst in the library: the
// detail page can only fall back to raw evidence. The fact is kept (the test did
// happen) and the gap is named per field, so the next round can fill it without
// the platform guessing a grade or inventing a profile.
func TestVulnWithoutGradeOrProfileIsKeptAndNamed(t *testing.T) {
	caseRoot := t.TempDir()
	workDir := filepath.Join(caseRoot, "in_1")
	writeFile(t, filepath.Join(workDir, HandoffDir, HandoffFile),
		`{"kind":"vuln","title":"官网 services.php lang 参数路径穿越","summary":"可穿越读任意文件。"}`+"\n")
	st, run := newWarningLedger(t)
	g := &Ingestor{Store: st}
	if n := g.OnFinish(run.ID, "in_1", caseRoot, workDir, time.Now().Add(-time.Hour)); n != 1 {
		t.Fatalf("declared = %d, want the fact kept", n)
	}
	if facts := st.ListFacts("in_1", 0); len(facts) != 1 {
		t.Fatalf("facts = %d, want the finding kept", len(facts))
	}
	got, ok := st.GetRun(run.ID)
	if !ok {
		t.Fatal("run missing")
	}
	joined := strings.Join(got.Warnings, "\n")
	for _, want := range []string{"是 vuln 但缺", "severity", "profile", "补写"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("warning missing %q:\n%s", want, joined)
		}
	}
}

// The same declaration written to the skeleton stays quiet: the warning is about
// the missing write-up, not about vuln declarations in general.
func TestCompleteVulnDeclarationHasNoMissingWriteupWarning(t *testing.T) {
	caseRoot := t.TempDir()
	workDir := filepath.Join(caseRoot, "in_1")
	writeFile(t, filepath.Join(workDir, HandoffDir, HandoffFile),
		`{"kind":"vuln","title":"官网 services.php lang 参数路径穿越","severity":"high","severity_note":"匿名可读任意文件",`+
			`"summary":"可穿越读任意文件。","profile":{"vuln_type":"路径穿越","assets":["http://x/services.php"],"impact":"匿名读任意文件",`+
			`"steps":[{"title":"读 /etc/passwd","request":"GET /services.php?lang=../....//etc/passwd","result":"返回 passwd 原文"}]}}`+"\n")
	st, run := newWarningLedger(t)
	g := &Ingestor{Store: st}
	if n := g.OnFinish(run.ID, "in_1", caseRoot, workDir, time.Now().Add(-time.Hour)); n != 1 {
		t.Fatalf("declared = %d, want 1", n)
	}
	got, ok := st.GetRun(run.ID)
	if !ok {
		t.Fatal("run missing")
	}
	if joined := strings.Join(got.Warnings, "\n"); strings.Contains(joined, "是 vuln 但缺") {
		t.Fatalf("a complete vuln declaration must not be warned about:\n%s", joined)
	}
}
