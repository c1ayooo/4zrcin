package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/board"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/report"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// listReportsBody 拉一次报告列表并解析成行。
func listReportsBody(t *testing.T, s *Server) []reportListRow {
	t.Helper()
	rec := httptest.NewRecorder()
	s.listReports(rec, httptest.NewRequest(http.MethodGet, "/api/reports", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Reports []reportListRow `json:"reports"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Reports
}

func writeFindingsFile(t *testing.T, root, id string, findings []report.Finding) {
	t.Helper()
	b, err := json.Marshal(findings)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, report.Dir, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "findings.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// 过期明细：stale 报告列出断言版本已变的结论（报告版本 vs 账本当前版本），
// 版本未变的不列；ready 报告不带字段。
func TestListReportsCarriesChangedFacts(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	intent, err := st.CreateIntent(model.Intent{Title: "过期明细"})
	if err != nil {
		t.Fatal(err)
	}
	changed, err := st.AddFact(model.Fact{IntentID: intent.ID, Kind: "vuln", Title: "版本变了的事实"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateFact(changed.ID, func(f *model.Fact) { f.Summary = "重新声明的摘要" }); err != nil {
		t.Fatal(err)
	}
	same, err := st.AddFact(model.Fact{IntentID: intent.ID, Kind: "vuln", Title: "版本未变的事实"})
	if err != nil {
		t.Fatal(err)
	}
	changedRow, ok := st.FactByID(changed.ID)
	if !ok {
		t.Fatal("fixture fact missing")
	}
	changedV := changedRow.ClaimVersion
	if changedV < 2 {
		t.Fatalf("fixture needs a bumped assertion, got v%d", changedV)
	}

	// 账本指纹已经是「变更后」的：报告带着旧 digest，于是 stale。
	writeReportDir(t, root, "rep_stale", report.Meta{Status: report.StatusReady, SourceDigest: "old-digest"}, map[string]string{
		"index.md": "# 报告\n",
	})
	writeFindingsFile(t, root, "rep_stale", []report.Finding{
		{Fact: changed.ID, FactClaimVersion: 1, Title: "版本变了的事实"},
		{Fact: same.ID, FactClaimVersion: same.ClaimVersion, Title: "版本未变的事实"},
	})
	reports := listReportsBody(t, &Server{CaseRoot: root, Store: st})
	byID := map[string]reportListRow{}
	for _, row := range reports {
		byID[row.ID] = row
	}
	stale := byID["rep_stale"]
	if stale.Status != report.StatusStale {
		t.Fatalf("fixture: rep_stale should be stale, got %s", stale.Status)
	}
	if len(stale.ChangedFacts) != 1 {
		t.Fatalf("changed_facts = %+v, want only the changed one", stale.ChangedFacts)
	}
	got := stale.ChangedFacts[0]
	if got.Fact != changed.ID || got.ReportVersion != 1 || got.LedgerVersion != changedV || got.Title != "版本变了的事实" {
		t.Fatalf("changed fact = %+v", got)
	}
	if got.Removed {
		t.Fatalf("a fact still in the ledger is not removed: %+v", got)
	}
	if stale.ChangedFactsTruncated {
		t.Fatal("nothing is truncated under the limit")
	}
}

// ready 报告不带 changed_facts 字段（省略而非空数组）。
func TestListReportsOmitsChangedFactsWhenReady(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	digest := board.ContentDigest(board.Build(st, 20))
	writeReportDir(t, root, "rep_ready", report.Meta{Status: report.StatusReady, SourceDigest: digest}, map[string]string{
		"index.md": "# 报告\n",
	})
	writeFindingsFile(t, root, "rep_ready", []report.Finding{
		{Fact: "f_gone", FactClaimVersion: 9},
	})
	rec := httptest.NewRecorder()
	s := &Server{CaseRoot: root, Store: st}
	s.listReports(rec, httptest.NewRequest(http.MethodGet, "/api/reports", nil))
	if !strings.Contains(rec.Body.String(), `"has_replay"`) {
		t.Log(rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "changed_facts") {
		t.Fatalf("ready report must omit changed_facts: %s", rec.Body.String())
	}
}

// 超过 20 条截断并带标记，不再无限拉长响应。
func TestListReportsTruncatesChangedFacts(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	intent, err := st.CreateIntent(model.Intent{Title: "截断"})
	if err != nil {
		t.Fatal(err)
	}
	var findings []report.Finding
	for i := 0; i < 25; i++ {
		f, err := st.AddFact(model.Fact{IntentID: intent.ID, Kind: "vuln", Title: "事实"})
		if err != nil {
			t.Fatal(err)
		}
		findings = append(findings, report.Finding{Fact: f.ID, FactClaimVersion: f.ClaimVersion + 5})
	}
	writeReportDir(t, root, "rep_big", report.Meta{Status: report.StatusReady, SourceDigest: "old-digest"}, map[string]string{
		"index.md": "# 报告\n",
	})
	writeFindingsFile(t, root, "rep_big", findings)

	reports := listReportsBody(t, &Server{CaseRoot: root, Store: st})
	for _, row := range reports {
		if row.ID != "rep_big" {
			continue
		}
		if len(row.ChangedFacts) != 20 || !row.ChangedFactsTruncated {
			t.Fatalf("changed = %d truncated = %v, want 20/true", len(row.ChangedFacts), row.ChangedFactsTruncated)
		}
		return
	}
	t.Fatal("rep_big missing from the list")
}

// 账本里已不存在的事实：ledger_version 省略（0 不是合法的断言版本，不用它
// 占位），以 removed:true 说话；悬停文案据此写「账本中已不存在」。
func TestListReportsMarksRemovedFacts(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	writeReportDir(t, root, "rep_gone", report.Meta{Status: report.StatusReady, SourceDigest: "old-digest"}, map[string]string{
		"index.md": "# 报告\n",
	})
	writeFindingsFile(t, root, "rep_gone", []report.Finding{
		{Fact: "f_missing", FactClaimVersion: 3},
	})

	reports := listReportsBody(t, &Server{CaseRoot: root, Store: st})
	for _, row := range reports {
		if row.ID != "rep_gone" {
			continue
		}
		if len(row.ChangedFacts) != 1 {
			t.Fatalf("changed_facts = %+v", row.ChangedFacts)
		}
		got := row.ChangedFacts[0]
		if !got.Removed || got.LedgerVersion != 0 {
			t.Fatalf("removed fact = %+v (ledger_version must be omitted, removed must be set)", got)
		}
		raw, _ := json.Marshal(got)
		if strings.Contains(string(raw), "ledger_version") {
			t.Fatalf("ledger_version must be omitted for a removed fact: %s", raw)
		}
		return
	}
	t.Fatal("rep_gone missing from the list")
}
