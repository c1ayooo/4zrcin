package lifecycle

// 卡尔曼支线工单 05：结算记录带运行增益。工单 01 的结算测试已钉住产出与证据计数
//（kalman_settle_test.go），这里钉增益的四个分量——记录冻结的是评估停手线在判定
// 边界算的同一个数（一致性在 internal/api/kalman_gain_test.go 用真实的停手线缝
// 验证），本文件验证的是它在真实结算路径上落到运行行、上 JSON。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// 只落带原件的否定 note：覆盖分量加一（note 不计为事实）；只落无原件的线索：增益
// 为零，但「有产出」的判断不受影响——映射否定空间也是进展，凭空线索不是。这是
// ybgfw/503 案例（docs 账本）在结算面的复现：只画否定空间的运行不许被判成干轮白跑。
func TestSettleGainCountsScopedNegativeNoteNotBareClue(t *testing.T) {
	h := newHarness(t, func(h *harness) {
		h.dispatchOverride = func(ctx context.Context, in model.Intent, runID string) {
			ev, err := h.store.AddEvidence(model.Evidence{Digest: strings.Repeat("b", 64)})
			if err != nil {
				t.Errorf("落原件：%v", err)
			}
			if _, err := h.store.AddFact(model.Fact{
				Kind: "note", Title: "被拦", Summary: "匿名访问被拒",
				SourceRunID: runID, IntentID: in.ID,
				AppliesTo:   &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
				Tags:        []string{model.ResultDenied},
				EvidenceIDs: []string{ev.ID},
			}); err != nil {
				t.Errorf("落否定 note：%v", err)
			}
			if _, err := h.store.AddFact(model.Fact{
				Kind: "note", Title: "线索", Summary: "可能有备份",
				SourceRunID: runID, IntentID: in.ID,
			}); err != nil {
				t.Errorf("落线索：%v", err)
			}
			h.svc.Finish(runID, in.ID, model.RunFailed, "harness 报告这一轮失败", executor.Result{}, 0)
		}
	})
	in := h.createIntent(t, "否定 note 与凭空线索")
	if _, err := h.svc.Start(in.ID, "", "", false, false, ""); err != nil {
		t.Fatal(err)
	}
	runID := waitChan(t, h.started, "dispatch")
	waitChan(t, h.stopped, "dispatch to return")
	run, ok := h.store.GetRun(runID)
	if !ok {
		t.Fatal("run missing")
	}
	if run.Settle == nil {
		t.Fatal("结算记录缺失")
	}
	if run.Settle.Gain != (model.SettleGain{Coverage: 1}) {
		t.Fatalf("运行增益 = %+v，want 仅 coverage=1（note 不计为事实，凭空线索不计任何分量）", run.Settle.Gain)
	}
	// 运行行 JSON 直接由 model.Run 序列化：增益必须在线上，分量名与结算记录一致。
	b, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"gain":{"facts":0,"capabilities":0,"access":0,"coverage":1}`) {
		t.Fatalf("运行行 JSON 缺增益或形状变了：%s", b)
	}
}

// 假设（推断）类在唯一的增益定义下与观察同类：增益的键只有一个出处——评估停手线
// 的证据集（internal/evalstop 的 AddFact），它按 kind 分类、不按断言形态过滤。把
// 假设排除出增益，得先改停手线的进度口径（本支线明令不改任何停手线条件），所以
// 这里钉住共用构造的真实口径：假设带作用域、结果标签与原件时计覆盖，两边一致；
// 将来改口径在构造处改一次，停手线与结算记录一起变。
func TestSettleGainFollowsTheStopLineKeysForHypotheses(t *testing.T) {
	h := newHarness(t, func(h *harness) {
		h.dispatchOverride = func(ctx context.Context, in model.Intent, runID string) {
			ev, err := h.store.AddEvidence(model.Evidence{Digest: strings.Repeat("c", 64)})
			if err != nil {
				t.Errorf("落原件：%v", err)
			}
			if _, err := h.store.AddFact(model.Fact{
				Kind: "note", Title: "疑似备份", Summary: "推断存在备份页",
				SourceRunID: runID, IntentID: in.ID, ClaimForm: model.ClaimFormHypothesis,
				AppliesTo:   &model.FactScope{Kind: model.ScopeEndpoint, Value: "/backup"},
				Tags:        []string{model.ResultDenied},
				EvidenceIDs: []string{ev.ID},
			}); err != nil {
				t.Errorf("落假设：%v", err)
			}
			h.svc.Finish(runID, in.ID, model.RunFailed, "harness 报告这一轮失败", executor.Result{}, 0)
		}
	})
	in := h.createIntent(t, "带原件的假设")
	if _, err := h.svc.Start(in.ID, "", "", false, false, ""); err != nil {
		t.Fatal(err)
	}
	runID := waitChan(t, h.started, "dispatch")
	waitChan(t, h.stopped, "dispatch to return")
	run, ok := h.store.GetRun(runID)
	if !ok {
		t.Fatal("run missing")
	}
	if run.Settle == nil || run.Settle.Gain != (model.SettleGain{Coverage: 1}) {
		t.Fatalf("运行增益 = %+v，want coverage=1（与停手线对同一事实的判定同口径）", run.Settle)
	}
}
