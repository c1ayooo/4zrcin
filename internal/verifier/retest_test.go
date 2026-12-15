package verifier

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/evidence"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// retestExec stands in for the harness on a retest: it writes retest.json (or
// not), can fail, can block until the control plane cancels, and counts the
// turns it was asked to run.
type retestExec struct {
	body    string // written to retest.json, empty means "writes nothing"
	fail    bool
	block   bool          // waits for ctx to be canceled, then reports the context error
	release chan struct{} // when set, the turn waits here (or for the cancel)
	runs    int
	hook    func() // called at the start of every turn
	lastReq executor.Request
}

func (e *retestExec) Name() string { return "retest-stub" }

func (e *retestExec) Run(ctx context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
	e.runs++
	e.lastReq = req
	if e.hook != nil {
		e.hook()
	}
	if e.fail {
		return executor.Result{ExitCode: 1, Output: "boom"}, nil
	}
	if e.block {
		<-ctx.Done()
		return executor.Result{}, ctx.Err()
	}
	if e.release != nil {
		select {
		case <-e.release:
		case <-ctx.Done():
			return executor.Result{}, ctx.Err()
		}
	}
	if e.body != "" {
		if err := os.WriteFile(filepath.Join(req.WorkDir, RetestVerdictPath), []byte(e.body), 0o644); err != nil {
			return executor.Result{ExitCode: 1}, err
		}
	}
	return executor.Result{ExitCode: 0, Events: 3}, nil
}

// 复测生命周期：结论经映射落成复核记录，台账行出状态。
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
			ex := &retestExec{body: tc.artifact}
			v := New(st, ex, root)
			row, err := v.RunRetest(context.Background(), f.ID)
			if err != nil {
				t.Fatal(err)
			}
			if row.Status != tc.wantRowState || row.RunID == "" || row.FinishedAt == nil {
				t.Fatalf("retest row = %+v", row)
			}
			if row.AssertionVersion != f.ClaimVersion || row.AssertionChanged {
				t.Fatalf("the row must bind the assertion version it started on: %+v", row)
			}
			// The run is a purpose=retest turn in the intent's own retest directory,
			// with the artifact contract in its brief.
			if ex.lastReq.Purpose != "retest" || ex.runs != 1 {
				t.Fatalf("request = %+v runs=%d", ex.lastReq, ex.runs)
			}
			if want := filepath.Join(root, f.IntentID, ".retest", f.ID); !strings.HasPrefix(ex.lastReq.WorkDir, want) {
				t.Fatalf("work dir = %s, want under %s", ex.lastReq.WorkDir, want)
			}
			run, ok := st.GetRun(row.RunID)
			if !ok || run.Status != model.RunDone || run.Purpose != "retest" || run.IntentID != f.IntentID {
				t.Fatalf("run row = %+v ok=%v, want a done retest run of the fact's intent", run, ok)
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
			// 台账是这条结论的读侧：按事实取、最新在前。
			if rows := st.Retests(f.ID); len(rows) != 1 || rows[0].ID != row.ID {
				t.Fatalf("ledger rows = %+v", rows)
			}
		})
	}
}

// 结论绑定结论时刻的断言版本（store 拒绝绑过版本）；发起时的版本与变化标记
// 留在台账行与备注里。
func TestRunRetestRecordsAssertionChange(t *testing.T) {
	st, f, root := setup(t)
	ex := &retestExec{body: `{"status":"reproduced","note":"仍可复现"}`}
	v := New(st, ex, root)
	// 复测运行期间断言变了：stub 的执行钩子在账本版本上打一下。
	ex.hook = func() {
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

// 运行未正常结束：按「无法确认」收口——台账行出结论、备注含原因、复核记录
// 绑定本 run，且同一事实可以再次发起。防的失败：旧行为把台账行留在进行中，
// 与台账双发检查组合成「取消后永久不可重试」，唯一出口是重启控制面。边界：
// 只有控制面进程被杀才留进行中归重启收口。
func TestRunRetestFailedRunConcludesInconclusive(t *testing.T) {
	st, f, root := setup(t)
	ex := &retestExec{fail: true}
	v := New(st, ex, root)
	row, err := v.RunRetest(context.Background(), f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != model.RetestInconclusive {
		t.Fatalf("row = %+v, want inconclusive", row)
	}
	if !strings.Contains(row.Note, "没有正常结束") || !strings.Contains(row.Note, "boom") {
		t.Fatalf("note must carry the reason: %q", row.Note)
	}
	reviews := st.Reviews(f.ID)
	if len(reviews) != 1 || reviews[0].Verdict != "needs_evidence" {
		t.Fatalf("reviews = %+v, want needs_evidence", reviews)
	}
	if run, ok := st.GetRun(row.RunID); !ok || run.Status != model.RunFailed {
		t.Fatalf("run row = %+v ok=%v, want failed", run, ok)
	}
	// 收口后同一事实可以再次发起：互斥已释放，台账状态机不再拒绝。
	ex.fail = false
	again, err := v.RunRetest(context.Background(), f.ID)
	if err != nil {
		t.Fatalf("re-initiation after a concluded row refused: %v", err)
	}
	if again.Status != model.RetestInconclusive || !strings.Contains(again.Note, "没有给出可用结论") {
		t.Fatalf("a run that wrote no artifact concludes from the missing artifact: %+v", again)
	}
}

// 项目暂停（控制台登记给出 cause）同样按无法确认收口，备注含取消原因——取消
// 路径与失败路径是同一条收口。登记走生产接线的 TrackRetest。
func TestRunRetestCanceledConcludesInconclusive(t *testing.T) {
	st, f, root := setup(t)
	ex := &retestExec{body: `{"status":"reproduced","note":"本已跑通"}`}
	v := New(st, ex, root)
	v.TrackRetest = func(string, context.CancelFunc) func() string {
		return func() string { return model.CancelCauseRestart }
	}
	row, err := v.RunRetest(context.Background(), f.ID)
	if err != nil {
		t.Fatal(err)
	}
	// 控制面说这次运行被停止：哪怕回合跑完、产物写着 reproduced，也不采信。
	if ex.runs != 1 {
		t.Fatalf("runs = %d, want the one turn the stop caught", ex.runs)
	}
	if row.Status != model.RetestInconclusive {
		t.Fatalf("row = %+v, want inconclusive", row)
	}
	if !strings.Contains(row.Note, model.CancelCauseRestart) {
		t.Fatalf("note must carry the cancel cause: %q", row.Note)
	}
	reviews := st.Reviews(f.ID)
	if len(reviews) != 1 || reviews[0].Verdict != "needs_evidence" || reviews[0].VerifierRun != row.RunID {
		t.Fatalf("reviews = %+v, want the bound record", reviews)
	}
	if run, ok := st.GetRun(row.RunID); !ok || run.Status != model.RunCanceled || run.CancelCause != model.CancelCauseRestart {
		t.Fatalf("run row = %+v, want canceled with the cause", run)
	}
}

// 发起接口答 202 之后、登记之前项目暂停：取消快照已经跑过，扫不到这一条。
// 登记处的那道判定必须挡住它——不执行、走取消的同一条收口、备注带原因。
// 复现的是登记不拒绝的那一版：复测在暂停之后照跑。
func TestRunRetestRefusedAtRegistrationDoesNotExecute(t *testing.T) {
	st, f, root := setup(t)
	ex := &retestExec{body: `{"status":"reproduced","note":"本已跑通"}`}
	v := New(st, ex, root)
	v.TrackRetest = func(_ string, cancel context.CancelFunc) func() string {
		cancel()
		return func() string { return model.CancelCausePause }
	}

	row, err := v.RunRetest(context.Background(), f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ex.runs != 0 {
		t.Fatalf("the refused retest executed %d time(s)", ex.runs)
	}
	if row.Status != model.RetestInconclusive || !strings.Contains(row.Note, model.CancelCausePause) {
		t.Fatalf("row = %+v, want inconclusive with the refusal in the note", row)
	}
	reviews := st.Reviews(f.ID)
	if len(reviews) != 1 || reviews[0].Verdict != "needs_evidence" {
		t.Fatalf("reviews = %+v", reviews)
	}
	run, ok := st.GetRun(row.RunID)
	if !ok || run.Status != model.RunCanceled || run.CancelCause != model.CancelCausePause {
		t.Fatalf("run row = %+v, want canceled with the refusal as cause", run)
	}
	if run.QueueMS == nil || run.ExecutionMS != nil {
		t.Fatalf("a retest canceled before it executed keeps queue time and no execution time: %+v", run)
	}
}

// 执行超时也是「无法确认」收口：运行行落败、原因写明超时上限。
func TestRunRetestTimedOutConcludesInconclusive(t *testing.T) {
	st, f, root := setup(t)
	ex := &retestExec{block: true}
	v := New(st, ex, root)
	v.Timeout = 30 * time.Millisecond
	row, err := v.RunRetest(context.Background(), f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != model.RetestInconclusive || !strings.Contains(row.Note, "复测超时") {
		t.Fatalf("row = %+v, want an inconclusive note naming the timeout", row)
	}
	if run, ok := st.GetRun(row.RunID); !ok || run.Status != model.RunFailed || !strings.Contains(run.ExitReason, "复测超时") {
		t.Fatalf("run row = %+v ok=%v, want failed on the timeout", run, ok)
	}
}

// 宣称的证据通不过完整性校验：保全字节已不是登记时的那份，把它交给模型等于
// 请它把篡改洗成结论。不执行，运行行落败并写明原因，台账行按无法确认收口，
// 复核记录把缺口留档（与复核同一条规则）。
func TestRunRetestRefusesTamperedEvidenceWithoutRunning(t *testing.T) {
	st, f, root := setup(t)
	src := filepath.Join(root, "in_1", "original.txt")
	if err := os.WriteFile(src, []byte("original proof bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	proof, err := evidence.Preserve(root, src)
	if err != nil {
		t.Fatal(err)
	}
	ev, err := st.AddEvidence(model.Evidence{
		IntentID: "in_1", URI: proof.URI, Digest: proof.Digest, Size: proof.Size,
		Name: "original.txt", SourceURI: "in_1/original.txt",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateFact(f.ID, func(m *model.Fact) { m.EvidenceIDs = []string{ev.ID} }); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, proof.URI), []byte("tampered bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	ex := &retestExec{body: `{"status":"reproduced","note":"n"}`}
	v := New(st, ex, root)
	row, err := v.RunRetest(context.Background(), f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if ex.runs != 0 {
		t.Fatalf("a retest over tampered evidence ran %d turn(s)", ex.runs)
	}
	if row.Status != model.RetestInconclusive || !strings.Contains(row.Note, "复测未执行") {
		t.Fatalf("row = %+v, want an inconclusive note saying it did not run", row)
	}
	reviews := st.Reviews(f.ID)
	if len(reviews) != 1 || reviews[0].Verdict != "needs_evidence" {
		t.Fatalf("reviews = %+v, want the gap on record", reviews)
	}
	run, ok := st.GetRun(row.RunID)
	if !ok || run.Status != model.RunFailed || !strings.Contains(run.ExitReason, "摘要不一致") {
		t.Fatalf("run row = %+v ok=%v, want failed naming the digest conflict", run, ok)
	}
}

// 重启收口：进行中的复测按无法确认结案，理由进备注，复核记录绑定原运行。
func TestRestoreRetestsClosesInProgress(t *testing.T) {
	st, f, root := setup(t)
	v := New(st, nil, root)
	if _, err := st.AddRetest(model.Retest{
		FactID: f.ID, AssertionVersion: f.ClaimVersion, Status: model.RetestInProgress, RunID: "r_9",
	}); err != nil {
		t.Fatal(err)
	}
	closed, err := v.RestoreRetests()
	if err != nil || closed != 1 {
		t.Fatalf("closed = %d err = %v", closed, err)
	}
	rows := st.Retests(f.ID)
	if len(rows) != 1 || rows[0].Status != model.RetestInconclusive || rows[0].FinishedAt == nil || rows[0].RunID != "r_9" {
		t.Fatalf("rows = %+v", rows)
	}
	reviews := st.Reviews(f.ID)
	if len(reviews) != 1 || reviews[0].Verdict != "needs_evidence" || reviews[0].VerifierRun != "r_9" {
		t.Fatalf("reviews = %+v", reviews)
	}
	if !strings.Contains(reviews[0].Notes, "重启") {
		t.Fatalf("notes must say why: %+v", reviews[0])
	}
	// 幂等：已结案的行不再动。
	if again, err := v.RestoreRetests(); err != nil || again != 0 {
		t.Fatalf("second sweep closed %d err = %v, want 0", again, err)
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
	if _, err := v.RunRetest(context.Background(), f.ID); !errors.Is(err, ErrBusy) {
		t.Fatalf("retest while claimed = %v, want ErrBusy", err)
	}
	if err := v.StartRetest(context.Background(), f.ID, nil); !errors.Is(err, ErrBusy) {
		t.Fatalf("async retest while claimed = %v, want ErrBusy", err)
	}
	if err := v.Start(context.Background(), f.ID, nil); err == nil {
		t.Fatal("review while claimed must be refused too")
	}
}

// 台账双发：已有进行中的复测行时，发起被模块状态机拒绝（ErrRetestInProgress），
// 错误点名进行中那条的编号；一条已出结论的行不挡下一次。
func TestStartRetestRejectsDoubleStart(t *testing.T) {
	st, f, root := setup(t)
	ex := &retestExec{body: `{"status":"reproduced","note":"n"}`, release: make(chan struct{})}
	v := New(st, ex, root)
	if err := v.StartRetest(context.Background(), f.ID, nil); err != nil {
		t.Fatal(err)
	}
	waitForRetests(t, st, f.ID, func(rows []model.Retest) bool {
		return len(rows) == 1 && rows[0].Status == model.RetestInProgress
	})
	err := v.StartRetest(context.Background(), f.ID, nil)
	if !errors.Is(err, ErrRetestInProgress) || !strings.Contains(err.Error(), "rt_") {
		t.Fatalf("double start = %v, want ErrRetestInProgress naming the in-flight retest", err)
	}
	close(ex.release)
	waitForRetests(t, st, f.ID, func(rows []model.Retest) bool {
		return len(rows) == 1 && rows[0].Status == model.RetestReproduced
	})
	// 4z: the claim is released after the row concludes, and the next start
	// needs the claim: reading it in between refused the start as busy.
	waitRetestReleased(t, v, f.ID)
	if err := v.StartRetest(context.Background(), f.ID, nil); err != nil {
		t.Fatalf("a concluded row must not block a new retest: %v", err)
	}
	// 4z: the second retest runs on in the background. Ending the test on its
	// in-progress row left it writing into the case tree while TempDir's
	// cleanup ran, which failed the test with "directory not empty".
	waitForRetests(t, st, f.ID, func(rows []model.Retest) bool {
		return len(rows) == 2 && rows[0].Status != model.RetestInProgress && rows[1].Status != model.RetestInProgress
	})
	waitRetestReleased(t, v, f.ID)
}

// 重启遗留：台账里留着进行中的行而没有运行在跑，发起同样被拒并点名它——
// 否则第二条进行中的行会让「哪条是当前复测」没有答案。
func TestStartRetestRejectsALedgerRowLeftInProgress(t *testing.T) {
	st, f, root := setup(t)
	ex := &retestExec{body: `{"status":"reproduced","note":"n"}`}
	v := New(st, ex, root)
	if _, err := st.AddRetest(model.Retest{
		ID: "rt_orphan", FactID: f.ID, AssertionVersion: f.ClaimVersion, Status: model.RetestInProgress,
	}); err != nil {
		t.Fatal(err)
	}
	err := v.StartRetest(context.Background(), f.ID, nil)
	if !errors.Is(err, ErrRetestInProgress) || !strings.Contains(err.Error(), "rt_orphan") {
		t.Fatalf("start over an orphan row = %v, want ErrRetestInProgress naming it", err)
	}
	if ex.runs != 0 {
		t.Fatalf("the refused start ran %d turn(s)", ex.runs)
	}
}

// 资格不符与未知 id 走命名哨兵：接口层用 errors.Is 判 409/404，不解析错误
// 文本——改一句文案就静默变 500 的那类问题。
func TestRunRetestAdmissionNamesItsRefusals(t *testing.T) {
	st, f, root := setup(t)
	v := New(st, nil, root)
	if _, err := v.RunRetest(context.Background(), "f_nope"); !errors.Is(err, ErrFactNotFound) {
		t.Fatalf("unknown id = %v, want ErrFactNotFound", err)
	}
	note, err := st.AddFact(model.Fact{IntentID: f.IntentID, Kind: "note", Title: "不是漏洞"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.RunRetest(context.Background(), note.ID); !errors.Is(err, ErrNotEligible) {
		t.Fatalf("note = %v, want ErrNotEligible", err)
	}
	if err := v.StartRetest(context.Background(), note.ID, nil); !errors.Is(err, ErrNotEligible) {
		t.Fatalf("async note = %v, want ErrNotEligible", err)
	}
	// 被拒的发起不占互斥，也不留运行行。
	if v.Busy(note.ID) || len(st.Runs()) != 0 {
		t.Fatalf("a refused start left state behind: busy=%v runs=%d", v.Busy(note.ID), len(st.Runs()))
	}
}

// 复测产物超过 1 MiB 上限：按坏产物处理，无法确认收口——模型写的文件不进
// 无界内存。
func TestRunRetestOversizeArtifactConcludesInconclusive(t *testing.T) {
	st, f, root := setup(t)
	ex := &retestExec{body: strings.Repeat("A", maxVerdictBytes+16)}
	v := New(st, ex, root)
	row, err := v.RunRetest(context.Background(), f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != model.RetestInconclusive || !strings.Contains(row.Note, "读取失败") {
		t.Fatalf("row = %+v, want an inconclusive note naming the unreadable artifact", row)
	}
}

// 202 的异步路径自己收口：跑完后台账行出结论、复核记录绑定、互斥释放。
func TestStartRetestSettlesInBackground(t *testing.T) {
	st, f, root := setup(t)
	ex := &retestExec{body: `{"status":"fixed","note":"已修复"}`}
	v := New(st, ex, root)
	if err := v.StartRetest(context.Background(), f.ID, nil); err != nil {
		t.Fatal(err)
	}
	// The claim is taken before the 202: a second start loses on the mutex.
	if !v.Busy(f.ID) {
		t.Fatal("the async start must hold the claim before it returns")
	}
	waitForRetests(t, st, f.ID, func(rows []model.Retest) bool {
		return len(rows) == 1 && rows[0].Status != model.RetestInProgress
	})
	// 4z: the row concludes first; the review binding and the goroutine's
	// deferred release follow it. Reading Busy the moment the row settles raced
	// that tail and failed under load ("the claim must be released when the run
	// settles"), so the test waits for the release, which still has to happen.
	waitRetestReleased(t, v, f.ID)
	rows := st.Retests(f.ID)
	if len(rows) != 1 || rows[0].Status != model.RetestFixed {
		t.Fatalf("rows = %+v", rows)
	}
	if reviews := st.Reviews(f.ID); len(reviews) != 1 || reviews[0].Verdict != "reject" {
		t.Fatalf("reviews = %+v", reviews)
	}
}

// waitRetestReleased blocks until a background start has let go of the fact.
// The claim is released by the goroutine's last deferred call, after every
// write to the case tree, so it is what a test must wait on before it ends. 4z
func waitRetestReleased(t *testing.T, v *Verifier, factID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for v.Busy(factID) {
		if time.Now().After(deadline) {
			t.Fatalf("the background retest of %s never released the claim", factID)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// waitForRetests blocks until the fact's retest rows satisfy cond.
func waitForRetests(t *testing.T, st *store.Store, factID string, cond func([]model.Retest) bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond(st.Retests(factID)) {
		if time.Now().After(deadline) {
			t.Fatalf("the retest never settled: rows = %+v", st.Retests(factID))
		}
		time.Sleep(5 * time.Millisecond)
	}
}
