package ledger

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// The vuln profile is a content channel the executor fills on site: a declared
// profile must land on the fact whole, an omitted one must not erase the
// recorded write-up, and a shape-invalid one must be dropped with a warning
// instead of storing something the read side cannot render. These tests pin
// the three round-trip states plus the two structural rejections.

func ingestProfile(t *testing.T, body string, want int) (store.DB, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	g := &Ingestor{Store: st, MaxEvidence: 5}
	caseRoot := t.TempDir()
	work := filepath.Join(caseRoot, "in_x")
	// The handoff cites raw/resp.txt and the profile's steps cite the same path:
	// write the file so the citation resolves, and create the run row so the
	// ingestor can record its warnings on it.
	if err := os.MkdirAll(filepath.Join(work, "raw"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "raw", "resp.txt"), []byte("HTTP/1.1 200 OK\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: "in_x", Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(work, HandoffDir, HandoffFile), body)
	if n := g.OnFinish(run.ID, "in_x", caseRoot, work, time.Now().Add(-time.Minute)); n != want {
		t.Fatalf("declared = %d, want %d", n, want)
	}
	return st.Snapshot(), st
}

// vulnOf returns the single declared vuln row. The harness note listing the
// run's output files is a derived row the ingestor adds by itself and is not
// what these tests read.
func vulnOf(db store.DB, t *testing.T) model.Fact {
	t.Helper()
	for _, f := range db.Facts {
		if f.Kind == "vuln" {
			return f
		}
	}
	t.Fatal("no vuln fact in the snapshot")
	return model.Fact{}
}

func TestDeclaredProfileLandsOnTheFact(t *testing.T) {
	db, _ := ingestProfile(t,
		`{"kind":"vuln","declaration_id":"obs-1","title":"越权读订单","summary":"普通用户可读全部订单","severity":"high","severity_note":"可枚举他人订单，属越权","evidence":["raw/resp.txt"],"profile":{"vuln_type":"越权（IDOR）","cwe":"CWE-639","assets":["api.example.com"],"urls":["https://api.example.com/v1/orders"],"impact":"任意用户可枚举全部订单数据","steps":[{"title":"普通用户读他人订单","context":"使用乙账号登录","request":"GET /v1/orders/1001","result":"200 返回甲的订单","evidence":["raw/resp.txt"]}],"harms":["可读任意订单，已实测 3 条"],"fixes":["对象级鉴权校验归属"]}}`+"\n", 1)
	f := vulnOf(db, t)
	if f.SeverityNote != "可枚举他人订单，属越权" {
		t.Fatalf("severity_note = %q", f.SeverityNote)
	}
	p := f.Profile
	if p == nil {
		t.Fatal("the declared profile was dropped")
	}
	if p.VulnType != "越权（IDOR）" || p.CWE != "CWE-639" || len(p.Assets) != 1 || p.Impact == "" || len(p.Steps) != 1 || len(p.Harms) != 1 || len(p.Fixes) != 1 {
		t.Fatalf("profile mangled: %+v", p)
	}
	if p.Steps[0].Title != "普通用户读他人订单" || p.Steps[0].Request != "GET /v1/orders/1001" {
		t.Fatalf("step mangled: %+v", p.Steps[0])
	}
}

// updateStateLedger opens a store with one run row and re-declares the same
// observation identity through ApplyDeclaration — the path a live watcher and
// a settlement share. One ingest settles only the last line of a repeated
// identity, so the three update states (bring / omit / bring-invalid) are
// pinned against this entry point directly.
func updateStateLedger(t *testing.T) (*store.Store, string) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	run, err := st.AddRun(model.Run{IntentID: "in_x", Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	return st, run.ID
}

// A later line that omits profile/severity_note keeps the recorded values: the
// same observation re-declared to correct its summary must not silently erase
// the write-up the executor already wrote (the same rule Severity follows).
func TestProfileOmissionKeepsTheRecordedValues(t *testing.T) {
	st, runID := updateStateLedger(t)
	with := DeclaredFact{
		DeclarationID: "obs-1", Offset: 0,
		Location: ".zrcin/facts.jsonl#bytes=0-10",
		Kind:     "vuln", Title: "越权读订单", Summary: "第一次",
		Confidence: "observed", Proof: "dynamic",
		Severity: model.SeverityHigh, SeverityNote: "依据甲",
		Profile: &model.VulnDetails{VulnType: "越权", Impact: "一行影响", Steps: []model.VulnStep{{Title: "步骤标题"}}},
	}
	first, err := ApplyDeclaration(st, "in_x", runID, with, nil)
	if err != nil {
		t.Fatal(err)
	}
	correction := DeclaredFact{
		DeclarationID: "obs-1", Offset: 10,
		Location: ".zrcin/facts.jsonl#bytes=10-20",
		Kind:     "vuln", Title: "越权读订单", Summary: "更正后的摘要",
		Confidence: "observed", Proof: "dynamic",
	}
	second, err := ApplyDeclaration(st, "in_x", runID, correction, nil)
	if err != nil {
		t.Fatal(err)
	}
	if second.FactID != first.FactID {
		t.Fatalf("the correction created a second row: %+v", second)
	}
	f, _ := st.FactByID(first.FactID)
	if f.Summary != "更正后的摘要" {
		t.Fatalf("the correction did not land: %q", f.Summary)
	}
	if f.SeverityNote != "依据甲" {
		t.Fatalf("omitted severity_note cleared the recorded one: %q", f.SeverityNote)
	}
	if f.Profile == nil || f.Profile.VulnType != "越权" || f.Profile.Impact != "一行影响" {
		t.Fatalf("omitted profile cleared the recorded one: %+v", f.Profile)
	}
}

// A later line that brings a shape-valid profile updates the recorded one —
// the documented way to complete a write-up after more evidence lands — and
// because the profile is part of the assertion, the update starts a new claim
// version. A severity_note correction alone does not: it is bookkeeping.
func TestProfileUpdateReplacesTheRecordedOne(t *testing.T) {
	st, runID := updateStateLedger(t)
	initial := DeclaredFact{
		DeclarationID: "obs-1", Offset: 0,
		Location: ".zrcin/facts.jsonl#bytes=0-10",
		Kind:     "vuln", Title: "越权读订单", Summary: "第一次",
		Confidence: "observed", Proof: "dynamic",
		Profile: &model.VulnDetails{VulnType: "越权", Steps: []model.VulnStep{{Title: "初版步骤"}}},
	}
	first, err := ApplyDeclaration(st, "in_x", runID, initial, nil)
	if err != nil {
		t.Fatal(err)
	}
	complete := DeclaredFact{
		DeclarationID: "obs-1", Offset: 10,
		Location: ".zrcin/facts.jsonl#bytes=10-20",
		Kind:     "vuln", Title: "越权读订单", Summary: "第一次",
		Confidence: "observed", Proof: "dynamic",
		Severity: model.SeverityHigh, SeverityNote: "重新定级依据",
		Profile: &model.VulnDetails{VulnType: "越权（IDOR）", Impact: "终局危害", Steps: []model.VulnStep{{Title: "完整步骤"}}},
	}
	second, err := ApplyDeclaration(st, "in_x", runID, complete, nil)
	if err != nil {
		t.Fatal(err)
	}
	if second.FactID != first.FactID {
		t.Fatalf("the update created a second row: %+v", second)
	}
	f, _ := st.FactByID(first.FactID)
	if f.Profile == nil || f.Profile.VulnType != "越权（IDOR）" || f.Profile.Impact != "终局危害" {
		t.Fatalf("the updated profile did not land: %+v", f.Profile)
	}
	if f.SeverityNote != "重新定级依据" {
		t.Fatalf("the updated severity_note did not land: %q", f.SeverityNote)
	}
	if f.ClaimVersion != 2 {
		t.Fatalf("a profile update left the claim at v%d; the write-up is part of the assertion", f.ClaimVersion)
	}

	// A line that changes only the note is bookkeeping: the row updates (and
	// reports the change so readers re-read it), but the assertion is the same,
	// so the claim version stays and any review of v2 keeps standing.
	note := complete
	note.SeverityNote = "改口的一句话"
	third, err := ApplyDeclaration(st, "in_x", runID, note, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !third.Changed {
		t.Fatal("a severity_note correction did not reach the row")
	}
	f2, _ := st.FactByID(first.FactID)
	if f2.ClaimVersion != 2 || f2.SeverityNote != "改口的一句话" {
		t.Fatalf("note correction moved the claim or lost the text: v%d %q", f2.ClaimVersion, f2.SeverityNote)
	}
}

// Shape validity is structural only: a step without a title cannot be rendered
// as a step, so the profile is dropped (with a warning naming the reason) and
// the fact itself stays. No content judgment, no keyword check.
func TestProfileWithUntitledStepIsDroppedAndTheFactStays(t *testing.T) {
	db, st := ingestProfile(t,
		`{"kind":"vuln","declaration_id":"obs-1","title":"越权读订单","summary":"普通用户可读全部订单","profile":{"vuln_type":"越权","steps":[{"request":"GET /x"}]}}`+"\n", 1)
	if vulnOf(db, t).Profile != nil {
		t.Fatal("an untitled step was stored")
	}
	if !sawWarning(st, "剖面已忽略") {
		t.Fatal("no warning names the dropped profile")
	}
}

// A step whose evidence citation does not resolve to this fact's own evidence
// is a dangling reference: the profile is dropped, not stored with a citation
// a reader cannot follow.
func TestProfileWithUnresolvableStepEvidenceIsDropped(t *testing.T) {
	db, st := ingestProfile(t,
		`{"kind":"vuln","declaration_id":"obs-1","title":"越权读订单","summary":"普通用户可读全部订单","evidence":["raw/resp.txt"],"profile":{"vuln_type":"越权","steps":[{"title":"步骤标题","evidence":["raw/not-declared.txt"]}]}}`+"\n", 1)
	if vulnOf(db, t).Profile != nil {
		t.Fatal("a dangling evidence citation was stored")
	}
	if !sawWarning(st, "剖面已忽略") {
		t.Fatal("no warning names the dropped profile")
	}
}

// A shape-invalid later line keeps the recorded write-up: "brought but invalid"
// is an update that did not happen, not a blanking. One ingest settles only the
// last line of a repeated identity, so the keep-on-invalid update is pinned
// against ApplyDeclaration directly.
func TestInvalidProfileUpdateKeepsTheRecordedOne(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	run, err := st.AddRun(model.Run{IntentID: "in_x", Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	line := func(p *model.VulnDetails) DeclaredFact {
		return DeclaredFact{
			DeclarationID: "obs-1", Offset: 0,
			Location: ".zrcin/facts.jsonl#bytes=0-10",
			Kind:     "vuln", Title: "越权读订单", Summary: "第一次",
			Confidence: "observed", Proof: "dynamic",
			Profile: p,
		}
	}
	good := line(&model.VulnDetails{VulnType: "越权", Steps: []model.VulnStep{{Title: "好步骤"}}})
	first, err := ApplyDeclaration(st, "in_x", run.ID, good, nil)
	if err != nil {
		t.Fatal(err)
	}
	bad := line(&model.VulnDetails{VulnType: "越权", Steps: []model.VulnStep{{Request: "没有标题"}}})
	second, err := ApplyDeclaration(st, "in_x", run.ID, bad, nil)
	if err != nil {
		t.Fatal(err)
	}
	f, ok := st.FactByID(second.FactID)
	if !ok || second.FactID != first.FactID {
		t.Fatalf("the invalid update created a second row: %+v ok=%v", second, ok)
	}
	if f.Profile == nil || f.Profile.VulnType != "越权" || len(f.Profile.Steps) != 1 || f.Profile.Steps[0].Title != "好步骤" {
		t.Fatalf("the invalid later line erased the recorded write-up: %+v", f.Profile)
	}
}

// 展示槽位超长的声明不丢任何内容：事实、剖面原样入账，逐槽位告警点名槽位、
// 字数与上限。与「形状非法丢剖面」的先例不同——形状非法的值读侧用不了，而
// 超长只是格式超标、值完全可用，丢掉它等于让一次笔误抹掉一条已验证结论的
// 写全剖面；账本照录原文，列表截断是展示层（Vulns.tsx）的事。
func TestOverlongSlotsLandAsIsWithPerSlotWarning(t *testing.T) {
	over := func(limit int) string { return strings.Repeat("测", limit+1) }
	body := `{"kind":"vuln","declaration_id":"obs-1","title":"` + over(model.WritingLimitTitle) +
		`","summary":"` + over(model.WritingLimitSummary) + `","severity":"high","severity_note":"` + over(model.WritingLimitSeverityNote) +
		`","evidence":["raw/resp.txt"],"profile":{"impact":"` + over(model.WritingLimitImpact) +
		`","steps":[{"title":"` + over(model.WritingLimitStepTitle) + `","context":"` + over(model.WritingLimitStepContext) +
		`","request":"GET /x","result":"200","evidence":["raw/resp.txt"]}],"harms":["` + over(model.WritingLimitHarm) +
		`"],"fixes":["` + over(model.WritingLimitFix) + `"]}}` + "\n"
	db, st := ingestProfile(t, body, 1)
	f := vulnOf(db, t)
	if f.Title != over(model.WritingLimitTitle) {
		t.Fatalf("an overlong title was rewritten at the door: %q", f.Title)
	}
	if f.Summary == "" || f.SeverityNote == "" {
		t.Fatalf("an overlong summary/severity_note was dropped: %+v", f)
	}
	if f.Profile == nil || f.Profile.Impact == "" || len(f.Profile.Steps) != 1 || f.Profile.Steps[0].Title == "" || len(f.Profile.Harms) != 1 || len(f.Profile.Fixes) != 1 {
		t.Fatalf("an overlong profile was dropped: %+v", f.Profile)
	}
	if !sawWarning(st, "展示槽位超长") ||
		!sawWarning(st, fmt.Sprintf("title %d 字（上限 %d）", model.WritingLimitTitle+1, model.WritingLimitTitle)) ||
		!sawWarning(st, fmt.Sprintf("profile.steps[0].title %d 字（上限 %d）", model.WritingLimitStepTitle+1, model.WritingLimitStepTitle)) {
		t.Fatal("no warning names the over-limit slots with their counts")
	}
}

func sawWarning(st *store.Store, fragment string) bool {
	for _, run := range st.Snapshot().Runs {
		for _, w := range run.Warnings {
			if strings.Contains(w, fragment) {
				return true
			}
		}
	}
	return false
}
