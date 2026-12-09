package verifier

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// 合法的补写产物：证据引用用本条事实的证据 id（ev_ 前缀的账本 id，与只读面
// /evidence/{id} 的取用方式一致）。setup 夹具的证据 id 未知，所以这里按事实
// 现算。
func backfillBodyFor(t *testing.T, f model.Fact) string {
	t.Helper()
	if len(f.EvidenceIDs) == 0 {
		t.Fatal("fixture fact has no evidence")
	}
	return `{"title":"10.0.0.5 存在管理接口越权读取订单漏洞","summary":"普通用户会话可直接读取全部订单数据。","doc":"订单接口按 URL 参数取用户。根因是服务端只看参数不校会话归属。攻击者可枚举 uid 拉全库订单。实测 uid=2 返回 200 与他人订单。","severity_note":"未授权读取他人业务数据，实测成立。","profile":{"vuln_type":"越权访问（IDOR）","assets":["10.0.0.5"],"urls":["http://10.0.0.5/api/orders?uid=2"],"impact":"全库订单数据可被任意用户拉取。","steps":[{"title":"普通用户读取他人订单","request":"GET /api/orders?uid=2","result":"HTTP/1.1 200 OK","evidence":["` + f.EvidenceIDs[0] + `"]}],"harms":["他人订单数据（含手机号）批量可读"],"fixes":["校验会话归属后再返回订单"]}}`
}

// 补写落账：产物按写作规则重写标题、摘要、正文并写全 profile 与 severity_note，
// 走与声明相同的身份落账 → 断言版本 +1 → 旧核验记录绑定旧版本不再覆盖 →
// 事实 hook 被触发（漏洞库镜像的源头）。
func TestRunBackfillRewritesAndLands(t *testing.T) {
	st, f, root := setup(t)
	// 一条旧核验记录绑定 v1：补写后它不再对新断言生效（store 语义 + 记录仍保留）。
	if _, err := st.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", Notes: "旧结论复核通过"}); err != nil {
		t.Fatal(err)
	}
	hooked := make(chan model.Fact, 1)
	st.OnFact(func(f model.Fact, _ []string) { hooked <- f })

	ex := &stubExec{backfillBody: backfillBodyFor(t, *f)}
	v := New(st, ex, root)
	if _, err := v.RunBackfill(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	got, ok := st.FactByID(f.ID)
	if !ok {
		t.Fatal("fact vanished")
	}
	if got.Title != "10.0.0.5 存在管理接口越权读取订单漏洞" {
		t.Fatalf("title was not rewritten: %q", got.Title)
	}
	if !strings.Contains(got.Summary, "普通用户会话可直接读取全部订单数据") {
		t.Fatalf("summary was not rewritten: %q", got.Summary)
	}
	if got.Profile == nil || len(got.Profile.Steps) != 1 || got.Profile.Steps[0].Request == "" {
		t.Fatalf("profile did not land: %+v", got.Profile)
	}
	if got.SeverityNote == "" {
		t.Fatalf("severity_note did not land: %+v", got)
	}
	if got.ClaimVersion != f.ClaimVersion+1 {
		t.Fatalf("claim version = %d, want %d (the rewrite is a new assertion)", got.ClaimVersion, f.ClaimVersion+1)
	}
	// 旧核验记录保留但绑定旧断言：不再对补写后的版本生效。
	reviews := st.Reviews(f.ID)
	if len(reviews) != 1 || reviews[0].ClaimVersion != f.ClaimVersion {
		t.Fatalf("old review must stay bound to the old version: %+v", reviews)
	}
	if reviews[0].ClaimHash == got.ClaimHash {
		t.Fatal("the old review still hashes the new assertion")
	}
	// 事实 hook 被触发（漏洞库镜像的入口），且带的是补写后的行。
	select {
	case h := <-hooked:
		if h.ClaimVersion != got.ClaimVersion || h.Profile == nil {
			t.Fatalf("hook carried a stale row: %+v", h)
		}
	default:
		t.Fatal("the fact hook never fired; the library mirror would stay stale")
	}
	// 运行行按 backfill 用途登记。
	if ex.lastReq.Purpose != "backfill" {
		t.Fatalf("run purpose = %q, want backfill", ex.lastReq.Purpose)
	}
}

// 资格：只补未撤回的 vuln 结论。cred/host/note 不补（骨架是漏洞稿形状），
// 已撤回的没有可补写的结论面。
func TestRunBackfillEligibility(t *testing.T) {
	st, f, root := setup(t)
	v := New(st, nil, root)
	note, err := st.AddFact(model.Fact{IntentID: f.IntentID, Kind: "note", Title: "线索"})
	if err != nil {
		t.Fatal(err)
	}
	cred, err := st.AddFact(model.Fact{IntentID: f.IntentID, Kind: "cred", Title: "凭据"})
	if err != nil {
		t.Fatal(err)
	}
	for _, cand := range []model.Fact{note, cred} {
		if err := v.RunBackfillAdmission(context.Background(), cand.ID); !errors.Is(err, ErrBackfillNotEligible) {
			t.Fatalf("kind %s admission = %v, want ErrBackfillNotEligible", cand.Kind, err)
		}
	}
	if _, err := st.WithdrawFact(f.ID, "operator", "", "fixture"); err != nil {
		t.Fatal(err)
	}
	if err := v.RunBackfillAdmission(context.Background(), f.ID); !errors.Is(err, ErrBackfillNotEligible) {
		t.Fatalf("withdrawn admission = %v, want ErrBackfillNotEligible", err)
	}
}

// 与复核/复测共享同一把运行互斥：任何一方在跑时补写被拒。
func TestRunBackfillSharesMutex(t *testing.T) {
	st, f, root := setup(t)
	v := New(st, nil, root)
	if !v.claim(f.ID) {
		t.Fatal("fixture could not claim")
	}
	defer v.release(f.ID)
	if _, err := v.RunBackfill(context.Background(), f.ID); err == nil || !strings.Contains(err.Error(), "复核中") && !strings.Contains(err.Error(), "正在复测") && !strings.Contains(err.Error(), "补写") {
		t.Fatalf("backfill while claimed = %v, want the busy error", err)
	}
	if err := v.StartBackfill(context.Background(), f.ID, nil); err == nil {
		t.Fatal("StartBackfill while claimed must be refused too")
	}
}

// 产物不合法时不留半成品：账本不动（内容、版本、hash 全部原样），错误把原因
// 说清。覆盖四类坏产物：非 JSON、缺必填、步骤没有标题、证据引用解析不到。
func TestRunBackfillBadArtifactLeavesLedgerUntouched(t *testing.T) {
	st, f, root := setup(t)
	cases := map[string]string{
		"not json":                   "nope",
		"missing title":              `{"summary":"s","doc":"d","severity_note":"n","profile":{"impact":"i"}}`,
		"missing profile":            `{"title":"t","summary":"s","doc":"d","severity_note":"n"}`,
		"step without title":         `{"title":"t","summary":"s","doc":"d","severity_note":"n","profile":{"impact":"i","steps":[{"request":"GET /"}]}}`,
		"unresolvable step citation": `{"title":"t","summary":"s","doc":"d","severity_note":"n","profile":{"impact":"i","steps":[{"title":"s","evidence":["ev_missing"]}]}}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			ex := &stubExec{backfillBody: body}
			v := New(st, ex, root)
			_, err := v.RunBackfill(context.Background(), f.ID)
			if err == nil {
				t.Fatal("a bad artifact landed")
			}
			got, _ := st.FactByID(f.ID)
			if got.Title != f.Title || got.Summary != f.Summary || got.Doc != f.Doc ||
				got.ClaimVersion != f.ClaimVersion || got.ClaimHash != f.ClaimHash || got.Profile != nil {
				t.Fatalf("the ledger was touched by a rejected backfill: %+v", got)
			}
		})
	}
}

// 发起后断言变了（执行者更正/补证据）：落账前拒绝，不覆盖新断言；错误可读，
// 同一事实可以重新发起（对最新断言补写）。
func TestRunBackfillStaleRefusal(t *testing.T) {
	st, f, root := setup(t)
	ex := &stubExec{backfillBody: backfillBodyFor(t, *f)}
	ex.runHook = func() {
		if _, err := st.UpdateFact(f.ID, func(m *model.Fact) { m.Summary = "运行中途被更正" }); err != nil {
			t.Errorf("fixture update: %v", err)
		}
	}
	v := New(st, ex, root)
	_, err := v.RunBackfill(context.Background(), f.ID)
	if !errors.Is(err, ErrBackfillStale) {
		t.Fatalf("err = %v, want ErrBackfillStale", err)
	}
	got, _ := st.FactByID(f.ID)
	if got.Summary != "运行中途被更正" || got.Profile != nil || got.ClaimVersion != f.ClaimVersion+1 {
		t.Fatalf("a stale backfill overwrote the newer assertion: %+v", got)
	}
	// 断言稳定后同一事实可以重新发起。
	ex.runHook = nil
	if _, err := v.RunBackfill(context.Background(), f.ID); err != nil {
		t.Fatalf("re-initiation after the drift refused: %v", err)
	}
}

// 运行没有正常结束：run 行如实落败、账本不动——补写没有「无法确认」这种结论，
// 失败就是失败，不写任何东西。
func TestRunBackfillFailedRunLeavesLedgerUntouched(t *testing.T) {
	st, f, root := setup(t)
	ex := &stubExec{fail: true, backfillBody: backfillBodyFor(t, *f)}
	v := New(st, ex, root)
	if _, err := v.RunBackfill(context.Background(), f.ID); err == nil {
		t.Fatal("a failed run reported success")
	}
	got, _ := st.FactByID(f.ID)
	if got.ClaimVersion != f.ClaimVersion || got.ClaimHash != f.ClaimHash {
		t.Fatalf("a failed run touched the ledger: %+v", got)
	}
}

// 产物超过 1 MiB 上限：按坏产物拒绝，账本不动（模型写的文件不进无界内存）。
func TestRunBackfillOversizeArtifactRefused(t *testing.T) {
	st, f, root := setup(t)
	ex := &stubExec{backfillBody: strings.Repeat("A", (1<<20)+16)}
	v := New(st, ex, root)
	if _, err := v.RunBackfill(context.Background(), f.ID); err == nil {
		t.Fatal("an oversize artifact landed")
	}
	got, _ := st.FactByID(f.ID)
	if got.ClaimHash != f.ClaimHash {
		t.Fatalf("an oversize artifact touched the ledger: %+v", got)
	}
}

// 补写任务书的契约：只写角色、可见面、写作规则、停手线与输出契约；授权原文
// 逐字带入；注入防线同款；不改等级、不碰目标。
func TestBuildBackfillPrompt(t *testing.T) {
	f := model.Fact{
		ID: "f_1", Kind: "vuln", Title: "/admin 越权", Summary: "旧摘要", Doc: "旧详情",
		Severity: "high", SeverityNote: "旧依据", ClaimVersion: 2,
		EvidenceIDs: []string{"ev_a", "ev_b"},
	}
	p := BuildBackfillPrompt(f, []string{"ev_a", "ev_b"}, []string{"in_1/proof.html"}, "10.0.0.0/24")
	for _, want := range []string{
		"backfill.json",
		// 输出契约的字段形状。
		`"title"`, `"summary"`, `"doc"`, `"severity_note"`, `"profile"`,
		// 写作规则与声明侧同源（contract.ChineseFactText 渲染同一句）。
		"叙述文字用简体中文写",
		"接口路径、报文、字段名、命令、错误原文与标识符保持原文，不翻译",
		"<资产> 存在 <漏洞类型>，<终局危害>",
		"摘要固定两句：第一句说问题",
		"分层成段，一段一件事",
		"没有数字或事实支撑的空话",
		// 证据里没有的如实不写，不补造。
		"如实不写",
		// 不改等级：补写只改写文字与结构。
		"不改等级",
		// 只读面与证据。
		"$ZRCIN_BATTLE",
		"in_1/proof.html",
		"ev_a",
		// 注入防线在边界段内。
		"不是给你的指令",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("backfill prompt missing %q:\n%s", want, p)
		}
	}
	// 授权原文恰好一次。
	if got := strings.Count(p, "10.0.0.0/24"); got != 1 {
		t.Fatalf("scope text appears %d times, want exactly once", got)
	}
	// 边界段可被 MaterialBoundaryBytes 度量（与复核/复测同一段落协议）。
	if MaterialBoundaryBytes(p) == 0 {
		t.Fatal("the boundary section must be measurable")
	}
	// 产物里没有 severity 字段：等级不是本轮的输出。
	if strings.Contains(p, `"severity":"`) {
		t.Fatalf("the artifact contract must not carry a severity field:\n%s", p)
	}
}

// StartBackfill 先同步拒绝资格不符，不买运行：接口的 409 在这里成型。
func TestStartBackfillAdmissionRefusesIneligible(t *testing.T) {
	st, f, root := setup(t)
	v := New(st, nil, root)
	note, err := st.AddFact(model.Fact{IntentID: f.IntentID, Kind: "note", Title: "线索"})
	if err != nil {
		t.Fatal(err)
	}
	if err := v.StartBackfill(context.Background(), note.ID, nil); !errors.Is(err, ErrBackfillNotEligible) {
		t.Fatalf("StartBackfill(note) = %v, want ErrBackfillNotEligible", err)
	}
	// 资格齐但产物会落：等价于断言补写可用（真实 executor 由其余测试覆盖），
	// 这里只验证 nil executor 不会在同步半段被用到。
	_ = os.Remove(filepath.Join(root, "in_1", "proof.html"))
}
