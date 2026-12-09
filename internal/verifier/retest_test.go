package verifier

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// 复测生命周期：结论经映射落成复核记录，台账行出状态；运行失败不落复核
// 记录；与复核共享同一把运行互斥；双发被台账状态机拒绝。
func TestRunRetestMapsVerdicts(t *testing.T) {
	cases := []struct {
		name         string
		artifact     string
		wantVerdict  string
		wantRowState string
	}{
		{"reproduced maps to pass", `{"status":"reproduced","note":"200 又出现了"}`, "pass", model.RetestReproduced},
		{"fixed maps to reject", `{"status":"fixed","note":"目标已下线"}`, "reject", model.RetestFixed},
		{"inconclusive maps to needs_evidence", `{"status":"inconclusive","note":"目标不可达"}`, "needs_evidence", model.RetestInconclusive},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, f, root := setup(t)
			ex := &stubExec{retestBody: tc.artifact}
			v := New(st, ex, root)
			row, err := v.RunRetest(context.Background(), f.ID)
			if err != nil {
				t.Fatal(err)
			}
			if row.Status != tc.wantRowState || row.RunID == "" {
				t.Fatalf("retest row = %+v", row)
			}
			reviews := st.Reviews(f.ID)
			if len(reviews) != 1 || reviews[0].Verdict != tc.wantVerdict {
				t.Fatalf("reviews = %+v, want verdict %s", reviews, tc.wantVerdict)
			}
			if !strings.Contains(reviews[0].Notes, "复测 "+row.ID) || !strings.Contains(reviews[0].Notes, "发起时断言 v") {
				t.Fatalf("review notes must trace the retest: %+v", reviews[0])
			}
			if reviews[0].VerifierRun != row.RunID {
				t.Fatalf("review must carry the retest run: %+v", reviews[0])
			}
		})
	}
}

// 结论绑定结论时刻的断言版本（store 拒绝绑过版本）；发起时的版本与变化标记
// 留在台账行与备注里。
func TestRunRetestRecordsAssertionChange(t *testing.T) {
	st, f, root := setup(t)
	ex := &stubExec{retestBody: `{"status":"reproduced","note":"仍可复现"}`}
	v := New(st, ex, root)
	// 复测运行期间断言变了：stubExec 的执行钩子在账本版本上打一下。
	ex.runHook = func() {
		if _, err := st.UpdateFact(f.ID, func(m *model.Fact) { m.Summary = "复测中途被改写" }); err != nil {
			t.Errorf("fixture update: %v", err)
		}
	}
	row, err := v.RunRetest(context.Background(), f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !row.AssertionChanged || row.AssertionVersion != f.ClaimVersion {
		t.Fatalf("row = %+v, want changed flag with the starting version", row)
	}
	reviews := st.Reviews(f.ID)
	if len(reviews) != 1 {
		t.Fatalf("reviews = %+v", reviews)
	}
	if !strings.Contains(reviews[0].Notes, "断言已变") {
		t.Fatalf("notes must flag the change: %+v", reviews[0])
	}
	current, _ := st.FactByID(f.ID)
	if reviews[0].ClaimVersion != current.ClaimVersion {
		t.Fatalf("review must bind the version observed at conclusion: %+v", reviews[0])
	}
}

// 运行未正常结束（S4 乙-4 的决定）：按「无法确认」收口——台账行出结论、
// 备注含原因、复核记录绑定本 run，且同一事实可以再次发起。防的失败：旧行为
// 把台账行留在进行中，与台账双发检查组合成「取消后永久不可重试」，唯一出口
// 是重启控制面。边界：只有控制面进程被杀才留进行中归重启收口。
func TestRunRetestFailedRunConcludesInconclusive(t *testing.T) {
	st, f, root := setup(t)
	ex := &stubExec{fail: true}
	v := New(st, ex, root)
	row, err := v.RunRetest(context.Background(), f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != model.RetestInconclusive {
		t.Fatalf("row = %+v, want inconclusive", row)
	}
	if !strings.Contains(row.Note, "没有正常结束") {
		t.Fatalf("note must carry the reason: %q", row.Note)
	}
	reviews := st.Reviews(f.ID)
	if len(reviews) != 1 || reviews[0].Verdict != "needs_evidence" {
		t.Fatalf("reviews = %+v, want needs_evidence", reviews)
	}
	// 收口后同一事实可以再次发起：台账状态机不再拒绝。
	if _, err := v.RunRetest(context.Background(), f.ID); err != nil {
		t.Fatalf("re-initiation after a concluded row refused: %v", err)
	}
}

// 项目停止（控制面登记给出 cause）同样按无法确认收口，备注含取消原因——取消
// 路径与超时路径是同一条收口（S4 乙-4）。登记走生产接线的 TrackRetest。
func TestRunRetestCanceledConcludesInconclusive(t *testing.T) {
	st, f, root := setup(t)
	ex := &stubExec{retestBody: `{"status":"reproduced","note":"本已跑通"}`}
	v := New(st, ex, root)
	v.TrackRetest = func(string, context.CancelFunc) func() string {
		return func() string { return model.CancelCauseRestart }
	}
	row, err := v.RunRetest(context.Background(), f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != model.RetestInconclusive {
		t.Fatalf("row = %+v, want inconclusive", row)
	}
	if !strings.Contains(row.Note, model.CancelCauseRestart) {
		t.Fatalf("note must carry the cancel cause: %q", row.Note)
	}
	reviews := st.Reviews(f.ID)
	if len(reviews) != 1 || reviews[0].Verdict != "needs_evidence" {
		t.Fatalf("reviews = %+v", reviews)
	}
}

// 发起接口答 202 之后、登记之前窗口关闭：取消快照已经跑过，扫不到这一条。
// 登记后的第二次核对（RetestGate）必须挡住它——不执行、走取消的同一条收口、
// 备注带拒绝原因。复现的是没有第二次核对的那一版：复测在窗口外照跑。
func TestRunRetestRefusedAfterRegistrationDoesNotExecute(t *testing.T) {
	st, f, root := setup(t)
	ex := &stubExec{retestBody: `{"status":"reproduced","note":"本已跑通"}`}
	v := New(st, ex, root)
	var order []string
	v.TrackRetest = func(string, context.CancelFunc) func() string {
		order = append(order, "register")
		return func() string { return "" }
	}
	v.RetestGate = func() error {
		order = append(order, "gate")
		return errors.New("运行窗口已关闭（下次开启 2026-12-09T09:00:00+08:00）")
	}

	row, err := v.RunRetest(context.Background(), f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(order, ",") != "register,gate" {
		t.Fatalf("order = %v, want the gate after the registration", order)
	}
	if ex.runs != 0 {
		t.Fatalf("the refused retest executed %d time(s)", ex.runs)
	}
	if row.Status != model.RetestInconclusive || !strings.Contains(row.Note, "运行窗口已关闭") {
		t.Fatalf("row = %+v, want inconclusive with the refusal in the note", row)
	}
	reviews := st.Reviews(f.ID)
	if len(reviews) != 1 || reviews[0].Verdict != "needs_evidence" {
		t.Fatalf("reviews = %+v", reviews)
	}
	run, ok := st.GetRun(row.RunID)
	if !ok || run.Status != model.RunCanceled || !strings.Contains(run.CancelCause, "运行窗口已关闭") {
		t.Fatalf("run row = %+v, want canceled with the refusal as cause", run)
	}
}

// 重启收口：进行中的复测按无法确认结案，理由进备注，复核记录绑定原运行。
func TestRestoreRetestsClosesInProgress(t *testing.T) {
	st, f, root := setup(t)
	v := New(st, nil, root)
	if _, err := v.Store.AddRetest(model.Retest{
		FactID: f.ID, AssertionVersion: f.ClaimVersion, Status: model.RetestInProgress, RunID: "r_9",
	}); err != nil {
		t.Fatal(err)
	}
	closed, err := v.RestoreRetests()
	if err != nil || closed != 1 {
		t.Fatalf("closed = %d err = %v", closed, err)
	}
	rows := st.Retests(f.ID)
	if len(rows) != 1 || rows[0].Status != model.RetestInconclusive {
		t.Fatalf("rows = %+v", rows)
	}
	reviews := st.Reviews(f.ID)
	if len(reviews) != 1 || reviews[0].Verdict != "needs_evidence" || reviews[0].VerifierRun != "r_9" {
		t.Fatalf("reviews = %+v", reviews)
	}
	if !strings.Contains(reviews[0].Notes, "重启") {
		t.Fatalf("notes must say why: %+v", reviews[0])
	}
}

// 与复核共享同一把运行互斥：复核在跑时复测被拒，反之亦然。
func TestRetestAndReviewShareTheMutex(t *testing.T) {
	st, f, root := setup(t)
	v := New(st, nil, root)
	if !v.claim(f.ID) {
		t.Fatal("fixture could not claim")
	}
	defer v.release(f.ID)
	if _, err := v.RunRetest(context.Background(), f.ID); err == nil || !strings.Contains(err.Error(), "复核中") && !strings.Contains(err.Error(), "正在复测") {
		t.Fatalf("retest while claimed = %v, want the busy error", err)
	}
	if err := v.Start(context.Background(), f.ID, nil); err == nil {
		t.Fatal("review while claimed must be refused too")
	}
}

// 台账双发：已有进行中的复测行时，发起被模块状态机拒绝（ErrRetestInProgress）。
func TestStartRetestRejectsDoubleStart(t *testing.T) {
	st, f, root := setup(t)
	v := New(st, nil, root)
	if _, err := v.Store.AddRetest(model.Retest{
		FactID: f.ID, AssertionVersion: f.ClaimVersion, Status: model.RetestInProgress,
	}); err != nil {
		t.Fatal(err)
	}
	err := v.StartRetest(context.Background(), f.ID, nil)
	if err == nil || !strings.Contains(err.Error(), "进行中的复测") {
		t.Fatalf("double start = %v, want ErrRetestInProgress", err)
	}
	if !strings.Contains(err.Error(), "rt_") {
		t.Fatalf("the refusal should name the in-flight retest: %v", err)
	}
}

// 资格不符走命名哨兵（S4 乙-5）：接口层用 errors.Is 判 409，不解析错误
// 文本——改一句文案就静默变 500 的那类问题。边界：哨兵文本本身保持原文，
// 操作员看到的仍是同一句原因。
func TestRunRetestAdmissionWrapsErrNotEligible(t *testing.T) {
	st, f, root := setup(t)
	v := New(st, nil, root)
	f2, err := st.AddFact(model.Fact{IntentID: f.IntentID, Kind: "note", Title: "不是漏洞"})
	if err != nil {
		t.Fatal(err)
	}
	err = v.RunRetestAdmission(context.Background(), f2.ID)
	if !errors.Is(err, ErrNotEligible) {
		t.Fatalf("err = %v, want ErrNotEligible", err)
	}
}

// 复测产物超过 1 MiB 上限（S4 丙-2）：按坏产物处理，无法确认收口——模型
// 写的文件不进无界内存。
func TestRunRetestOversizeArtifactConcludesInconclusive(t *testing.T) {
	st, f, root := setup(t)
	ex := &stubExec{retestBody: strings.Repeat("A", (1<<20)+16)}
	v := New(st, ex, root)
	row, err := v.RunRetest(context.Background(), f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != model.RetestInconclusive {
		t.Fatalf("row = %+v, want inconclusive", row)
	}
}

// 对抗（review-supervisor-fixes）：202 的异步路径上第二道闸才拒绝——同步半段
// （RunRetestAdmission）不查闸，闸在登记之后。后台的 RunRetest 必须自己收口：
// 台账行按无法确认结案且备注带拒绝原因、运行行取消带同一原因、复核记录绑定、
// 互斥释放（随后的再次发起不再被 ErrBusy 挡）、不留 in_progress 行。
func TestStartRetestAsyncGateRefusalSettlesEverything(t *testing.T) {
	st, f, root := setup(t)
	ex := &stubExec{retestBody: `{"status":"reproduced","note":"本已跑通"}`}
	v := New(st, ex, root)
	v.RetestGate = func() error {
		return errors.New("运行窗口已关闭（下次开启 2026-12-10T09:00:00+08:00）")
	}
	if err := v.StartRetest(context.Background(), f.ID, nil); err != nil {
		t.Fatalf("async admission must pass (the gate is the second check): %v", err)
	}
	var row model.Retest
	deadline := time.Now().Add(5 * time.Second)
	for {
		rows := st.Retests(f.ID)
		if len(rows) == 1 && rows[0].Status != model.RetestInProgress {
			row = rows[0]
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the refused retest never settled: rows = %+v", st.Retests(f.ID))
		}
		time.Sleep(5 * time.Millisecond)
	}
	if row.Status != model.RetestInconclusive || !strings.Contains(row.Note, "运行窗口已关闭") {
		t.Fatalf("row = %+v, want inconclusive carrying the refusal", row)
	}
	if ex.runs != 0 {
		t.Fatalf("the refused retest executed %d turn(s)", ex.runs)
	}
	run, ok := st.GetRun(row.RunID)
	if !ok || run.Status != model.RunCanceled || !strings.Contains(run.CancelCause, "运行窗口已关闭") {
		t.Fatalf("run row = %+v, want canceled with the refusal as cause", run)
	}
	reviews := st.Reviews(f.ID)
	if len(reviews) != 1 || reviews[0].Verdict != "needs_evidence" {
		t.Fatalf("reviews = %+v, want the bound needs_evidence record", reviews)
	}
	// 互斥已释放：同一条事实可以再次发起（此前拒绝路径若不释放会 ErrBusy）。
	v.RetestGate = nil
	again, err := v.RunRetest(context.Background(), f.ID)
	if err != nil {
		t.Fatalf("a fresh retest after the refusal = %v, want the mutex released", err)
	}
	if again.Status != model.RetestReproduced {
		t.Fatalf("fresh retest = %+v, want reproduced", again)
	}
}
