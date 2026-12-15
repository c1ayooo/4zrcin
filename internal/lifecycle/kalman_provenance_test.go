package lifecycle

// 卡尔曼支线工单 03：运行完成的意图溯源（写侧——冻结清单）。
//
// 复现的真实失败：意图由运行完成落 done 时，意图行上没有任何「当时接受了什么」的
// 依据——开发账本 3 个 done 意图的完成依据字段全空，事后无从核对，也看不出一条
// 依据后来被更正或撤回。结算记录在写终态的同一笔结算里，把该运行落账的事实与
// 断言版本冻结成指针清单（事实 id 加断言版本，不复制正文）；读时的溯源拿这份
// 清单与当前事实行比对，才能标出之后被更正或撤回的条目。
//
// 边界：清单与产出计数同一出处（RunFacts），含 note、按落地顺序；记录写一次
// 不动，结算之后的更正与撤回不进记录（差异由读时溯源负责）；回执字段保持为空
// ——运行完成不替执行者说它接受了什么，判定完成（settle）路径不在本工单。

import (
	"context"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// 运行完成落 done：结算记录末尾冻结该运行的事实指针清单；结算之后更正与撤回
// 都不改这份清单；意图行的回执字段保持为空。
func TestSettleFreezesRunFactClaimsForProvenance(t *testing.T) {
	var factA, noteB string
	h := newHarness(t, func(h *harness) {
		h.dispatchOverride = func(ctx context.Context, in model.Intent, runID string) {
			a, err := h.store.AddFact(model.Fact{
				Kind: "host", Title: "10.0.0.1", Summary: "内网可达",
				SourceRunID: runID, IntentID: in.ID,
			})
			if err != nil {
				t.Errorf("落事实：%v", err)
			}
			b, err := h.store.AddFact(model.Fact{
				Kind: "note", Title: "被拦", Summary: "80 端口被 WAF 拦",
				SourceRunID: runID, IntentID: in.ID,
			})
			if err != nil {
				t.Errorf("落线索：%v", err)
			}
			factA, noteB = a.ID, b.ID
			h.svc.Finish(runID, in.ID, model.RunDone, "completed", executor.Result{}, 2)
		}
	})
	in := h.createIntent(t, "运行完成落 done")
	if _, err := h.svc.Start(in.ID, "", "", false, false, ""); err != nil {
		t.Fatal(err)
	}
	runID := waitChan(t, h.started, "dispatch")
	waitChan(t, h.stopped, "dispatch to return")
	waitFor(t, "intent done", func() bool {
		got, ok := h.store.GetIntent(in.ID)
		return ok && got.Status == model.StatusDone
	})

	run, ok := h.store.GetRun(runID)
	if !ok {
		t.Fatal("run missing")
	}
	if run.Settle == nil {
		t.Fatal("结算记录缺失")
	}
	// 冻结清单与产出计数同一出处：事实与 note 都在，按落地顺序，只给指针。
	if len(run.Settle.FactClaims) != 2 {
		t.Fatalf("冻结清单 = %+v，want 2 条（事实与 note）", run.Settle.FactClaims)
	}
	if run.Settle.FactClaims[0].FactID != factA || run.Settle.FactClaims[0].ClaimVersion != 1 {
		t.Fatalf("第一条 = %+v，want %s v1", run.Settle.FactClaims[0], factA)
	}
	if run.Settle.FactClaims[1].FactID != noteB || run.Settle.FactClaims[1].ClaimVersion != 1 {
		t.Fatalf("第二条 = %+v，want %s v1", run.Settle.FactClaims[1], noteB)
	}

	// 结算之后更正事实、撤回 note：记录写一次不动，冻结的仍是结算当时的版本。
	if _, err := h.store.UpdateFact(factA, func(f *model.Fact) {
		f.Summary = "更正后的结论"
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.store.WithdrawFact(noteB, "operator", "", "复核不成立"); err != nil {
		t.Fatal(err)
	}
	again, _ := h.store.GetRun(runID)
	if len(again.Settle.FactClaims) != 2 {
		t.Fatalf("结算之后的改动进了记录：%+v", again.Settle.FactClaims)
	}
	for i, c := range again.Settle.FactClaims {
		if c.ClaimVersion != 1 {
			t.Fatalf("冻结清单第 %d 条的断言版本变了：%+v", i+1, c)
		}
	}

	// 回执字段保持为空：运行完成不替执行者说它接受了什么。
	got, _ := h.store.GetIntent(in.ID)
	if got.DoneDeclaredBy != "" || got.DoneNote != "" || len(got.DoneFactIDs) != 0 || len(got.DoneFactClaims) != 0 {
		t.Fatalf("运行完成写了回执字段：done_by=%q done_fact_ids=%v done_fact_claims=%v",
			got.DoneDeclaredBy, got.DoneFactIDs, got.DoneFactClaims)
	}
	if got.DoneReceiptStale || len(got.DoneReceiptChanged) != 0 {
		t.Fatalf("运行完成的意图带回了执标注：stale=%v changed=%v", got.DoneReceiptStale, got.DoneReceiptChanged)
	}
}
