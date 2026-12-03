package api

import (
	"net/http"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// 零证据的 vuln 结论不再在入口被拒绝：没有"能否写 verified"的状态需要证据闸保护，
// 核验只是追加一条记录，证据是否撑得住由复核运行与出报告时的证据校验判断。
// 修复前（4.1 前）同一请求返回 202 并把事实写成 verified；现在 202 只代表排队，
// 事实保持原样、只多一条记录。
func TestManualVerifyQueuesZeroEvidenceVuln(t *testing.T) {
	ex := &batchExec{body: `{"verdict":"pass","notes":"重跑一致","proof":"p"}`}
	_, st, mux := newBatchServer(t, ex)
	f, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln",
		Title:  "日志明文记录管理员登录口令",
		Origin: model.OriginDeclared,
	})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := st.FactByID(f.ID)

	code, out := doPost(t, mux, "/api/facts/"+f.ID+"/verify")
	t.Logf("POST /api/facts/%s/verify -> %d %v", f.ID, code, out)
	if code != http.StatusAccepted {
		t.Fatalf("零证据复核 = %d %v，want 202（准入不再看证据）", code, out)
	}
	waitFor(t, 5*time.Second, func() bool { return len(st.Reviews(f.ID)) == 1 })
	if revs := st.Reviews(f.ID); revs[0].Verdict != "pass" {
		t.Fatalf("reviews = %+v，want 一条 pass 记录", revs)
	}
	got, _ := st.FactByID(f.ID)
	if got.Withdrawn() || got.ClaimVersion != before.ClaimVersion || got.ClaimHash != before.ClaimHash {
		t.Fatalf("核验改了事实：%+v -> %+v", before, got)
	}
}

// 有原始证据的 vuln 事实照旧走通复核：202 排队，跑完追加一条记录。
func TestManualVerifyStillQueuesWithEvidence(t *testing.T) {
	ex := &batchExec{body: `{"verdict":"pass","notes":"重跑一致","proof":"p"}`}
	_, st, mux := newBatchServer(t, ex)
	f := addVerifyFact(t, st, "vuln")

	code, out := doPost(t, mux, "/api/facts/"+f.ID+"/verify")
	t.Logf("POST /api/facts/%s/verify -> %d %v", f.ID, code, out)
	if code != http.StatusAccepted {
		t.Fatalf("有证据复核 = %d %v，want 202", code, out)
	}
	waitFor(t, 5*time.Second, func() bool { return len(st.Reviews(f.ID)) == 1 })
	revs := st.Reviews(f.ID)
	if len(revs) != 1 || revs[0].Verdict != "pass" {
		t.Fatalf("reviews = %+v，want 一条 pass", revs)
	}
}
