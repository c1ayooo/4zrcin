package report

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// 骨架批次的夹具：两条漏洞事实（一条带 profile、高危；一条无 profile、未标注）
// 与各自的真实证据文件，报告目录里带写好 severity_counts 的 report.json。
type skeletonFixture struct {
	dir    string
	db     store.DB
	factID string
}

func skeletonReportFixture(t *testing.T) skeletonFixture {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, EvidenceDir), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "HTTP/1.1 200 OK\nadmin visible\ncontext line"
	other := "HTTP/1.1 200 OK\nother fact proof"
	if err := os.WriteFile(filepath.Join(dir, EvidenceDir, "e_1-packet.txt"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, EvidenceDir, "e_2-proof.txt"), []byte(other), 0o644); err != nil {
		t.Fatal(err)
	}
	profile := &model.VulnDetails{
		VulnType: "越权访问（IDOR）",
		CWE:      "CWE-639",
		Assets:   []string{"api.example.test"},
		URLs:     []string{"https://api.example.test/admin"},
		Impact:   "任意普通用户可读取全部订单",
		Steps: []model.VulnStep{
			{Title: "以普通用户身份读取订单列表", Request: "GET /admin HTTP/1.1", Result: "admin visible", Evidence: []string{"evidence/e_1-packet.txt"}},
		},
		Harms: []string{"订单数据（含收件人手机号）整批泄露"},
		Fixes: []string{"订单接口按归属过滤"},
	}
	f1 := model.Fact{
		ID: "f_1", IntentID: "in_1", Kind: "vuln", Title: "/admin 越权", ClaimVersion: 1,
		Severity: "high", SeverityNote: "越权读取他人订单，数据面终局危害",
		Profile:     profile,
		EvidenceIDs: []string{"e_1"},
	}
	f2 := model.Fact{
		ID: "f_2", IntentID: "in_1", Kind: "vuln", Title: "旧结论", ClaimVersion: 3,
		EvidenceIDs: []string{"e_2"},
	}
	db := store.DB{
		Facts: []model.Fact{f1, f2},
		Evidence: []model.Evidence{
			{ID: "e_1", URI: "in_1/raw/packet.txt", Name: "packet.txt", SourceURI: "in_1/raw/packet.txt", Digest: digestOf([]byte(body))},
			{ID: "e_2", URI: "in_1/proof.txt", Name: "proof.txt", SourceURI: "in_1/proof.txt", Digest: digestOf([]byte(other))},
		},
	}
	return skeletonFixture{dir: dir, db: db, factID: "f_1"}
}

func (fx skeletonFixture) writeFindingsRows(t *testing.T, rows []Finding) {
	t.Helper()
	raw, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fx.dir, Findings), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func (fx skeletonFixture) writeReportMeta(t *testing.T, counts map[string]int) {
	t.Helper()
	meta := Meta{ID: "rp_x", Status: StatusDraft, SeverityCounts: counts, Findings: 2}
	if err := writeMeta(fx.dir, meta); err != nil {
		t.Fatal(err)
	}
}

func rule(t *testing.T, checks []Check, name string) Check {
	t.Helper()
	for _, c := range checks {
		if c.Rule == name {
			return c
		}
	}
	t.Fatalf("check %s missing: %v", name, checks)
	return Check{}
}

// sampleRow 带 profile 的结论行：步骤引用指向自己的证据副本。
func sampleRow() Finding {
	return Finding{
		Fact: "f_1", FactClaimVersion: 1, Title: "/admin 越权",
		Description:  "普通用户可直接读取 /admin 的全部订单",
		Reproduction: "以普通用户会话请求：\n\n```http\nGET /admin HTTP/1.1\n```\n\n返回 200 与全部订单",
		Evidence:     []string{EvidenceDir + "/e_1-packet.txt"},
		Vuln: &VulnRow{
			Severity: "high", SeverityNote: "越权读取他人订单，数据面终局危害",
			VulnDetails: model.VulnDetails{
				VulnType: "越权访问（IDOR）", CWE: "CWE-639",
				Assets: []string{"api.example.test"},
				URLs:   []string{"https://api.example.test/admin"},
				Impact: "任意普通用户可读取全部订单",
				Steps: []model.VulnStep{
					{Title: "以普通用户身份读取订单列表", Request: "GET /admin HTTP/1.1", Result: "admin visible", Evidence: []string{EvidenceDir + "/e_1-packet.txt"}},
				},
				Harms: []string{"订单数据（含收件人手机号）整批泄露"},
				Fixes: []string{"订单接口按归属过滤"},
			},
		},
	}
}

// steps_consistent 只提示不判负：步骤齐全且引用可解析时计数为零；步骤缺标题、
// 引用解析不到该条自己的证据副本时计数进结构化字段，OK 仍恒为 true。
func TestValidateStepsConsistent(t *testing.T) {
	t.Run("clean steps count zero", func(t *testing.T) {
		fx := skeletonReportFixture(t)
		fx.writeFindingsRows(t, []Finding{sampleRow(), {Fact: "f_2", FactClaimVersion: 3, Title: "旧结论", Description: "d", Reproduction: "r", Evidence: []string{EvidenceDir + "/e_2-proof.txt"}}})
		c := rule(t, Validate(fx.dir, fx.db), "steps_consistent")
		if !c.OK {
			t.Fatalf("steps_consistent is advisory and must always be OK: %+v", c)
		}
		if c.StepsTotal != 1 || c.StepsMissingTitle != 0 || c.StepsUnresolved != 0 {
			t.Fatalf("structured counts = %d/%d/%d, want 1/0/0", c.StepsTotal, c.StepsMissingTitle, c.StepsUnresolved)
		}
	})

	t.Run("missing title and unresolved citation are counted, never fatal", func(t *testing.T) {
		fx := skeletonReportFixture(t)
		row := sampleRow()
		row.Vuln.Steps = append(row.Vuln.Steps, model.VulnStep{
			Title:    "",
			Request:  "GET /admin HTTP/1.1",
			Evidence: []string{EvidenceDir + "/e_2-proof.txt"}, // 别人的证据
		})
		fx.writeFindingsRows(t, []Finding{row})
		checks := Validate(fx.dir, fx.db)
		c := rule(t, checks, "steps_consistent")
		if !c.OK {
			t.Fatalf("steps_consistent must not fail the report: %+v", c)
		}
		if c.StepsTotal != 2 || c.StepsMissingTitle != 1 || c.StepsUnresolved != 1 {
			t.Fatalf("structured counts = %d/%d/%d, want 2/1/1", c.StepsTotal, c.StepsMissingTitle, c.StepsUnresolved)
		}
		// 归属判定并入 evidence_inside：引用别人的证据副本让那条判负不变。
		inside := rule(t, checks, "evidence_inside")
		if inside.OK {
			t.Fatal("evidence_inside must fail on a step citation owned by another fact")
		}
		if !strings.Contains(inside.Detail, "e_2-proof.txt") {
			t.Fatalf("evidence_inside detail must name the file: %q", inside.Detail)
		}
	})

	t.Run("findings without a vuln key contribute nothing", func(t *testing.T) {
		fx := skeletonReportFixture(t)
		fx.writeFindingsRows(t, []Finding{{Fact: "f_2", FactClaimVersion: 3, Title: "旧结论", Description: "d", Reproduction: "r"}})
		c := rule(t, Validate(fx.dir, fx.db), "steps_consistent")
		if !c.OK || c.StepsTotal != 0 {
			t.Fatalf("a report without vuln keys has no steps: %+v", c)
		}
	})
}

// counts_consistent 只提示不判负：report.json 的 severity_counts（生成时从冻结
// 快照算定）与 findings 行按账本等级分解的计数一致；行少了照常计数出差异，
// 但 OK 恒为 true。meta 缺 severity_counts 时如实说明，不造两侧数字。
func TestValidateCountsConsistent(t *testing.T) {
	wantCounts := map[string]int{"": 1, "high": 1}

	t.Run("matching counts", func(t *testing.T) {
		fx := skeletonReportFixture(t)
		fx.writeReportMeta(t, wantCounts)
		fx.writeFindingsRows(t, []Finding{sampleRow(), {Fact: "f_2", FactClaimVersion: 3, Title: "旧结论", Description: "d", Reproduction: "r", Evidence: []string{EvidenceDir + "/e_2-proof.txt"}}})
		c := rule(t, Validate(fx.dir, fx.db), "counts_consistent")
		if !c.OK {
			t.Fatalf("counts_consistent is advisory: %+v", c)
		}
		if !reflect.DeepEqual(c.CountsExpected, wantCounts) {
			t.Fatalf("expected counts = %v, want %v", c.CountsExpected, wantCounts)
		}
		if !reflect.DeepEqual(c.CountsActual, wantCounts) {
			t.Fatalf("actual counts = %v, want %v", c.CountsActual, wantCounts)
		}
	})

	t.Run("a missing findings row shows in the counts but never fails the report", func(t *testing.T) {
		fx := skeletonReportFixture(t)
		fx.writeReportMeta(t, wantCounts)
		fx.writeFindingsRows(t, []Finding{sampleRow()})
		c := rule(t, Validate(fx.dir, fx.db), "counts_consistent")
		if !c.OK {
			t.Fatalf("a count drift must not turn the report incomplete: %+v", c)
		}
		if c.CountsActual[""] != 0 || c.CountsExpected[""] != 1 {
			t.Fatalf("count drift not visible: expected %v actual %v", c.CountsExpected, c.CountsActual)
		}
		if !strings.Contains(c.Detail, "未标注") || !strings.Contains(c.Detail, "0") {
			t.Fatalf("detail must carry both sides: %q", c.Detail)
		}
	})

	t.Run("meta without severity_counts is stated, not invented", func(t *testing.T) {
		fx := skeletonReportFixture(t)
		fx.writeFindingsRows(t, []Finding{sampleRow()})
		c := rule(t, Validate(fx.dir, fx.db), "counts_consistent")
		if !c.OK {
			t.Fatalf("advisory check stays OK: %+v", c)
		}
		if !strings.Contains(c.Detail, "severity_counts") {
			t.Fatalf("detail must say what is missing: %q", c.Detail)
		}
		if c.CountsExpected != nil || c.CountsActual != nil {
			t.Fatalf("no numbers may be invented: %v/%v", c.CountsExpected, c.CountsActual)
		}
	})
}

// findings.json 的 vuln 键往返：序列化带出全部槽位，没有 profile 的行省略键。
func TestFindingsVulnRowRoundTrip(t *testing.T) {
	row := sampleRow()
	raw, err := json.Marshal([]Finding{row})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"vuln"`) || !strings.Contains(string(raw), `"severity_note"`) {
		t.Fatalf("vuln key lost in serialization: %s", raw)
	}
	var got []Finding
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got[0].Vuln == nil || !reflect.DeepEqual(got[0].Vuln, row.Vuln) {
		t.Fatalf("vuln row did not round-trip: %+v", got[0].Vuln)
	}
	// 没有 profile 的行：vuln 键整体省略，不写空对象冒充。
	raw, _ = json.Marshal([]Finding{{Fact: "f_2", Title: "旧结论"}})
	if strings.Contains(string(raw), `"vuln"`) {
		t.Fatalf("a row without profile must omit the vuln key: %s", raw)
	}
}

// 快照带等级、定级依据、剖面与「声明路径 → 报告内副本」映射：写侧能把步骤
// 引用落成报告内相对链接，等级与剖面逐字转写进 findings 的 vuln 键。
func TestSnapshotCarriesVulnProfile(t *testing.T) {
	fx := skeletonReportFixture(t)
	copied := map[string][]string{
		"f_1": {EvidenceDir + "/e_1-packet.txt"},
		"f_2": {EvidenceDir + "/e_2-proof.txt"},
	}
	facts := reportable(fx.db.Facts)
	if err := writeSnapshot(fx.dir, fx.db, copied, "api.example.test", nil, facts); err != nil {
		t.Fatal(err)
	}
	s := readSnapshotFile(t, fx.dir)
	if len(s.Facts) != 2 {
		t.Fatalf("snapshot facts = %d", len(s.Facts))
	}
	var with, without factView
	for _, f := range s.Facts {
		if f.ID == "f_1" {
			with = f
		} else {
			without = f
		}
	}
	if with.Severity != "high" || with.SeverityNote != "越权读取他人订单，数据面终局危害" {
		t.Fatalf("grade slots lost: %q/%q", with.Severity, with.SeverityNote)
	}
	if with.Profile == nil || with.Profile.CWE != "CWE-639" || len(with.Profile.Steps) != 1 {
		t.Fatalf("profile lost: %+v", with.Profile)
	}
	if with.Profile.Steps[0].Evidence[0] != "evidence/e_1-packet.txt" {
		t.Fatalf("step citation stored verbatim, got %q", with.Profile.Steps[0].Evidence[0])
	}
	// 映射：声明路径（SourceURI 去意图前缀）与证据原名都能解析到报告内副本。
	for _, key := range []string{"raw/packet.txt", "packet.txt"} {
		if got := with.EvidenceBySource[key]; got != EvidenceDir+"/e_1-packet.txt" {
			t.Fatalf("evidence_by_source[%q] = %q", key, got)
		}
	}
	if without.Profile != nil || without.Severity != "" {
		t.Fatalf("a fact without profile must read as absent, got %+v", without)
	}
}

// 快照映射冲突时 honest：两条证据同名时按名字解析不了，名字键退出映射，
// 只留声明路径键——不猜。
func TestSnapshotEvidenceByNameDropsAmbiguousNames(t *testing.T) {
	dir := t.TempDir()
	db := store.DB{
		Facts: []model.Fact{{ID: "f_1", Kind: "vuln", IntentID: "in_1", EvidenceIDs: []string{"e_1", "e_2"}}},
		Evidence: []model.Evidence{
			{ID: "e_1", URI: "objs/a", Name: "resp.txt", SourceURI: "in_1/a/raw/resp.txt"},
			{ID: "e_2", URI: "objs/b", Name: "resp.txt", SourceURI: "in_1/b/raw/resp.txt"},
		},
	}
	copied := map[string][]string{"f_1": {EvidenceDir + "/e_1-resp.txt", EvidenceDir + "/e_2-resp.txt"}}
	if err := writeSnapshot(dir, db, copied, "", nil, reportable(db.Facts)); err != nil {
		t.Fatal(err)
	}
	s := readSnapshotFile(t, dir)
	m := s.Facts[0].EvidenceBySource
	if m["a/raw/resp.txt"] != EvidenceDir+"/e_1-resp.txt" || m["b/raw/resp.txt"] != EvidenceDir+"/e_2-resp.txt" {
		t.Fatalf("source-path keys broken: %v", m)
	}
	if _, ambiguous := m["resp.txt"]; ambiguous {
		t.Fatalf("an ambiguous name must not be a mapping key: %v", m)
	}
}

// 生成时 Meta 带代码拼装的标题与从冻结事实算出的各等级计数；单漏洞报告只数
// 那一条。项目名缺省时标题如实退化为「渗透测试报告（日期）」，不猜名字。
func TestGenerateStampsTitleAndSeverityCounts(t *testing.T) {
	st, caseRoot, fact, ev := reportRunFixture(t)
	if _, err := st.UpdateFact(fact.ID, func(f *model.Fact) {
		f.Severity = "high"
		f.SeverityNote = "越权读取他人订单"
	}); err != nil {
		t.Fatal(err)
	}
	// 剖面进断言指纹：UpdateFact 让断言版本前进，findings 行必须抄当前版本。
	fact, _ = st.FactByID(fact.ID)
	var wroteFindings bool
	ex := &hookExec{run: func(_ context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
		wroteFindings = true
		writeCompleteReport(t, req.WorkDir, fact.ID, EvidenceDir+"/"+ev.ID+"-proof.txt")
		return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
	}}
	g := &Generator{Store: st, Exec: ex, CaseRoot: caseRoot, NameFor: func() string { return "演示项目" }}
	meta, err := g.Generate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !wroteFindings {
		t.Fatal("the executor never ran")
	}
	wantDate := meta.CreatedAt.Format("2006-01-02")
	if meta.Title != "演示项目 渗透测试报告（"+wantDate+"）" {
		t.Fatalf("meta.Title = %q, want the code-assembled title", meta.Title)
	}
	if got := meta.SeverityCounts; !reflect.DeepEqual(got, map[string]int{"high": 1}) {
		t.Fatalf("meta.SeverityCounts = %v, want the frozen facts' grades", got)
	}

	// 没有项目名来源时标题只带日期，不编一个名字。
	g2 := &Generator{Store: st, Exec: ex, CaseRoot: caseRoot}
	meta2, err := g2.Generate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if meta2.Title != "渗透测试报告（"+meta2.CreatedAt.Format("2006-01-02")+"）" {
		t.Fatalf("title without a project name = %q", meta2.Title)
	}
}

// 假执行器端到端：事实带 profile 时，生成的报告按十段骨架出稿——概况、每洞
// 十段、附录复验说明；findings 带 vuln 键；两条新检查入列且全部通过。
func TestGenerateWritesTenSectionSkeletonReport(t *testing.T) {
	st, caseRoot, fact, ev := reportRunFixture(t)
	profile := &model.VulnDetails{
		VulnType: "越权访问（IDOR）",
		CWE:      "CWE-639",
		Assets:   []string{"admin.demo.test"},
		URLs:     []string{"https://admin.demo.test/orders"},
		Impact:   "普通用户可读取他人全部订单",
		Accounts: "攻击者账号 user-b 自建注册；受害者账号 user-a 由项目交接记录提供。",
		Steps: []model.VulnStep{
			{Title: "以 user-b 身份请求他人订单", Context: "已登录普通用户", Request: "GET /orders HTTP/1.1\nHost: admin.demo.test", Result: "HTTP/1.1 200 OK\nid=2 can read all orders", Evidence: []string{"evidence/" + ev.ID + "-proof.txt"}},
		},
		Harms:  []string{"他人订单数据（含手机号）整批泄露"},
		Sample: "",
		Fixes:  []string{"订单接口按归属过滤"},
	}
	if _, err := st.UpdateFact(fact.ID, func(f *model.Fact) {
		f.Severity = "high"
		f.SeverityNote = "越权读取他人订单，数据面终局危害"
		f.Profile = profile
	}); err != nil {
		t.Fatal(err)
	}
	// 剖面进断言指纹：写侧抄的是当前断言版本，取更新后的行。
	fact, _ = st.FactByID(fact.ID)
	evidenceRel := EvidenceDir + "/" + ev.ID + "-proof.txt"
	ex := &hookExec{run: func(_ context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
		writeSkeletonReport(t, req.WorkDir, fact.ID, fact.ClaimVersion, evidenceRel, profile)
		emit(executor.Event{Kind: executor.KindSession, Text: "demo-model"})
		return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
	}}
	g := &Generator{Store: st, Exec: ex, CaseRoot: caseRoot, NameFor: func() string { return "演示项目" }}
	meta, err := g.Generate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if meta.Status != StatusReady {
		t.Fatalf("report status = %q; checks = %+v", meta.Status, meta.Checks)
	}
	names := make([]string, 0, len(meta.Checks))
	for _, c := range meta.Checks {
		names = append(names, c.Rule)
		if !c.OK {
			t.Errorf("check %s failed: %s", c.Rule, c.Detail)
		}
	}
	for _, want := range []string{"findings_json", "fact_exists", "finding_claim_versions", "evidence_inside", "steps_consistent", "counts_consistent", "evidence_quotes"} {
		found := false
		for _, n := range names {
			if n == want {
				found = true
			}
		}
		if !found {
			t.Errorf("checks missing %s: %v", want, names)
		}
	}

	// findings.json 的 vuln 键与快照剖面逐字一致。
	rows, err := ReadFindings(g.Dir(meta.ID))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Vuln == nil {
		t.Fatalf("findings = %+v, want one row with a vuln key", rows)
	}
	if rows[0].Vuln.Severity != "high" || rows[0].Vuln.Impact != profile.Impact || len(rows[0].Vuln.Steps) != 1 {
		t.Fatalf("vuln key lost content: %+v", rows[0].Vuln)
	}

	// 正文十段齐：逐段标题按骨架顺序出现。
	index, err := os.ReadFile(filepath.Join(g.Dir(meta.ID), IndexFile))
	if err != nil {
		t.Fatal(err)
	}
	text := string(index)
	last := -1
	for _, seg := range []string{
		"**等级与定级依据**", "**类型与 CWE**", "**影响资产**", "**漏洞URL**", "**描述**",
		"**测试账号与会话上下文**", "**复现步骤**", "**危害**", "**修复建议**", "**核验记录**",
	} {
		at := strings.Index(text, seg)
		if at < 0 {
			t.Fatalf("skeleton segment %s missing from index.md:\n%s", seg, text)
		}
		if at < last {
			t.Fatalf("skeleton segment %s out of order in index.md", seg)
		}
		last = at
	}
	if !strings.HasPrefix(text, "# 演示项目 渗透测试报告（") {
		t.Fatalf("index.md must open with the code-assembled title, got %q", text[:min(60, len(text))])
	}
}

// writeSkeletonReport 是十段体例的假执行器产物：概况、每洞十段、附录。
func writeSkeletonReport(t *testing.T, workDir, factID string, claimVersion uint64, evidenceRel string, profile *model.VulnDetails) {
	t.Helper()
	findings, err := json.Marshal([]Finding{{
		Fact: factID, FactClaimVersion: claimVersion, Title: "/admin 越权",
		Description:  "普通用户可直接读取 /admin 的全部订单",
		Reproduction: "以普通用户会话请求 /orders，返回 200 与全部订单",
		Evidence:     []string{evidenceRel},
		Vuln: &VulnRow{
			Severity: "high", SeverityNote: "越权读取他人订单，数据面终局危害",
			VulnDetails: *profile,
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	index := "# 演示项目 渗透测试报告（2026-12-09）\n\n" +
		"报告编号 rp_demo，生成于 2026-12-09 10:00\n\n" +
		"## 概况\n\n测试对象：admin.demo.test。本次确认问题 1 项：高危 1。\n\n" +
		"### " + factID + " /admin 越权\n\n" +
		"**等级与定级依据**：high——越权读取他人订单，数据面终局危害。一句话终局危害：" + profile.Impact + "。\n\n" +
		"**类型与 CWE**：" + profile.VulnType + "（" + profile.CWE + "）\n\n" +
		"**影响资产**：" + strings.Join(profile.Assets, "、") + "\n\n" +
		"**漏洞URL**：" + strings.Join(profile.URLs, "\n") + "\n\n" +
		"**描述**：订单接口未按归属过滤，普通用户可读取他人订单。\n\n" +
		"**测试账号与会话上下文**：" + profile.Accounts + "\n\n" +
		"**复现步骤**\n\n步骤 1：" + profile.Steps[0].Title + "\n\n" +
		"```http\n" + profile.Steps[0].Request + "\n```\n\n结果：" + profile.Steps[0].Result + "\n\n" +
		"证据：[" + filepath.Base(evidenceRel) + "](" + evidenceRel + ")\n\n" +
		"**危害**：" + strings.Join(profile.Harms, "；") + "\n\n" +
		"**修复建议**：" + strings.Join(profile.Fixes, "；") + "\n\n" +
		"**核验记录**：pass（verifier run-report-test，断言版本 1）。\n\n" +
		"## 附录：复验说明\n\n复验材料按项目交接记录。\n"
	writeFile := func(rel, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(workDir, filepath.FromSlash(rel)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(Findings, string(findings))
	writeFile(IndexFile, index)
}
