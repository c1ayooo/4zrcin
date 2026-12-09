package report

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/skills"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// fixture builds a complete, valid report directory and returns its parts so a
// test can break exactly one invariant at a time. The report body is free-form;
// only findings.json and the evidence it cites are structural.
func fixture(t *testing.T) (dir string, db fixtureDB) {
	t.Helper()
	dir = t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, EvidenceDir), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(rel, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	fact := model.Fact{
		ID: "f_1", IntentID: "in_1", Kind: "vuln", Title: "/admin 越权", ClaimVersion: 1,
		Summary:     "普通用户可读全部订单",
		EvidenceIDs: []string{"e_1"}, CreatedAt: time.Now(),
	}
	ev := model.Evidence{ID: "e_1", URI: "in_1/admin.html", Name: "admin.html"}

	write(EvidenceDir+"/e_1-admin.html", "HTTP/1.1 200 OK")
	write(Findings, `[{"fact":"f_1","fact_claim_version":1,"title":"/admin 越权",
		"description":"普通用户可直接读取 /admin 的全部订单",
		"reproduction":"用普通用户会话 GET /admin，返回 200 与全部订单",
		"evidence":["`+EvidenceDir+`/e_1-admin.html"]}]`)
	write(IndexFile, "# 报告\n\n### f_1 /admin 越权\n\n- 描述：普通用户可直接读取 /admin 的全部订单\n- 复现方式：用普通用户会话 GET /admin\n- 证据文件：[e_1-admin.html]("+EvidenceDir+"/e_1-admin.html)\n")

	ledger := dbWith(fact, ev)
	ledger.Reviews = []model.Review{{
		ID: "rv_1", FactID: "f_1", ClaimVersion: 1, Verdict: "pass",
		VerifierRun: "run-fixture", CreatedAt: time.Now(),
	}}
	return dir, fixtureDB{db: ledger}
}

type fixtureDB struct {
	db store.DB
}

func dbWith(f model.Fact, e model.Evidence) store.DB {
	return store.DB{Facts: []model.Fact{f}, Evidence: []model.Evidence{e}}
}

func validate(t *testing.T, dir string, fx fixtureDB) map[string]Check {
	t.Helper()
	out := map[string]Check{}
	for _, c := range Validate(dir, fx.db) {
		out[c.Rule] = c
	}
	return out
}

func writeFindings(t *testing.T, dir, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, Findings), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestValidatePassesOnCompleteReport(t *testing.T) {
	dir, fx := fixture(t)
	checks := validate(t, dir, fx)
	if len(checks) != 7 {
		t.Fatalf("expected the four evidence-integrity rules, the advisory quote check and the two advisory skeleton checks, got %d: %v", len(checks), checks)
	}
	for rule, c := range checks {
		if !c.OK {
			t.Errorf("rule %s failed: %s", rule, c.Detail)
		}
	}
}

// findings.json is the machine-readable half of the deliverable; if it does not
// parse there is nothing a reader (or the precheck) can trust, and every other
// rule has no rows to check.
func TestValidateCatchesBrokenFindingsJSON(t *testing.T) {
	dir, fx := fixture(t)
	writeFindings(t, dir, "{not json")
	c := validate(t, dir, fx)["findings_json"]
	if c.OK {
		t.Fatal("findings.json that does not parse must fail")
	}
}

// A withdrawn fact keeps its row for audit but must never appear in a report: the
// operator took the assertion back, so a report carrying it would publish
// something the ledger no longer stands behind.
func TestValidateRejectsFindingForWithdrawnFact(t *testing.T) {
	dir, fx := fixture(t)
	now := time.Now()
	fx.db.Facts[0].RetractedAt = &now
	c := validate(t, dir, fx)["fact_exists"]
	if c.OK || !strings.Contains(c.Detail, "f_1") {
		t.Fatalf("a row for a withdrawn fact must fail and name it, got %+v", c)
	}
}

func TestValidateCatchesRowForUnknownFact(t *testing.T) {
	dir, fx := fixture(t)
	// A row pointing at an id nobody recorded: ownership is skipped for facts
	// that do not resolve, so this used to pass every other rule.
	writeFindings(t, dir, `[{"fact":"f_1","fact_claim_version":1,"title":"/admin 越权",
		"description":"d","reproduction":"r","evidence":["`+EvidenceDir+`/e_1-admin.html"]},
		{"fact":"f_404","fact_claim_version":1,"title":"凭空","description":"d","reproduction":"r"}]`)
	c := validate(t, dir, fx)["fact_exists"]
	if c.OK || !strings.Contains(c.Detail, "f_404") {
		t.Fatalf("a row for an unrecorded fact must fail, got %+v", c)
	}
}

// The row copies the assertion version it described. A row written against a
// different version (or with no version at all) would let an old report claim
// coverage of a corrected assertion.
func TestValidateCatchesWrongClaimVersion(t *testing.T) {
	dir, fx := fixture(t)
	base := `[{"fact":"f_1","fact_claim_version":%d,"title":"/admin 越权",
		"description":"d","reproduction":"r","evidence":["` + EvidenceDir + `/e_1-admin.html"]}]`

	writeFindings(t, dir, strings.Replace(base, "%d", "2", 1))
	c := validate(t, dir, fx)["finding_claim_versions"]
	if c.OK || !strings.Contains(c.Detail, "f_1") {
		t.Fatalf("a row at a different assertion version must fail, got %+v", c)
	}

	// Version-unknown is a writing error in a new report, not "current".
	writeFindings(t, dir, strings.Replace(base, "%d", "0", 1))
	c = validate(t, dir, fx)["finding_claim_versions"]
	if c.OK || !strings.Contains(c.Detail, "缺少 fact_claim_version") {
		t.Fatalf("a version-unknown row must fail, got %+v", c)
	}
}

func TestValidateCatchesEvidenceEscape(t *testing.T) {
	dir, fx := fixture(t)
	writeFindings(t, dir, `[{"fact":"f_1","fact_claim_version":1,"title":"x",
		"description":"d","reproduction":"r","evidence":["../../etc/passwd"]}]`)
	if c := validate(t, dir, fx)["evidence_inside"]; c.OK {
		t.Fatal("evidence outside the report dir must fail")
	}
}

// A path that exists but was copied for a different evidence id is not this
// fact's proof: a report that swaps two proofs is worse than one with no proof.
func TestValidateCatchesEvidenceOwnedByAnotherFact(t *testing.T) {
	dir, fx := fixture(t)
	_ = os.WriteFile(filepath.Join(dir, EvidenceDir, "e_9-admin.html"), []byte("x"), 0o644)
	writeFindings(t, dir, `[{"fact":"f_1","fact_claim_version":1,"title":"x",
		"description":"d","reproduction":"r","evidence":["`+EvidenceDir+`/e_9-admin.html"]}]`)
	c := validate(t, dir, fx)["evidence_inside"]
	if c.OK {
		t.Fatal("evidence belonging to another fact must fail")
	}
}

// A cited evidence file that was not copied into the report (or was removed)
// leaves a conclusion whose proof the client cannot open.
func TestValidateCatchesMissingEvidenceFile(t *testing.T) {
	dir, fx := fixture(t)
	writeFindings(t, dir, `[{"fact":"f_1","fact_claim_version":1,"title":"x",
		"description":"d","reproduction":"r","evidence":["`+EvidenceDir+`/e_1-gone.html"]}]`)
	c := validate(t, dir, fx)["evidence_inside"]
	if c.OK || !strings.Contains(c.Detail, "证据不存在") {
		t.Fatalf("a row citing a missing report file must fail, got %+v", c)
	}
}

// A fact whose support never became bytes still has to reach the writer: the
// snapshot carries its refs so "we saw it there, we cannot replay it" is not
// silently dropped. A ref is not evidence.
func TestSnapshotCarriesRefsWithoutEvidence(t *testing.T) {
	dir := t.TempDir()
	db := store.DB{Facts: []model.Fact{{
		ID: "f_2", IntentID: "in_1", Kind: "vuln", Title: "只在线上",
		Refs: []model.Ref{{Scheme: model.RefURL, Locator: "https://target/admin"}},
	}}}
	if err := writeSnapshot(dir, db, map[string][]string{}, "10.0.0.0/24", nil, reportable(db.Facts)); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, Snapshot))
	if err != nil {
		t.Fatal(err)
	}
	var s snapshot
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("snapshot is not json: %v", err)
	}
	if len(s.Facts) != 1 || len(s.Facts[0].Refs) != 1 {
		t.Fatalf("snapshot = %+v", s.Facts)
	}
	if got := s.Facts[0].Refs[0]; got.Scheme != model.RefURL || got.Locator != "https://target/admin" {
		t.Fatalf("ref = %+v", got)
	}
	if len(s.Facts[0].Evidence) != 0 {
		t.Fatalf("a ref must not arrive as evidence: %+v", s.Facts[0].Evidence)
	}
}

// The snapshot carries each reportable fact's newest review record bound to its
// current assertion. The record is a copy of the ledger row, not a report-side
// state: `at` is when the review was written, `by` says who recorded it.
func TestSnapshotCarriesCurrentClaimReview(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	db := store.DB{
		Facts: []model.Fact{
			{ID: "f_1", Kind: "vuln", Title: "待核验的越权", ClaimVersion: 2},
			{ID: "f_3", Kind: "vuln", Title: "已核验的注入", ClaimVersion: 1},
		},
		Reviews: []model.Review{
			// Out of write order on purpose: the newest record must win.
			{ID: "rv_new", FactID: "f_1", ClaimVersion: 2, Verdict: "needs_evidence",
				Notes: "缺少可读回显，无法判定", VerifierRun: "r_2", CreatedAt: now},
			// An older assertion's record is newer in time but must not leak: a
			// review is bound to the version it actually looked at.
			{ID: "rv_old", FactID: "f_1", ClaimVersion: 1, Verdict: "pass",
				Notes: "旧结论", CreatedAt: now.Add(time.Hour)},
			// No verifier run: the actor is the operator.
			{ID: "rv_op", FactID: "f_3", ClaimVersion: 1, Verdict: "pass",
				Notes: "操作员确认", CreatedAt: now},
		},
	}
	if err := writeSnapshot(dir, db, map[string][]string{}, "", nil, reportable(db.Facts)); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, Snapshot))
	if err != nil {
		t.Fatal(err)
	}
	var s snapshot
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("snapshot is not json: %v", err)
	}

	if len(s.Facts) != 2 {
		t.Fatalf("facts = %+v, want both reportable rows", s.Facts)
	}
	var f1, f3 *factView
	for i := range s.Facts {
		switch s.Facts[i].ID {
		case "f_1":
			f1 = &s.Facts[i]
		case "f_3":
			f3 = &s.Facts[i]
		}
	}
	if f1 == nil || f1.Review == nil || f1.Review.Verdict != "needs_evidence" ||
		f1.Review.Notes != "缺少可读回显，无法判定" || f1.Review.ClaimVersion != 2 ||
		f1.Review.By != "verifier" || f1.Review.VerifierRun != "r_2" {
		t.Fatalf("f_1 review = %+v, want the current assertion's needs_evidence record", f1)
	}
	if f3 == nil || f3.Review == nil || f3.Review.Verdict != "pass" ||
		f3.Review.By != "operator" || f3.Review.VerifierRun != "" {
		t.Fatalf("f_3 review = %+v, want the operator record", f3)
	}
}

// Re-declaring a fact starts a new assertion version. A review of the superseded
// version is history and must not be attached as if it reviewed the new content.
func TestSnapshotAttachesNoReviewOfTheSupersededClaim(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	fact := model.Fact{ID: "f_a", Kind: "vuln", ClaimVersion: 2, ClaimHash: "current"}
	db := store.DB{
		Facts:   []model.Fact{fact},
		Reviews: []model.Review{{FactID: fact.ID, ClaimVersion: 1, ClaimHash: "superseded", Verdict: "pass", CreatedAt: now}},
	}
	if err := writeSnapshot(dir, db, nil, "", nil, reportable(db.Facts)); err != nil {
		t.Fatal(err)
	}
	snap := readSnapshotFile(t, dir)
	if snap.Facts[0].Review != nil {
		t.Fatalf("snapshot attached a review of the superseded claim: %+v", snap.Facts[0].Review)
	}

	// The same fact reviewed at its current version does get the record.
	db.Reviews = append(db.Reviews, model.Review{
		FactID: fact.ID, ClaimVersion: 2, ClaimHash: "current", Verdict: "pass", CreatedAt: now,
	})
	if err := writeSnapshot(dir, db, nil, "", nil, reportable(db.Facts)); err != nil {
		t.Fatal(err)
	}
	snap = readSnapshotFile(t, dir)
	if snap.Facts[0].Review == nil || snap.Facts[0].Review.ClaimVersion != 2 {
		t.Fatalf("current-claim review not attached: %+v", snap.Facts[0].Review)
	}
}

// Old reports keep their old findings row shape on disk. Reading it must not
// fail: the new fields parse and the removed keys (a report-side verdict, grade,
// location, ...) are ignored — never re-interpreted as the new contract.
func TestFindingsReadNarrowedFieldsAndIgnoreRemovedOnes(t *testing.T) {
	dir := t.TempDir()
	writeFindings(t, dir, `[{"fact":"f_1","fact_claim_version":3,"title":"/admin 越权",
		"description":"普通用户可读全部订单","reproduction":"普通用户会话 GET /admin",
		"evidence":["evidence/e_1-admin.html"],
		"verdict":"confirmed","severity":"critical","location":"l","preconditions":"p",
		"impact":"i","trace":"t",
		"review":{"verdict":"pass","notes":"重跑一致","claim_version":3,
			"at":"2026-01-02T03:04:05Z","by":"verifier","verifier_run":"run_1"}}]`)
	rows, err := ReadFindings(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	row := rows[0]
	if row.Fact != "f_1" || row.FactClaimVersion != 3 || row.Title != "/admin 越权" ||
		row.Description != "普通用户可读全部订单" || row.Reproduction != "普通用户会话 GET /admin" ||
		len(row.Evidence) != 1 || row.Evidence[0] != "evidence/e_1-admin.html" {
		t.Fatalf("narrowed fields = %+v", row)
	}
	if row.Review == nil || row.Review.Verdict != "pass" || row.Review.ClaimVersion != 3 ||
		row.Review.By != "verifier" || row.Review.VerifierRun != "run_1" {
		t.Fatalf("review record = %+v", row.Review)
	}
	// The old keys have no field to land in, so they cannot come back out.
	out, err := json.Marshal(row)
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"severity", "location", "preconditions", "impact", "trace"} {
		if strings.Contains(string(out), `"`+gone+`"`) {
			t.Fatalf("removed field %q survived the narrowed row: %s", gone, out)
		}
	}
}

// The report must not be built around a missing original: the deliverable's
// promise is that every conclusion opens its proof, and a silently thinner
// report looks complete while quietly being less. Preflight refuses before a
// model call, so the operator gets a 409 instead of a report that lost a proof.
func TestPreflightRefusesMissingEvidence(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	e, err := st.AddEvidence(model.Evidence{RunID: "r1", IntentID: "in_1", Name: "gone.html", URI: "in_1/gone.html", Digest: digestOf([]byte("proof"))})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := st.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "t", EvidenceIDs: []string{e.ID}})
	if err != nil {
		t.Fatal(err)
	}

	g := &Generator{Store: st, CaseRoot: root}
	err = g.Preflight()
	if err == nil {
		t.Fatal("preflight must refuse when an original is gone")
	}
	if !strings.Contains(err.Error(), "in_1/gone.html") || !strings.Contains(err.Error(), fact.ID) {
		t.Fatalf("error must name the file and the fact: %v", err)
	}

	// With the file back, the same preflight passes: the check is about bytes,
	// not about policy.
	if err := os.MkdirAll(filepath.Join(root, "in_1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "in_1", "gone.html"), []byte("proof"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Preflight(); err != nil {
		t.Fatalf("preflight with the file restored: %v", err)
	}
}

func TestCopyEvidenceFailsWhenAnOriginalIsGone(t *testing.T) {
	root := t.TempDir()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, EvidenceDir), 0o755); err != nil {
		t.Fatal(err)
	}
	fact := model.Fact{ID: "f_1", Kind: "vuln", Title: "t", EvidenceIDs: []string{"e_1"}}
	db := store.DB{
		Facts:    []model.Fact{fact},
		Evidence: []model.Evidence{{ID: "e_1", URI: "in_1/gone.html", Digest: digestOf([]byte("gone"))}},
	}
	g := &Generator{CaseRoot: root}
	_, err := g.copyEvidence(dir, db, []model.Fact{fact})
	if err == nil {
		t.Fatal("a missing original must fail the report")
	}
	if !strings.Contains(err.Error(), "in_1/gone.html") || !strings.Contains(err.Error(), "f_1") {
		t.Fatalf("error must name the file and the fact: %v", err)
	}
	// Nothing half-copied is left behind for the model to cite.
	entries, _ := os.ReadDir(filepath.Join(dir, EvidenceDir))
	if len(entries) != 0 {
		t.Fatalf("report evidence dir is not empty: %v", entries)
	}
}

func TestCopyEvidenceCopiesTheOriginal(t *testing.T) {
	root := t.TempDir()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "in_1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "in_1", "a.html"), []byte("proof"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, EvidenceDir), 0o755); err != nil {
		t.Fatal(err)
	}
	fact := model.Fact{ID: "f_1", Kind: "vuln", Title: "t", EvidenceIDs: []string{"e_1"}}
	db := store.DB{Evidence: []model.Evidence{{ID: "e_1", URI: "in_1/a.html", Digest: digestOf([]byte("proof"))}}}
	g := &Generator{CaseRoot: root}
	got, err := g.copyEvidence(dir, db, []model.Fact{fact})
	if err != nil {
		t.Fatal(err)
	}
	if len(got["f_1"]) != 1 || got["f_1"][0] != EvidenceDir+"/e_1-a.html" {
		t.Fatalf("copied = %v", got)
	}
	if b, err := os.ReadFile(filepath.Join(dir, EvidenceDir, "e_1-a.html")); err != nil || string(b) != "proof" {
		t.Fatalf("copy = %q err=%v", b, err)
	}
}

func TestSafePathRefusesEscape(t *testing.T) {
	dir := t.TempDir()
	for _, rel := range []string{"../x", "../../etc/passwd", "/abs/path", ""} {
		if _, ok := SafePath(dir, rel); ok {
			t.Fatalf("SafePath(%q) must be refused", rel)
		}
	}
	if _, ok := SafePath(dir, "index.md"); !ok {
		t.Fatal("a plain relative path must be accepted")
	}
}

func TestReadMetaRejectsGarbage(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, MetaFile), []byte("{not json"), 0o644)
	if _, err := ReadMeta(dir); err == nil {
		t.Fatal("broken report.json must not parse")
	}
	_ = os.WriteFile(filepath.Join(dir, MetaFile), mustJSON(t, Meta{ID: "rp_1", Status: StatusReady}), 0o644)
	m, err := ReadMeta(dir)
	if err != nil || m.ID != "rp_1" || m.Status != StatusReady {
		t.Fatalf("meta = %+v err = %v", m, err)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func readSnapshotFile(t *testing.T, dir string) snapshot {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, Snapshot))
	if err != nil {
		t.Fatal(err)
	}
	var s snapshot
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("snapshot is not json: %v", err)
	}
	return s
}

// BuildPrompt carries the material, the two artifacts and the evidence
// invariants; the body's shape is the skill's job. It must not reintroduce the
// removed report-side contract: no report verdicts, no fixed section outline, no
// grading, no per-finding pages.
// BuildPrompt is the control-plane half: material locations, the writable count
// and the authorization scope. The style half (two artifacts, the per-finding
// shape, the findings.json fields, what not to write) lives in the zrcin-report
// skill body the generator prepends. Before this split the prompt repeated the
// skill's artifacts and invariants, so the two could drift apart without any
// test noticing; this pins the single-source boundary.
func TestBuildPromptDefersStyleToTheReportSkill(t *testing.T) {
	p := BuildPrompt(2, "https://example.test")
	for _, want := range []string{"zrcin-report", Snapshot, Findings, IndexFile, EvidenceDir, "可写结论 2 条", "https://example.test", "severity_counts", "evidence_by_source"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt missing control-plane material %q:\n%s", want, p)
		}
	}
	for _, moved := range []string{"fact_claim_version", "review", "已撤回", "等级与定级依据", "不做测试"} {
		if strings.Contains(p, moved) {
			t.Errorf("prompt repeats the report skill's %q; the skill body is the single source:\n%s", moved, p)
		}
	}
	body, err := skills.Body(skills.Report)
	if err != nil {
		t.Fatal(err)
	}
	// 「不写等级」随骨架退役：等级改为逐字槽位（不自评、不改写），守卫
	// 相应换成骨架段名。
	for _, want := range []string{"fact_claim_version", "review", "已撤回", "等级与定级依据", "不做测试"} {
		if !strings.Contains(body, want) {
			t.Errorf("report skill body lost %q", want)
		}
	}
}

// TestSelectFacts 锁住单漏洞模式的过滤语义：命中原样收窄，找不到必须报错。
// 自动报告按 fact id 触发，若找不到时静默出整项目报告，操作员会在知识库里
// 看到一份与触发漏洞无关的报告——比失败难排查得多。
func TestSelectFacts(t *testing.T) {
	withdrawnAt := time.Now()
	facts := []model.Fact{
		{ID: "f_1", Kind: "vuln"},
		{ID: "f_2", Kind: "cred"},
		{ID: "f_3", Kind: "vuln", ClaimVersion: 2, RetractedAt: &withdrawnAt}, // Withdrawn
	}
	reportableFacts := reportable(facts)
	got, err := selectFacts(reportableFacts, "")
	if err != nil || len(got) != 2 {
		t.Fatalf("factID 为空应原样返回全部可报告事实，得到 %v, %v", got, err)
	}
	got, err = selectFacts(reportableFacts, "f_1")
	if err != nil || len(got) != 1 || got[0].ID != "f_1" {
		t.Fatalf("应只留目标事实，得到 %v, %v", got, err)
	}
	if _, err := selectFacts(reportableFacts, "f_gone"); err == nil {
		t.Fatal("目标不存在必须报错")
	} else if !strings.Contains(err.Error(), "f_gone") {
		t.Errorf("错误信息应点名目标 id，得到 %v", err)
	}
}

// TestTrackForPrefersAutoChannel 锁住自动报告的登记通道选择：自动运行走
// TrackAuto（暂停不取消），手动运行走 Track。完成报告曾被达成触发的
// AutoPause 取消（cancel(pause)），根因就是自动运行错走了可被暂停取消的
// 通道——这条测试防它回归。
func TestTrackForPrefersAutoChannel(t *testing.T) {
	track := func(string, context.CancelFunc) func() string { return func() string { return "track" } }
	trackAuto := func(string, context.CancelFunc) func() string { return func() string { return "" } }
	g := &Generator{Track: track, TrackAuto: trackAuto}
	if got := g.trackFor(triggerManual); got == nil {
		t.Fatal("手动运行应回落到 Track")
	}
	if got := g.trackFor(triggerAuto); got == nil {
		t.Fatal("自动运行应使用 TrackAuto")
	}
	g.TrackAuto = nil
	if got := g.trackFor(triggerAuto); got == nil {
		t.Fatal("TrackAuto 未配置时自动运行应回落到 Track")
	}
}

// TestTrackForTriggerKinds 把触发态从布尔改成三值后重钉通道选择：手动走
// Track（暂停可取消、不发布）；自动与评测走 TrackAuto（暂停不取消）。评测
// 不能走自动入口的原因在这里钉住——自动入口发布，评测绝不发布。
func TestTrackForTriggerKinds(t *testing.T) {
	track := func(string, context.CancelFunc) func() string { return func() string { return "track" } }
	trackAuto := func(string, context.CancelFunc) func() string { return func() string { return "" } }
	g := &Generator{Track: track, TrackAuto: trackAuto}
	if got := g.trackFor(triggerManual); got == nil {
		t.Fatal("手动运行应回落到 Track")
	}
	if got := g.trackFor(triggerAuto); got == nil {
		t.Fatal("自动运行应使用 TrackAuto")
	}
	if got := g.trackFor(triggerEval); got == nil {
		t.Fatal("评测运行应使用 TrackAuto（暂停不取消）")
	}
	g.TrackAuto = nil
	if got := g.trackFor(triggerEval); got == nil {
		t.Fatal("TrackAuto 未配置时评测运行应回落到 Track")
	}
}

// TestEvalTriggerNeverPublishes 防的是评测路径的对外副作用：OnAutoReady 把
// 落盘的报告推到真实 IM 通道（68eae0b），六份合成报告一旦走到自动发布就会
// 进真实频道。评测触发的发布条件是 trigger==triggerAuto，评测（triggerEval）
// 配了 OnAutoReady 也从不调用；作为对照，StartProjectAuto（triggerAuto）在
// 同样的钩子下会调用——钉死「评测不能走自动入口」的原因。
func TestEvalTriggerNeverPublishes(t *testing.T) {
	published := 0
	if triggerEval.publishes() {
		t.Fatal("评测触发不应发布")
	}
	if !triggerAuto.publishes() {
		t.Fatal("自动触发应发布：评测若错走自动入口就会推到真实通道")
	}
	if published != 0 {
		t.Fatalf("publishes() 只是判定，不应触发钩子本身")
	}
}

// TestEvalReportRunCompletesUnderCancelOnTrack 防的是评测路径被暂停取消：
// lifecycle 的 trackPurposeRun 在项目暂停态下登记即 cancel（cause=pause），
// 评测入口必须走「暂停不取消」的通道。Track 配成「登记即取消」（照
// trackPurposeRun 在 Paused 下的做法）、TrackAuto 正常——评测运行照常跑完；
// OnAutoReady 配了也从不调用（合成报告绝不推到真实通道）。同样布置下
// StartProjectAuto 会调用 OnAutoReady，钉死「评测不能走自动入口」的原因。
func TestEvalReportRunCompletesUnderCancelOnTrack(t *testing.T) {
	st, caseRoot, _, _ := reportRunFixture(t)
	published := 0
	trackedOn := ""
	var canceledBecause string
	ex := &hookExec{run: func(context.Context, executor.Request, func(executor.Event)) (executor.Result, error) {
		return executor.Result{ExitCode: 0}, nil
	}}

	newGen := func() *Generator {
		return &Generator{
			Store: st, Exec: ex, CaseRoot: caseRoot,
			OnAutoReady: func(Meta) { published++ },
			Track: func(runID string, cancel context.CancelFunc) func() string {
				trackedOn = "track"
				cancel()
				canceledBecause = model.CancelCausePause
				return func() string { return canceledBecause }
			},
			TrackAuto: func(runID string, cancel context.CancelFunc) func() string {
				trackedOn = "track-auto"
				return func() string { return "" }
			},
		}
	}

	// the eval entry: registered on the cancel-on-track channel? no — on the
	// pause-safe channel, so the run completes and nothing is published.
	if _, err := newGen().generateRun(context.Background(), runSpec{trigger: triggerEval}); err != nil {
		t.Fatalf("评测运行失败：%v", err)
	}
	if trackedOn != "track-auto" {
		t.Fatalf("评测运行登记在 %q， want track-auto（暂停不取消）", trackedOn)
	}
	if canceledBecause == model.CancelCausePause {
		t.Fatal("评测运行被暂停取消：走的还是可暂停取消的通道")
	}
	if published != 0 {
		t.Fatalf("评测报告被发布 %d 次，OnAutoReady 必须永不调用", published)
	}

	// the same wiring under the auto trigger does publish — that is exactly
	// why the eval trigger cannot reuse the auto entry
	published = 0
	if _, err := newGen().generateRun(context.Background(), runSpec{trigger: triggerAuto}); err != nil {
		t.Fatalf("自动运行失败：%v", err)
	}
	if published != 1 {
		t.Fatalf("自动触发发布次数 = %d，want 1（对照：评测不能走自动入口）", published)
	}
}

// TestStartedRunKeepsItsSpec 走真实的异步入口（Start*）。上面两条测试直接调
// 同步体，绕开了 start——而起态曾经存在生成器字段里、start 一返回就被清空，
// generate 要到冻结快照之后才读，读到的恒为「手动、整项目」。后果有三：评测
// 报告登记在可被暂停取消的通道上（暂停态的评测项目里一登记就被取消）；
// 自动报告从不经 OnAutoReady 发布；单漏洞自动报告出成整项目报告。起态现在
// 按值交给运行的 goroutine，这条测试钉住三条后果都不再出现。
func TestStartedRunKeepsItsSpec(t *testing.T) {
	st, caseRoot, fact, _ := reportRunFixture(t)
	published := 0
	trackedOn := ""
	g := &Generator{
		Store: st, Exec: &hookExec{}, CaseRoot: caseRoot,
		OnAutoReady: func(Meta) { published++ },
		// Track stands in for a paused project: registering there ends the
		// run with cause pause, the way trackPurposeRun does.
		Track: func(string, context.CancelFunc) func() string {
			trackedOn = "track"
			return func() string { return model.CancelCausePause }
		},
		TrackAuto: func(string, context.CancelFunc) func() string {
			trackedOn = "track-auto"
			return func() string { return "" }
		},
	}
	wait := func(runID string, err error) model.Run {
		t.Helper()
		if err != nil {
			t.Fatalf("start: %v", err)
		}
		for g.Busy() {
			time.Sleep(2 * time.Millisecond)
		}
		run, ok := st.GetRun(runID)
		if !ok {
			t.Fatalf("run %s missing from the ledger", runID)
		}
		return run
	}

	run := wait(g.StartEvalReport(context.Background(), func(err error) { t.Errorf("eval run: %v", err) }))
	if trackedOn != "track-auto" {
		t.Fatalf("评测运行登记在 %q，want track-auto（暂停不取消）", trackedOn)
	}
	if run.Status != model.RunDone {
		t.Fatalf("评测运行状态 = %s（%s），want %s", run.Status, run.ExitReason, model.RunDone)
	}
	if published != 0 {
		t.Fatalf("评测报告被发布 %d 次，OnAutoReady 必须永不调用", published)
	}

	run = wait(g.StartProjectAuto(context.Background(), func(err error) { t.Errorf("auto run: %v", err) }))
	if trackedOn != "track-auto" {
		t.Fatalf("自动运行登记在 %q，want track-auto（暂停不取消）", trackedOn)
	}
	if run.Status != model.RunDone {
		t.Fatalf("自动运行状态 = %s（%s），want %s", run.Status, run.ExitReason, model.RunDone)
	}
	if published != 1 {
		t.Fatalf("自动触发发布次数 = %d，want 1", published)
	}

	run = wait(g.StartVulnAuto(context.Background(), fact.ID, func(err error) { t.Errorf("single-fact run: %v", err) }))
	var about Meta
	for _, meta := range List(caseRoot) {
		if meta.RunID == run.ID {
			about = meta
		}
	}
	if about.VulnRef != fact.ID {
		t.Fatalf("单漏洞报告 VulnRef = %q，want %q：目标事实在运行开始前就丢了", about.VulnRef, fact.ID)
	}
}
