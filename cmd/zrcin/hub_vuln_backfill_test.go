package main

import (
	"path/filepath"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/project"
	"github.com/c1ayooo/4zrcin/internal/store"
	"github.com/c1ayooo/4zrcin/internal/vulnlib"
)

// 库条目与核验记录都要带断言版本：补写（或任何重声明）升版本后，界面据此
// 判断「这条核验记录证明的还是不是当前断言」——项目删除后没有账本可问，
// 版本必须随条目一起活（与 Severity/Review 同一条 D105 理由）。
func TestRecordVulnCarriesClaimVersionIntoTheLibrary(t *testing.T) {
	lib, err := vulnlib.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	p := &project.Project{
		Manifest: project.Manifest{ID: "p_1", Name: "proj"},
		CaseDir:  t.TempDir(),
		Store:    st,
	}
	h := &hub{vulns: lib}
	f, err := st.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "越权读订单"})
	if err != nil {
		t.Fatal(err)
	}
	// 一条绑定 v1 的核验记录；随后事实升到 v2（模拟补写落账）。
	if _, err := st.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", Notes: "旧复核"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateFact(f.ID, func(m *model.Fact) { m.Summary = "补写后的新摘要" }); err != nil {
		t.Fatal(err)
	}
	current, _ := st.FactByID(f.ID)
	if current.ClaimVersion != f.ClaimVersion+1 {
		t.Fatalf("fixture claim version = %d, want %d", current.ClaimVersion, f.ClaimVersion+1)
	}
	uris := evidenceURIsOf(st, current)
	h.recordVuln(p, nil, current, uris)

	entries := lib.List(p.Manifest.ID, "", 10)
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	e := entries[0]
	if e.ClaimVersion != current.ClaimVersion {
		t.Fatalf("entry claim_version = %d, want %d", e.ClaimVersion, current.ClaimVersion)
	}
	if e.Review == nil {
		t.Fatal("the review record did not reach the library")
	}
	if e.Review.ClaimVersion != f.ClaimVersion {
		t.Fatalf("review claim_version = %d, want the version it proved (%d)", e.Review.ClaimVersion, f.ClaimVersion)
	}
	// 界面据此判断：版本不一致 = 记录证明的是旧断言。
	if e.Review.ClaimVersion == e.ClaimVersion {
		t.Fatal("a stale review must be distinguishable from the current assertion")
	}
}

func evidenceURIsOf(st *store.Store, f model.Fact) []string {
	out := make([]string, 0, len(f.EvidenceIDs))
	for _, id := range f.EvidenceIDs {
		if e, ok := st.EvidenceByID(id); ok {
			out = append(out, e.URI)
		}
	}
	return out
}
