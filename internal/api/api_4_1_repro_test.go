package api

// 4.1 核验降级的复现测试。每个用例都写清失败原因与边界：它们锁住的是"核验只是
// 追加记录"这一新契约，4.1 之前的行为会在对应断言上先红。

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// 失败原因（4.1 前）：verifyFact / verifyPendingFacts 在复核结束后调用
// wakeCommanderIfNeeded("review")，于是"跑一次核验"会替指挥官买一个决策轮；同时
// store.ReviewFact 会把事实改成 verified。新契约下核验只追加一条记录，事实原样，
// 也不唤醒任何方向。
//
// 边界：这里用真实 decider.Runner + 桩 Commander 观察"是否买轮"，而不是只看
// handler 源码有没有那行调用；单条与批量两条入口都覆盖。
func TestVerifyOnlyAppendsRecordAndNeverWakesCommander(t *testing.T) {
	ex := &batchExec{body: `{"verdict":"pass","notes":"重跑一致","proof":"p"}`}
	s, st, mux := newBatchServer(t, ex)
	obs := startWakeObserver(t, s)
	t.Cleanup(func() { s.WaitIdle(5 * time.Second) })

	f := addVerifyFact(t, st, "vuln")
	before, _ := st.FactByID(f.ID)

	code, out := doPost(t, mux, "/api/facts/"+f.ID+"/verify")
	if code != http.StatusAccepted {
		t.Fatalf("single verify = %d %v, want 202", code, out)
	}
	waitFor(t, 5*time.Second, func() bool { return len(st.Reviews(f.ID)) == 1 })
	if got, _ := st.FactByID(f.ID); got.Withdrawn() || got.ClaimVersion != before.ClaimVersion || got.ClaimHash != before.ClaimHash {
		t.Fatalf("核验改了事实：%+v -> %+v", before, got)
	}
	// 没有 review 轮的唤醒：任何决策轮（含 settle）都是回归。
	obs.quiet(t)

	// 批量入口同样不唤醒。再补一条 live vuln 让批次有内容。
	second := addVerifyFact(t, st, "cred")
	code, out = doPost(t, mux, "/api/facts/verify-pending")
	if code != http.StatusAccepted {
		t.Fatalf("batch = %d %v, want 202", code, out)
	}
	waitFor(t, 5*time.Second, func() bool {
		s.verifyBatchMu.Lock()
		defer s.verifyBatchMu.Unlock()
		return !s.verifyBatch
	})
	if got := st.Reviews(second.ID); len(got) != 1 {
		t.Fatalf("批量为第二条写了 %d 条记录，want 1", len(got))
	}
	obs.quiet(t)
}

// 失败原因（4.1 前）：unmountableFactRef 把 status=="rejected" 当作不可挂载，作者
// 或操作员能造出一条"rejected"事实的唯一途径是复核改状态。状态删除后唯一不可挂载
// 的账本状态是"已撤回"，而一条驳回记录（Review.Verdict=reject）只是记录，不是状态。
//
// 边界：不存在的 id 仍是 fact_ref_missing；撤回仍是 fact_ref_unusable；带驳回记录的
// 事实必须照常 201。如果谁把"有 reject 记录"重新解释成不可挂载，这个用例会红。
func TestMountRefusesWithdrawnAndAcceptsRejectRecord(t *testing.T) {
	s, p := newBindingServer(t)

	withdrawn, err := p.Store.AddFact(model.Fact{Kind: "host", Title: "已撤回的主机"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.WithdrawFact(withdrawn.ID, "operator", "", "判断不成立"); err != nil {
		t.Fatal(err)
	}
	rejectedRecord, err := p.Store.AddFact(model.Fact{Kind: "host", Title: "有一条驳回记录的主机"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.ReviewFact(model.Review{FactID: rejectedRecord.ID, Verdict: "reject", Notes: "复核未复现"}); err != nil {
		t.Fatal(err)
	}

	rec := call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title":         "挂在已撤回事实上的方向",
		"from_fact_ids": []string{withdrawn.ID},
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "fact_ref_unusable") {
		t.Fatalf("mounting a withdrawn fact = %d %s, want 400 fact_ref_unusable", rec.Code, rec.Body.String())
	}
	rec = call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title":         "挂在不存在事实上的方向",
		"from_fact_ids": []string{"f_absent"},
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "fact_ref_missing") {
		t.Fatalf("mounting a missing fact = %d %s, want 400 fact_ref_missing", rec.Code, rec.Body.String())
	}
	rec = call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title":         "挂在有驳回记录事实上的方向",
		"from_fact_ids": []string{rejectedRecord.ID},
	})
	if rec.Code != http.StatusCreated {
		// The old contract answered 400 here; the new one has no "rejected"
		// state for a fact to be in.
		t.Fatalf("mounting a reject-recorded fact = %d %s, want 201 (a record is not a state)", rec.Code, rec.Body.String())
	}
	var created model.Intent
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if len(created.FromFactIDs) != 1 || created.FromFactIDs[0] != rejectedRecord.ID {
		t.Fatalf("mounted premise not recorded: %+v", created.FromFactIDs)
	}
}

// 失败原因（4.1 前）：withdrawFact 对作者撤回自己"已核验/已否定"的事实返回 409
// （"已核验结论不由作者抹去"）。状态删除后，复核记录不再是事实状态，撤回是作者
// 对自身断言的声明，不该被一条记录挡住。
//
// 边界：这一条只测作者与自己的事实；别人的事实仍 403（见 fact_withdraw_test.go），
// 指挥官仍不能撤回（同上）。
func TestAuthorWithdrawsOwnFactEvenWithAPassRecord(t *testing.T) {
	f := newAgentFixture(t)
	ev, err := f.p.Store.AddEvidence(model.Evidence{IntentID: f.src.ID, URI: f.src.ID + "/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := f.p.Store.AddFact(model.Fact{IntentID: f.src.ID, Kind: "vuln", Title: "有通过记录", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Store.ReviewFact(model.Review{FactID: fact.ID, Verdict: "pass", VerifierRun: "run-fixture"}); err != nil {
		t.Fatal(err)
	}
	rec := f.call(t, f.srcID, http.MethodPost, "/api/facts/"+fact.ID+"/withdraw", map[string]any{"reason": "作者撤回自己的记录"})
	if rec.Code != http.StatusOK {
		t.Fatalf("author withdraw of a pass-recorded fact = %d %s, want 200 (4.1 前是 409)", rec.Code, rec.Body.String())
	}
	got, _ := f.p.Store.FactByID(fact.ID)
	if !got.Withdrawn() {
		t.Fatal("撤回没有落到事实行上")
	}
	// The review record is history: it stays readable, and the withdrawal does
	// not delete or rewrite it.
	if revs := f.p.Store.Reviews(fact.ID); len(revs) != 1 || revs[0].Verdict != "pass" {
		t.Fatalf("撤回改动了复核记录：%+v", revs)
	}
}
