package api

// 核验降级之后，两条核验入口都不再拿"原件是否在账本里"当准入：核验记录如实写下
// 谁在哪个断言版本判了什么，证据完整性问题由复核运行自己的材料核对与出报告时的
// 证据校验负责。本文件保留原"悬空引用"用例的意图（账本不能替一条不存在的原件
// 背书），但断言的是新契约：
//   - 单条（POST /api/facts/{id}/verify）：202 排队，跑完只追加一条记录，事实不变；
//   - 批量（POST /api/facts/verify-pending）：这条 vuln 照常进批次（queued=1），
//     不会因为没有可读原件而被静默丢掉。
//
// Falsification: 若把"pass 必须有账本内真实证据"的闸门加回任一条入口，单条的 202
// 或批量的 queued 会先红，记录也不会出现。

import (
	"net/http"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

const danglingEvidenceID = "e_doesnotexist000000000000000000"

func TestVerifyQueuesFactWithDanglingEvidenceAndOnlyRecordsAVerdict(t *testing.T) {
	ex := &batchExec{body: `{"verdict":"pass","notes":"重跑一致","proof":"p"}`}
	_, st, mux := newBatchServer(t, ex)
	f, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "引用了不存在的原件",
		Origin: model.OriginDeclared, EvidenceIDs: []string{danglingEvidenceID},
	})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := st.FactByID(f.ID)

	code, out := doPost(t, mux, "/api/facts/"+f.ID+"/verify")
	t.Logf("POST /api/facts/%s/verify -> %d %v", f.ID, code, out)
	if code != http.StatusAccepted {
		t.Fatalf("悬空引用复核 = %d %v，want 202（准入只看类别与是否撤回）", code, out)
	}
	waitFor(t, 5*time.Second, func() bool { return len(st.Reviews(f.ID)) == 1 })
	revs := st.Reviews(f.ID)
	if revs[0].Verdict != "pass" || revs[0].ClaimVersion != f.ClaimVersion {
		t.Fatalf("record = %+v，want pass at v%d", revs[0], f.ClaimVersion)
	}
	got, _ := st.FactByID(f.ID)
	if got.Withdrawn() || got.ClaimVersion != before.ClaimVersion || got.ClaimHash != before.ClaimHash {
		t.Fatalf("核验改了事实：%+v -> %+v", before, got)
	}
}

func TestBatchQueuesFactWithDanglingEvidence(t *testing.T) {
	ex := &batchExec{body: `{"verdict":"pass","notes":"重跑一致","proof":"p"}`}
	s, st, mux := newBatchServer(t, ex)
	f, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "批量里的悬空引用",
		Origin: model.OriginDeclared, EvidenceIDs: []string{danglingEvidenceID},
	})
	if err != nil {
		t.Fatal(err)
	}
	before, _ := st.FactByID(f.ID)

	code, out := doPost(t, mux, "/api/facts/verify-pending")
	t.Logf("POST /api/facts/verify-pending -> %d %v", code, out)
	if code != http.StatusAccepted {
		t.Fatalf("批量 = %d %v，want 202", code, out)
	}
	if queued, _ := out["queued"].(float64); queued != 1 {
		t.Fatalf("批量排了 %v 条，want 1（vuln 且未撤回就该进批次）", out["queued"])
	}
	if skipped, _ := out["skipped"].(float64); skipped != 0 {
		t.Fatalf("skipped = %v，want 0（没有在跑的核验）", out["skipped"])
	}
	waitFor(t, 5*time.Second, func() bool {
		s.verifyBatchMu.Lock()
		defer s.verifyBatchMu.Unlock()
		return !s.verifyBatch
	})
	if revs := st.Reviews(f.ID); len(revs) != 1 {
		t.Fatalf("写了 %d 条判定，want 1", len(revs))
	}
	if got, _ := st.FactByID(f.ID); got.Withdrawn() || got.ClaimVersion != before.ClaimVersion {
		t.Fatalf("批量核验改了事实：%+v", got)
	}
}
