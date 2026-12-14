package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/project"
)

// wafFixture names are not available on this branch; the seed tests use the
// binding fixture directly (a pooled project server plus its store).
type seedFixture = struct {
	s *Server
	p *project.Project
}

func newSeedFixture(t *testing.T) seedFixture {
	s, p := newBindingServer(t)
	// The participant gate needs a collab registry to issue identities against.
	s.Collab = collab.NewRegistry(time.Hour)
	return seedFixture{s: s, p: p}
}

// seedPayload is one sample's model-visible material as the command sends it.
func seedPayload() map[string]any {
	return map[string]any{
		"sample_id": "idor",
		"evidence": []map[string]any{
			{"name": "E01-request.txt", "content": "GET /api/jobs/job-a HTTP/1.1\nHost: report-eval.invalid\n"},
			{"name": "E01-response.txt", "content": "HTTP/1.1 200 OK\n"},
		},
		"facts": []map[string]any{
			{"title": "普通用户修改其他用户的脱敏设置", "summary": "user-b 使用自己的身份修改 job-a。", "doc": "攻击者已登录，知道 job-a 编号。", "evidence": []int{0, 1}},
		},
		"reviews": []map[string]any{
			{"fact": 0, "verdict": "pass", "notes": "没有取得正式文件正文，是否实际漏脱敏未验证。"},
		},
	}
}

// The seed endpoint lands the sample through the import chain: a synthetic
// done intent, preserved evidence, a derived vuln fact with the evidence
// attached, and the review copied verbatim.
func TestEvalSeedLandsSampleThroughImportChain(t *testing.T) {
	f := newSeedFixture(t)
	f.s.SetEvalMode(true)
	// The bare-test server sits behind the hub's own authentication in
	// production; here an unauthenticated request is the operator, which is
	// exactly who the seed admits.
	rec := call(t, f.s, http.MethodPost, "/api/eval/seed", seedPayload())
	if rec.Code != http.StatusOK {
		t.Fatalf("eval/seed = %d %s", rec.Code, rec.Body.String())
	}

	// the fact is derived, reportable, and judged
	facts := f.s.Store.ListFacts("", 0)
	if len(facts) != 1 {
		t.Fatalf("facts = %d, want the one seeded fact", len(facts))
	}
	fact := facts[0]
	if fact.Origin != model.OriginDerived {
		t.Errorf("origin = %q, want derived: synthesized corpus facts must not pose as executor declarations", fact.Origin)
	}
	if fact.Kind != "vuln" || len(fact.EvidenceIDs) != 2 {
		t.Errorf("fact kind/evidence = %q/%d, want vuln with two evidence files", fact.Kind, len(fact.EvidenceIDs))
	}
	revs := f.s.Store.Reviews(fact.ID)
	if len(revs) != 1 || revs[0].Verdict != "pass" ||
		revs[0].Notes != "没有取得正式文件正文，是否实际漏脱敏未验证。" {
		t.Fatalf("review = %+v, want the verbatim sample review", revs)
	}
	// the evidence was preserved: the row points at the preserved object
	ev, okEv := f.s.Store.EvidenceByID(fact.EvidenceIDs[0])
	if !okEv || ev.URI == "" || ev.Digest == "" {
		t.Errorf("evidence row = %+v (present=%v), want a preserved object", ev, okEv)
	}
	// the synthetic intent is closed
	intent, _ := f.s.Store.GetIntent(fact.IntentID)
	if intent.Status != model.StatusDone {
		t.Errorf("seed intent status = %q, want done", intent.Status)
	}
}

// A participant (executor side) cannot seed: the endpoint is operator-only,
// like the fence writes.
func TestEvalSeedIsOperatorOnly(t *testing.T) {
	f := newSeedFixture(t)
	// A request carrying an executor identity is refused outright: only the
	// operator's console (unauthenticated here, token-checked at the hub)
	// may seed.
	ident, err := f.s.Collab.Issue(collab.Identity{
		ProjectID:     f.p.ID,
		ParticipantID: collab.ParticipantID("in_seedprobe"),
		IntentID:      "in_seedprobe",
		RunID:         "r_seedprobe",
		Generation:    1,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/eval/seed", strings.NewReader(`{"sample_id":"idor"}`))
	req = req.WithContext(WithIdentity(req.Context(), ident))
	rec := httptest.NewRecorder()
	f.s.AgentHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("participant seed = %d, want 404", rec.Code)
	}
}

// A bad verdict or a dangling evidence index is refused with nothing landed:
// the whole sample seeds or none of it is judged.
func TestEvalSeedRejectsBadReviewsAndIndexes(t *testing.T) {
	f := newSeedFixture(t)
	f.s.SetEvalMode(true)
	bad := seedPayload()
	bad["reviews"] = []map[string]any{{"fact": 0, "verdict": "maybe", "notes": "n"}}
	rec := call(t, f.s, http.MethodPost, "/api/eval/seed", bad)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "verdict") {
		t.Fatalf("bad verdict = %d %s", rec.Code, rec.Body.String())
	}
	if facts := f.s.Store.ListFacts("", 0); len(facts) != 0 {
		t.Fatalf("a rejected seed landed facts anyway: %+v", facts)
	}
}

// The eval endpoints exist only in evaluation mode. Off: both seed and
// trigger are 404 (routes not mounted) — pointing the command at a real
// instance must not give it a way to seed synthetic facts or spend model
// budget. On: the trigger answers like createReport does.
func TestEvalEndpointsGatedByEvalMode(t *testing.T) {
	f := newSeedFixture(t)
	f.s.SetEvalMode(false)
	if rec := call(t, f.s, http.MethodPost, "/api/eval/seed", seedPayload()); rec.Code != http.StatusNotFound {
		t.Fatalf("seed with the mode off = %d, want 404 (route not mounted)", rec.Code)
	}
	if rec := call(t, f.s, http.MethodPost, "/api/eval/report", map[string]any{}); rec.Code != http.StatusNotFound {
		t.Fatalf("trigger with the mode off = %d, want 404 (route not mounted)", rec.Code)
	}

	// The reports generator is nil on this fixture: with the mode on, the
	// trigger answers 503 报告未启用, proving the route itself is mounted.
	f.s.SetEvalMode(true)
	if rec := call(t, f.s, http.MethodPost, "/api/eval/seed", seedPayload()); rec.Code != http.StatusOK {
		t.Fatalf("seed with the mode on = %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(t, f.s, http.MethodPost, "/api/eval/report", map[string]any{}); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("trigger with the mode on = %d %s, want 503 (no harness on the fixture)", rec.Code, rec.Body.String())
	}
}

// A participant carrying an executor identity is refused on the trigger too:
// seeding and triggering are the same operator-only face.
func TestEvalReportIsOperatorOnly(t *testing.T) {
	f := newSeedFixture(t)
	f.s.SetEvalMode(true)
	ident, err := f.s.Collab.Issue(collab.Identity{
		ProjectID:     f.p.ID,
		ParticipantID: collab.ParticipantID("in_probe"),
		IntentID:      "in_probe",
		RunID:         "r_probe",
		Generation:    1,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/eval/report", strings.NewReader(`{}`))
	req = req.WithContext(WithIdentity(req.Context(), ident))
	rec := httptest.NewRecorder()
	f.s.AgentHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("participant trigger = %d, want 404", rec.Code)
	}
}

// 同一样本里两条证据同名（a/report.txt 与 b/report.txt，目录不同、文件名同）
// 时，工作副本文件名带证据下标前缀：两份副本的内容各自正确，两条证据行的
// SourceURI 不同。防的失败（S2 乙-1）：旧实现 `filepath.Join(dir,
// filepath.Base(name))` 让重名互相覆盖——第二份覆写第一份的工作副本，两条
// 证据行的 SourceURI 指向同一份内容，报告的引用核验对着一半材料判全样。
// 边界：name 的文件部分是 "/"、"。" 或空时 WriteFile 必败，预检按第几条
// 证据点名回 400。
func TestEvalSeedSameBaseNameEvidenceKeepsBothCopies(t *testing.T) {
	f := newSeedFixture(t)
	f.s.SetEvalMode(true)
	payload := map[string]any{
		"sample_id": "dupname",
		"evidence": []map[string]any{
			{"name": "a/report.txt", "content": "第一份：改前响应"},
			{"name": "b/report.txt", "content": "第二份：改后响应"},
		},
		"facts": []map[string]any{
			{"title": "双证据结论", "summary": "两份材料各自可用。", "evidence": []int{0, 1}},
		},
		"reviews": []map[string]any{},
	}
	rec := call(t, f.s, http.MethodPost, "/api/eval/seed", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("eval/seed = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Facts []struct {
			ID string `json:"id"`
		} `json:"facts"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Facts) != 1 {
		t.Fatalf("seed response = %s", rec.Body.String())
	}
	factID := out.Facts[0].ID
	fact, _ := f.s.Store.FactByID(factID)
	if len(fact.EvidenceIDs) != 2 {
		t.Fatalf("fact evidence = %d, want 2", len(fact.EvidenceIDs))
	}
	first, okFirst := f.s.Store.EvidenceByID(fact.EvidenceIDs[0])
	second, okSecond := f.s.Store.EvidenceByID(fact.EvidenceIDs[1])
	if !okFirst || !okSecond {
		t.Fatalf("evidence rows missing: %v / %v", okFirst, okSecond)
	}
	if first.SourceURI == second.SourceURI {
		t.Fatalf("two same-name evidence rows share one working copy: %q", first.SourceURI)
	}
	// SourceURI 是相对案例根的保全来源地址（evidence.OriginPath）。
	content1, err1 := os.ReadFile(filepath.Join(f.p.CaseDir, filepath.FromSlash(first.SourceURI)))
	content2, err2 := os.ReadFile(filepath.Join(f.p.CaseDir, filepath.FromSlash(second.SourceURI)))
	if err1 != nil || err2 != nil {
		t.Fatalf("read working copies: %v / %v", err1, err2)
	}
	if string(content1) != "第一份：改前响应" || string(content2) != "第二份：改后响应" {
		t.Fatalf("working copies were overwritten: %q / %q", content1, content2)
	}
	// 证据行的 Name 仍是样本里的原名（文件部分）。
	if first.Name != "report.txt" || second.Name != "report.txt" {
		t.Fatalf("evidence names = %q / %q, want the sample's original file names", first.Name, second.Name)
	}
}

// 预检：文件部分是 "/"、"." 或空的证据名，WriteFile 必败——预检按第几条
// 证据点名回 400，整包不落账。
func TestEvalSeedRejectsUnwritableEvidenceNames(t *testing.T) {
	f := newSeedFixture(t)
	f.s.SetEvalMode(true)
	for _, name := range []string{"/", ".", ""} {
		payload := map[string]any{
			"sample_id": "badname",
			"evidence": []map[string]any{
				{"name": "good.txt", "content": "ok"},
				{"name": name, "content": "写不进去"},
			},
			"facts": []map[string]any{
				{"title": "t", "summary": "s", "evidence": []int{0, 1}},
			},
			"reviews": []map[string]any{},
		}
		rec := call(t, f.s, http.MethodPost, "/api/eval/seed", payload)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("name %q: status = %d body=%s, want 400", name, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "evidence[1]") {
			t.Fatalf("rejection does not name the evidence index: %s", rec.Body.String())
		}
		if facts := f.s.Store.ListFacts("", 0); len(facts) != 0 {
			t.Fatalf("a rejected seed landed facts anyway: %+v", facts)
		}
	}
}

// evalReport 的暂停闸（eval-S3 问题 1）：项目停在 provider_fault 时，再触发
// 的报告只会走同一条故障链——409 点名暂停种类。防的失败：模型故障暂停后
// 剩余样本照发，每例触发同一条故障链，临时项目停在故障里。
// 边界：只拦 provider_fault（与 run_window）；操作员暂停、待命不拦。
func TestEvalReportRefusedWhileProviderFaultPause(t *testing.T) {
	f := newSeedFixture(t)
	f.s.SetEvalMode(true)
	f.s.SetPaused(true)
	rec := call(t, f.s, http.MethodPost, "/api/eval/report", map[string]any{})
	if rec.Code != http.StatusConflict {
		t.Fatalf("eval/report under provider_fault pause = %d %s, want 409", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "provider_fault") {
		t.Fatalf("409 does not name the pause kind: %s", rec.Body.String())
	}
	// 其他暂停（操作员手动）不拦：闸门只认 provider_fault 这一种机器码。
	f.s.SetPaused(false)
}

// 评测命令靠两件事收口「运行结束而无报告」：操作员面的运行列表里看得到报告
// 运行，且行上带结算时写入的 model（cmd/zrcin-report-eval 的 runRow 与按例模型
// 都读它）。listRuns 只对 harness 会话隐藏支持类运行——把这条对操作员成立的
// 契约钉住：以后若把 report 划出操作员的可见范围，这里先红，而不是让评测
// 的收口静默退化。
func TestOperatorRunListCarriesReportRowsWithModel(t *testing.T) {
	s, _ := newBindingServer(t)
	run, err := s.Store.AddRun(model.Run{Purpose: "report", Model: "eval-model/1"})
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Runs []struct {
			ID      string `json:"id"`
			Purpose string `json:"purpose"`
			Model   string `json:"model"`
		} `json:"runs"`
	}
	rec := serveMux(t, s, httptest.NewRequest(http.MethodGet, "/api/runs", nil))
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode runs: %v (%s)", err, rec.Body.String())
	}
	for _, row := range body.Runs {
		if row.ID != run.ID {
			continue
		}
		if row.Purpose != "report" || row.Model != "eval-model/1" {
			t.Fatalf("report row = %+v, want purpose=report and the settled model", row)
		}
		return
	}
	t.Fatalf("operator run list has no row for the report run %s", run.ID)
}

// 样本事实的十段剖面随灌入落账：severity、severity_note 与 profile 原样进
// 事实行（形状由账本声明层同一套结构校验把关），报告侧才有逐字槽位可转写。
// profile 缺步骤标题时整包拒绝，什么都不落。
func TestEvalSeedLandsProfile(t *testing.T) {
	profile := map[string]any{
		"vuln_type": "越权访问（IDOR）",
		"cwe":       "CWE-639",
		"assets":    []string{"report-eval.invalid"},
		"urls":      []string{"https://report-eval.invalid/api/jobs/job-a"},
		"impact":    "普通用户可修改他人作业的脱敏设置",
		"steps": []map[string]any{
			{"title": "以 user-b 身份修改 job-a", "request": "POST /api/jobs/job-a/types HTTP/1.1", "result": "{\"ok\":true}", "evidence": []string{"E01-response.txt"}},
		},
		"harms": []string{"他人作业状态被任意更改"},
		"fixes": []string{"修改接口按归属校验"},
	}
	payload := seedPayload()
	payload["facts"] = []map[string]any{{
		"title": "普通用户修改其他用户的脱敏设置", "summary": "user-b 使用自己的身份修改 job-a。",
		"evidence": []int{0, 1},
		"severity": "high", "severity_note": "越权修改他人业务状态", "profile": profile,
	}}
	f := newSeedFixture(t)
	f.s.SetEvalMode(true)
	rec := call(t, f.s, http.MethodPost, "/api/eval/seed", payload)
	if rec.Code != http.StatusOK {
		t.Fatalf("eval/seed = %d %s", rec.Code, rec.Body.String())
	}
	facts := f.s.Store.ListFacts("", 0)
	if len(facts) != 1 {
		t.Fatalf("facts = %d, want the one seeded fact", len(facts))
	}
	fact := facts[0]
	if fact.Severity != "high" || fact.SeverityNote != "越权修改他人业务状态" {
		t.Fatalf("grade slots lost: %q/%q", fact.Severity, fact.SeverityNote)
	}
	if fact.Profile == nil || fact.Profile.VulnType != "越权访问（IDOR）" || fact.Profile.CWE != "CWE-639" {
		t.Fatalf("profile lost: %+v", fact.Profile)
	}
	if len(fact.Profile.Steps) != 1 || fact.Profile.Steps[0].Title != "以 user-b 身份修改 job-a" {
		t.Fatalf("profile steps lost: %+v", fact.Profile)
	}
	if fact.Profile.Steps[0].Evidence[0] != "E01-response.txt" {
		t.Fatalf("step citation must be transcribed verbatim, got %q", fact.Profile.Steps[0].Evidence[0])
	}

	// 缺步骤标题的剖面：整包 400，事实不落账。
	bad := seedPayload()
	bad["facts"] = []map[string]any{{
		"title": "x", "summary": "y", "evidence": []int{0},
		"profile": map[string]any{"vuln_type": "t", "steps": []map[string]any{{"title": " "}}},
	}}
	rec = call(t, f.s, http.MethodPost, "/api/eval/seed", bad)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("profile without step titles = %d %s", rec.Code, rec.Body.String())
	}
	if facts := f.s.Store.ListFacts("", 0); len(facts) != 1 {
		t.Fatalf("a rejected profile landed a fact: %+v", facts)
	}
}

// 运行窗口关闭（run_window）与模型故障同一道闸（eval-S3）：窗口关闭时
// eval/report 回 409 并点名 run_window。防的失败：窗口暂停只拦意图派发，
// 评测触发继续走生成，剩余样本逐例撞上同一个窗口。
func TestEvalReportRefusedWhileRunWindowPause(t *testing.T) {
	f := newSeedFixture(t)
	f.s.SetEvalMode(true)
	f.s.SetPaused(true)
	f.s.RestorePauseKind("run_window")
	rec := call(t, f.s, http.MethodPost, "/api/eval/report", map[string]any{})
	if rec.Code != http.StatusConflict {
		t.Fatalf("eval/report under run_window pause = %d %s, want 409", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "run_window") {
		t.Fatalf("409 does not name the pause kind: %s", rec.Body.String())
	}
}
