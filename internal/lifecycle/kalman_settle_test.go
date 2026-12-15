package lifecycle

// 卡尔曼支线工单 01：结算记录与结束类别。
//
// 复现的真实失败（docs 账本聚合）：开发账本 11 个意图运行里 9 个记为失败、失败原文
// 相同，而这 9 个全都落了事实；到达指挥官的只有一句通用失败原因，它得自己翻运行、
// 读事实才知道这次是白跑还是已有结果。运行行写入终态的同一笔结算里，把「它留下了
// 什么」机械地记在运行行上；结束类别读时由运行状态与这份记录推出，不落库。
//
// 边界：意图的状态、停止字段与失败原因的映射一条不改（SettleIntentForRun 原样）；
// 旧运行行没有这份记录，读作「没有结算记录」，不是全零。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/kalman"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// 运行报失败而账本落了事实：结算记录记下产出，结束类别是 failed_with_output。
// 结算映射不变：意图回待派发，失败原因照旧写在 StoppedReason，没有人替谁停手。
func TestFailedRunWithFactsSettlesAsFailedWithOutput(t *testing.T) {
	h := newHarness(t, func(h *harness) {
		h.dispatchOverride = func(ctx context.Context, in model.Intent, runID string) {
			// 入账先于运行结算：事实带着来源运行入库，结算才读得到。
			if _, err := h.store.AddFact(model.Fact{
				Kind: "host", Title: "10.0.0.1", Summary: "内网可达",
				SourceRunID: runID, IntentID: in.ID,
			}); err != nil {
				t.Errorf("落事实：%v", err)
			}
			h.svc.Finish(runID, in.ID, model.RunFailed, "harness 报告这一轮失败", executor.Result{}, 0)
		}
	})
	in := h.createIntent(t, "失败但有产出")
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
		t.Fatal("结算记录没有随终态写入")
	}
	if run.Settle.Facts != 1 || run.Settle.Notes != 0 {
		t.Fatalf("结算记录 = %+v，want facts=1 notes=0", run.Settle)
	}
	if got := kalman.Category(run); got != kalman.CategoryFailedWithOutput {
		t.Fatalf("结束类别 = %q，want failed_with_output", got)
	}
	// 运行列表接口直接序列化运行行：记录必须在 JSON 上。
	b, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"settle":{`) || !strings.Contains(string(b), `"facts":1`) {
		t.Fatalf("运行行 JSON 缺结算记录：%s", b)
	}
	got, _ := h.store.GetIntent(in.ID)
	if got.Status != model.StatusPending || got.StoppedBy != "" ||
		got.StoppedReason != "运行失败：harness 报告这一轮失败" {
		t.Fatalf("失败结算改了映射：status=%s stopped_by=%q reason=%q", got.Status, got.StoppedBy, got.StoppedReason)
	}
	if got.Attempts != 1 {
		t.Fatalf("失败不退尝试次数：attempts = %d", got.Attempts)
	}
}

// 运行完成且没有落下任何事实：类别是 completed_silent，意图照旧落 done。
// 边界：零产出是一条记录（全零），不是「没有记录」——nil 只留给没走过结算的行。
func TestCompletedSilentRunSettlesDone(t *testing.T) {
	h := newHarness(t, func(h *harness) {
		h.dispatchOverride = func(ctx context.Context, in model.Intent, runID string) {
			h.svc.Finish(runID, in.ID, model.RunDone, "completed", executor.Result{Events: 2}, 0)
		}
	})
	in := h.createIntent(t, "完成但无产出")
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
	if run.Settle == nil || run.Settle.Facts != 0 || run.Settle.Notes != 0 {
		t.Fatalf("结算记录 = %+v，want 一条全零记录", run.Settle)
	}
	if got := kalman.Category(run); got != kalman.CategoryCompletedSilent {
		t.Fatalf("结束类别 = %q，want completed_silent", got)
	}
	got, _ := h.store.GetIntent(in.ID)
	if got.Status != model.StatusDone || got.StoppedBy != "" || got.StoppedReason != "" {
		t.Fatalf("完成结算改了映射：status=%s stopped_by=%q reason=%q", got.Status, got.StoppedBy, got.StoppedReason)
	}
}

// 「有产出」指有任何事实落账：只落带可校验原件的否定 note、只落声明了不存在原件的
// 线索，都算有产出；证据两计数按声明的原件机械可证地记。
//
// 「声明的原件不存在」按账本的真实形态取信号：声明里的文件解析不到时，declare 把
// 它作为 model.RefFile 引用留在事实的 Refs 上（internal/ledger/declare.go 的
// evidenceMissing 路径，「文件不存在（已作为引用保留）」），事实照常落账，运行行多
// 一条告警。证据 id 那条路走不到：事实的 EvidenceIDs 是结算挂上的权威集合，引用 id
// 不在账本里只能来自手改或导入的账本，真实写入路径产不出这种行。
func TestNotesAndCluesCountAsOutputWithEvidenceCounts(t *testing.T) {
	h := newHarness(t, func(h *harness) {
		h.dispatchOverride = func(ctx context.Context, in model.Intent, runID string) {
			ev, err := h.store.AddEvidence(model.Evidence{Digest: strings.Repeat("a", 64)})
			if err != nil {
				t.Errorf("落原件：%v", err)
			}
			if _, err := h.store.AddFact(model.Fact{
				Kind: "note", Title: "被拦", Summary: "80 端口被 WAF 拦",
				SourceRunID: runID, IntentID: in.ID, EvidenceIDs: []string{ev.ID},
			}); err != nil {
				t.Errorf("落 note：%v", err)
			}
			// 无原件的线索：点名过的文件不在账本里，以 file 引用保留。
			if _, err := h.store.AddFact(model.Fact{
				Kind: "note", Title: "线索", Summary: "可能有备份",
				SourceRunID: runID, IntentID: in.ID,
				Refs: []model.Ref{{Scheme: model.RefFile, Locator: "raw/backup.html"}},
			}); err != nil {
				t.Errorf("落线索：%v", err)
			}
			h.svc.Finish(runID, in.ID, model.RunFailed, "harness 报告这一轮失败", executor.Result{}, 0)
		}
	})
	in := h.createIntent(t, "只有否定 note 与线索")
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
	if run.Settle.Facts != 0 || run.Settle.Notes != 2 {
		t.Fatalf("产出计数 = %+v，want facts=0 notes=2", run.Settle)
	}
	if run.Settle.VerifiedEvidence != 1 || run.Settle.MissingEvidence != 1 {
		t.Fatalf("证据计数 = %+v，want verified=1 missing=1", run.Settle)
	}
	if got := kalman.Category(run); got != kalman.CategoryFailedWithOutput {
		t.Fatalf("结束类别 = %q，want failed_with_output", got)
	}
}

// 前提在运行期间被更正：进结算记录的前提漂移；结算之后才更正：不进——记录写一次
// 不动，冻结的是结算当时的事实；之后的差异仍由读时的 premise_changed 负责（board
// 已有自己的用例），不回写记录。
func TestPremiseDriftEntersRecordOnlyForCorrectionsDuringTheRun(t *testing.T) {
	mount := func(t *testing.T, h *harness) (model.Intent, string) {
		t.Helper()
		f, err := h.store.AddFact(model.Fact{Kind: "host", Title: "旧结论", Summary: "旧结论"})
		if err != nil {
			t.Fatal(err)
		}
		in, err := h.store.CreateIntent(model.Intent{Title: "立在旧结论上", FromFactIDs: []string{f.ID}})
		if err != nil {
			t.Fatal(err)
		}
		return in, f.ID
	}

	// 阶段一：派发时冻结断言 v1，运行期间被更正成 v2 —— 进记录。
	t.Run("运行期间更正", func(t *testing.T) {
		h := newHarness(t, func(h *harness) {
			h.dispatchOverride = func(ctx context.Context, in model.Intent, runID string) {
				if _, err := h.store.UpdateFact(in.FromFactIDs[0], func(f *model.Fact) {
					f.Summary = "更正后的结论"
				}); err != nil {
					t.Errorf("更正前提：%v", err)
				}
				h.svc.Finish(runID, in.ID, model.RunDone, "completed", executor.Result{}, 0)
			}
		})
		in, premise := mount(t, h)
		h.planPremises = map[string]uint64{premise: 1}
		if _, err := h.svc.Start(in.ID, "", "", false, false, ""); err != nil {
			t.Fatal(err)
		}
		runID := waitChan(t, h.started, "dispatch")
		waitChan(t, h.stopped, "dispatch to return")
		run, _ := h.store.GetRun(runID)
		if run.Settle == nil {
			t.Fatal("结算记录缺失")
		}
		if len(run.Settle.PremiseDrift) != 1 {
			t.Fatalf("前提漂移 = %+v，want 1 条", run.Settle.PremiseDrift)
		}
		d := run.Settle.PremiseDrift[0]
		if d.FactID != premise || d.From != 1 || d.To != 2 {
			t.Fatalf("漂移条目 = %+v，want %s from 1 to 2", d, premise)
		}
	})

	// 阶段二：结算之后才更正 —— 不进记录，记录保持结算当时的样子。
	t.Run("结算之后更正", func(t *testing.T) {
		h := newHarness(t, func(h *harness) {
			h.dispatchOverride = func(ctx context.Context, in model.Intent, runID string) {
				h.svc.Finish(runID, in.ID, model.RunDone, "completed", executor.Result{}, 0)
			}
		})
		in, premise := mount(t, h)
		h.planPremises = map[string]uint64{premise: 1}
		if _, err := h.svc.Start(in.ID, "", "", false, false, ""); err != nil {
			t.Fatal(err)
		}
		runID := waitChan(t, h.started, "dispatch")
		waitChan(t, h.stopped, "dispatch to return")
		if _, err := h.store.UpdateFact(premise, func(f *model.Fact) {
			f.Summary = "结算之后才改的结论"
		}); err != nil {
			t.Fatal(err)
		}
		run, _ := h.store.GetRun(runID)
		if run.Settle == nil {
			t.Fatal("结算记录缺失")
		}
		if len(run.Settle.PremiseDrift) != 0 {
			t.Fatalf("结算之后的更正进了记录：%+v", run.Settle.PremiseDrift)
		}
		if current, _ := h.store.FactByID(premise); current.ClaimVersion != 2 {
			t.Fatalf("更正本身没有发生：claim_version = %d", current.ClaimVersion)
		}
	})
}

// 结算不变性：完成、失败、取消三种结算里，意图状态、停止字段与运行行的结束原文与
// 既有映射逐字相同——结算记录是附加件，不许在它写进去的同时顺手改任何既有字段。
func TestSettlementKeepsIntentAndRunOutcomeLiteral(t *testing.T) {
	settle := func(t *testing.T, configure func(*harness)) (model.Intent, model.Run, model.Intent) {
		t.Helper()
		h := newHarness(t, configure)
		in := h.createIntent(t, "结算不变性")
		if _, err := h.svc.Start(in.ID, "", "", false, false, ""); err != nil {
			t.Fatal(err)
		}
		runID := waitChan(t, h.started, "dispatch")
		waitChan(t, h.stopped, "dispatch to return")
		waitFor(t, "结算落定", func() bool {
			got, _ := h.store.GetIntent(in.ID)
			return got.Status != model.StatusRunning
		})
		got, _ := h.store.GetIntent(in.ID)
		run, _ := h.store.GetRun(runID)
		return in, run, got
	}

	t.Run("完成", func(t *testing.T) {
		_, run, got := settle(t, func(h *harness) {
			h.dispatchOverride = func(ctx context.Context, in model.Intent, runID string) {
				h.svc.Finish(runID, in.ID, model.RunDone, "completed", executor.Result{}, 0)
			}
		})
		if got.Status != model.StatusDone || got.StoppedBy != "" || got.StoppedReason != "" || got.Attempts != 1 {
			t.Fatalf("完成结算 = %+v", got)
		}
		if run.Status != model.RunDone || run.ExitReason != "completed" || run.StopReason != "" || run.CancelCause != "" {
			t.Fatalf("完成运行行 = %+v", run)
		}
	})

	t.Run("失败", func(t *testing.T) {
		_, run, got := settle(t, func(h *harness) {
			h.dispatchOverride = func(ctx context.Context, in model.Intent, runID string) {
				h.svc.Finish(runID, in.ID, model.RunFailed, "harness 报告这一轮失败",
					executor.Result{StopReason: "error"}, 0)
			}
		})
		if got.Status != model.StatusPending || got.StoppedBy != "" ||
			got.StoppedReason != "运行失败：harness 报告这一轮失败" || got.Attempts != 1 {
			t.Fatalf("失败结算 = %+v", got)
		}
		if run.Status != model.RunFailed || run.ExitReason != "harness 报告这一轮失败" || run.StopReason != "error" || run.CancelCause != "" {
			t.Fatalf("失败运行行 = %+v", run)
		}
	})

	t.Run("取消", func(t *testing.T) {
		h := newHarness(t)
		in := h.createIntent(t, "结算不变性")
		runID, err := h.svc.Start(in.ID, "", "", false, false, "")
		if err != nil {
			t.Fatal(err)
		}
		waitChan(t, h.started, "dispatch")
		if err := h.svc.CancelRun(runID); err != nil {
			t.Fatal(err)
		}
		waitChan(t, h.stopped, "dispatch to stop")
		waitFor(t, "结算落定", func() bool {
			got, _ := h.store.GetIntent(in.ID)
			return got.Status != model.StatusRunning
		})
		got, _ := h.store.GetIntent(in.ID)
		run, _ := h.store.GetRun(runID)
		// 人工取消落停放、记操作员、退回尝试次数；运行行带结构化原因与取消原文。
		if got.Status != model.StatusParked || got.StoppedBy != model.StopActorOperator || got.Attempts != 0 {
			t.Fatalf("取消结算 = %+v", got)
		}
		if run.Status != model.RunCanceled || run.ExitReason != "已取消" || run.CancelCause != model.CancelCauseOperator {
			t.Fatalf("取消运行行 = %+v", run)
		}
		// 取消的运行也走过结算：有记录，类别是 canceled，与产出无关。
		if run.Settle == nil {
			t.Fatal("取消的运行没有结算记录")
		}
		if cat := kalman.Category(run); cat != kalman.CategoryCanceled {
			t.Fatalf("取消类别 = %q，want canceled", cat)
		}
	})
}

// 旧运行行没有结算记录：读作「没有结算记录」（nil），不是全零；结束类别为空。
// 结算记录只在 Finish 的结算里生成，不经它写入终态的行（这里是重启对账收敛出的
// 取消行）保持没有记录，读者不会把「没结算过」读成「结算过、产出为零」。
func TestLegacyRunWithoutSettleRecordReadsMissing(t *testing.T) {
	h := newHarness(t)
	in := h.createIntent(t, "旧运行行")
	run, err := h.store.AddRun(model.Run{IntentID: in.ID})
	if err != nil {
		t.Fatal(err)
	}
	ended := time.Now()
	if _, err := h.store.UpdateRun(run.ID, func(r *model.Run) {
		r.Status = model.RunFailed
		r.EndedAt = &ended
		r.ExitReason = "harness 报告这一轮失败"
	}); err != nil {
		t.Fatal(err)
	}
	got, ok := h.store.GetRun(run.ID)
	if !ok {
		t.Fatal("run missing")
	}
	if got.Settle != nil {
		t.Fatalf("旧运行行被读成全零记录：%+v", got.Settle)
	}
	if cat := kalman.Category(got); cat != "" {
		t.Fatalf("旧运行行的结束类别 = %q，want 空", cat)
	}
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"settle"`) {
		t.Fatalf("旧运行行 JSON 出现 settle：%s", b)
	}
}

// 读出的运行行脱离结算记录里的切片：改读到的漂移条目，账本里的行不动。
// 复现的失败（补 detachRun 的记录克隆之前）：GetRun/Runs 只复制了切片头，读侧改
// 一个条目就写到账本的底层数组上，冻结语义（写一次之后不动）被读者破坏。
func TestRunReadsDetachSettleRecordSlices(t *testing.T) {
	h := newHarness(t, func(h *harness) {
		h.dispatchOverride = func(ctx context.Context, in model.Intent, runID string) {
			if _, err := h.store.UpdateFact(in.FromFactIDs[0], func(f *model.Fact) {
				f.Summary = "更正后的结论"
			}); err != nil {
				t.Errorf("更正前提：%v", err)
			}
			h.svc.Finish(runID, in.ID, model.RunDone, "completed", executor.Result{}, 0)
		}
	})
	in, premise := func(t *testing.T, h *harness) (model.Intent, string) {
		t.Helper()
		f, err := h.store.AddFact(model.Fact{Kind: "host", Title: "旧结论", Summary: "旧结论"})
		if err != nil {
			t.Fatal(err)
		}
		in2, err := h.store.CreateIntent(model.Intent{Title: "立在旧结论上", FromFactIDs: []string{f.ID}})
		if err != nil {
			t.Fatal(err)
		}
		return in2, f.ID
	}(t, h)
	h.planPremises = map[string]uint64{premise: 1}
	if _, err := h.svc.Start(in.ID, "", "", false, false, ""); err != nil {
		t.Fatal(err)
	}
	runID := waitChan(t, h.started, "dispatch")
	waitChan(t, h.stopped, "dispatch to return")

	first, _ := h.store.GetRun(runID)
	if first.Settle == nil || len(first.Settle.PremiseDrift) != 1 {
		t.Fatalf("结算记录 = %+v，want 一条前提漂移", first.Settle)
	}
	first.Settle.PremiseDrift[0].To = 99
	first.Settle.PremiseDrift = append(first.Settle.PremiseDrift, model.PremiseDrift{FactID: "f_extra", From: 1, To: 1})
	second, _ := h.store.GetRun(runID)
	if len(second.Settle.PremiseDrift) != 1 || second.Settle.PremiseDrift[0].To != 2 {
		t.Fatalf("读侧的改动写进了账本：%+v", second.Settle.PremiseDrift)
	}
}
