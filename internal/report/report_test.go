package report

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	if len(checks) != 6 {
		t.Fatalf("expected six report checks to run, got %d: %v", len(checks), checks)
	}
	for rule, c := range checks {
		if !c.OK {
			t.Errorf("rule %s failed: %s", rule, c.Detail)
		}
	}
}

// A writer could omit facts or cite one fact in multiple rows and still
// produce a ready report. Grouping must account for each frozen assertion once.
func TestValidateAccountsForEveryMergedFact(t *testing.T) {
	dir, fx := fixture(t)
	fx.db.Facts = append(fx.db.Facts, model.Fact{
		ID: "f_2", Kind: "vuln", ClaimVersion: 2, EvidenceIDs: []string{"e_2"},
	})
	fx.db.Evidence = append(fx.db.Evidence, model.Evidence{ID: "e_2", Name: "sample.txt"})
	if err := os.WriteFile(filepath.Join(dir, EvidenceDir, "e_2-sample.txt"), []byte("sample"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, rows, rule, detail string
	}{
		{"merged", `[{"fact":"f_1","fact_claim_version":1,"merged":[{"fact":"f_2","fact_claim_version":2,"evidence":["evidence/e_2-sample.txt"]}]}]`, "", ""},
		{"omitted", `[{"fact":"f_1","fact_claim_version":1}]`, "finding_coverage", "缺少引用 f_2"},
		{"repeated", `[{"fact":"f_1","fact_claim_version":1,"merged":[{"fact":"f_2","fact_claim_version":2}]},{"fact":"f_2","fact_claim_version":2}]`, "finding_coverage", "重复引用 f_2"},
		{"stale merged assertion", `[{"fact":"f_1","fact_claim_version":1,"merged":[{"fact":"f_2","fact_claim_version":1}]}]`, "finding_claim_versions", "f_2"},
		{"misattributed evidence", `[{"fact":"f_1","fact_claim_version":1,"merged":[{"fact":"f_2","fact_claim_version":2,"evidence":["evidence/e_1-admin.html"]}]}]`, "evidence_inside", "f_2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeFindings(t, dir, tc.rows)
			for rule, check := range validate(t, dir, fx) {
				if rule == tc.rule {
					if check.OK || !strings.Contains(check.Detail, tc.detail) {
						t.Errorf("%s = %+v, want failure mentioning %q", rule, check, tc.detail)
					}
				} else if !check.OK {
					t.Errorf("unexpected failure: %+v", check)
				}
			}
		})
	}
}

// A valid findings file alone used to advertise a download that did not exist.
func TestValidateRequiresAReportBody(t *testing.T) {
	dir, fx := fixture(t)
	if err := os.Remove(filepath.Join(dir, IndexFile)); err != nil {
		t.Fatal(err)
	}
	if check := validate(t, dir, fx)["report_body"]; check.OK {
		t.Fatal("missing body passed report validation")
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
	if err := writeSnapshot(dir, db, map[string][]string{}, "10.0.0.0/24", nil); err != nil {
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

// A report entry must be able to answer "which identity, which request, when,
// and which original". A 403 is a claim about the tested conditions, not about
// the endpoint: the snapshot carries the scope, observation time and the
// evidence condition vector, and leaves an unrecorded vector nil rather than
// turning it into "anonymous".
func TestSnapshotCarriesObservationConditions(t *testing.T) {
	dir := t.TempDir()
	seen := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	db := store.DB{
		Facts: []model.Fact{{
			ID: "f_403", IntentID: "in_1", Kind: "vuln", Title: "匿名访问 /admin 被拒",
			Summary: "GET /admin 返回 403", ObservedAt: &seen,
			AppliesTo:   &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
			ClaimForm:   model.ClaimFormObservation,
			EvidenceIDs: []string{"e_1", "e_2"},
		}},
		Evidence: []model.Evidence{
			{
				ID: "e_1", IntentID: "in_1", Name: "anon-403.txt", URI: "in_1/raw/anon-403.txt",
				Conditions: &model.EvidenceConditions{
					Auth: model.AuthAnonymous, Principal: "none",
					Request: &model.EvidenceRequest{Method: "GET", Path: "/admin"},
				},
			},
			// Legacy row: no condition recorded. It must stay nil.
			{ID: "e_2", IntentID: "in_1", Name: "legacy.txt", URI: "in_1/raw/legacy.txt"},
		},
	}
	if err := writeSnapshot(dir, db, map[string][]string{
		"f_403": {EvidenceDir + "/e_1-anon-403.txt", EvidenceDir + "/e_2-legacy.txt"},
	}, "", nil); err != nil {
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
	if len(s.Facts) != 1 {
		t.Fatalf("facts = %+v", s.Facts)
	}
	f := s.Facts[0]
	if f.AppliesTo == nil || f.AppliesTo.Kind != model.ScopeEndpoint || f.AppliesTo.Value != "/admin" {
		t.Fatalf("scope = %+v", f.AppliesTo)
	}
	if f.ObservedAt == nil || !f.ObservedAt.Equal(seen) {
		t.Fatalf("observed_at = %+v", f.ObservedAt)
	}
	// The declared claim form rides along on the snapshot row, so the report
	// writer states the same assertion shape the ledger recorded.
	if f.ClaimForm != model.ClaimFormObservation {
		t.Fatalf("claim_form = %q, want the declared %q", f.ClaimForm, model.ClaimFormObservation)
	}
	if !strings.Contains(string(raw), `"claim_form"`) {
		t.Fatalf("snapshot JSON lost the claim_form key: %s", raw)
	}
	c := f.EvidenceConditions[EvidenceDir+"/e_1-anon-403.txt"]
	if c == nil || c.Auth != model.AuthAnonymous || c.Request == nil || c.Request.Path != "/admin" {
		t.Fatalf("conditions = %+v", c)
	}
	if _, ok := f.EvidenceConditions[EvidenceDir+"/e_2-legacy.txt"]; ok {
		t.Fatalf("a legacy row without conditions must not be recorded as anonymous: %+v", f.EvidenceConditions)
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
	if err := writeSnapshot(dir, db, map[string][]string{}, "", nil); err != nil {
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
	if err := writeSnapshot(dir, db, nil, "", nil); err != nil {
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
	if err := writeSnapshot(dir, db, nil, "", nil); err != nil {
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
	for _, want := range []string{"zrcin-report", Snapshot, Findings, IndexFile, EvidenceDir, "来源事实 2 条", "https://example.test"} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt missing control-plane material %q:\n%s", want, p)
		}
	}
	for _, moved := range []string{"fact_claim_version", "review", "已撤回", "不写等级", "不做测试"} {
		if strings.Contains(p, moved) {
			t.Errorf("prompt repeats the report skill's %q; the skill body is the single source:\n%s", moved, p)
		}
	}
	body, err := skills.Body(skills.Report)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"fact_claim_version", "review", "已撤回", "不写等级", "不做测试"} {
		if !strings.Contains(body, want) {
			t.Errorf("report skill body lost %q", want)
		}
	}
}
