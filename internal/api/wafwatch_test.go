package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/c1ayooo/4zcontrol/wafpolicy"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/project"
	"github.com/chainreactors/cyber/aop/traffic"
)

// wafFixture is a binding server with a running intent whose project carries
// the given policy, plus one more intent the pause must not touch.
type wafFixture struct {
	t        *testing.T
	s        *Server
	p        *project.Project
	intentID string
	runID    string
	otherID  string
	otherRun string
}

func newWAFFixture(t *testing.T, cfg *wafpolicy.Config) *wafFixture {
	t.Helper()
	mgr, err := project.OpenPooled(testDir(t) + "/projects")
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("WAF 测试", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	s := New(p.Store, nodeExec{}, p.Dir, p.CaseDir)
	s.Project = p
	p.WafPolicy = cfg // the judgment side reads the manifest field directly

	intent, err := p.Store.CreateIntent(model.Intent{Title: "WAF 受害者", Description: "父"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := p.Store.AddRun(model.Run{IntentID: intent.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(intent.ID, func(i *model.Intent) {
		i.Status = model.StatusRunning
		i.RunID = run.ID
	}); err != nil {
		t.Fatal(err)
	}
	other, err := p.Store.CreateIntent(model.Intent{Title: "不相干意图", Description: "父"})
	if err != nil {
		t.Fatal(err)
	}
	otherRun, err := p.Store.AddRun(model.Run{IntentID: other.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(other.ID, func(i *model.Intent) {
		i.Status = model.StatusRunning
		i.RunID = otherRun.ID
	}); err != nil {
		t.Fatal(err)
	}
	return &wafFixture{s: s, p: p, intentID: intent.ID, runID: run.ID, otherID: other.ID, otherRun: otherRun.ID}
}

func blockedFlow() *traffic.Flow {
	return &traffic.Flow{
		Request:  &traffic.HttpRequest{Url: "https://target.example.com/login"},
		Response: &traffic.HttpResponse{StatusCode: 403, Body: []byte("blocked")},
	}
}

// adopt registers the run's live cancel handle the way a real dispatch
// would; the observer settles the run the way a real run goroutine does, so
// the cancellation path behaves end to end.
func (f *wafFixture) adopt() {
	release := f.s.Lifecycle.AdoptRun(f.runID, func() {
		cause := f.s.Lifecycle.CancelCause(f.runID)
		f.s.Store.UpdateRun(f.runID, func(r *model.Run) {
			r.Status = model.RunCanceled
			r.CancelCause = cause
		})
		// The real settle passes the recorded cause through, so the yielded-turn
		// family (operator wait, WAF stop) keeps the wait and settles to waiting.
		_, _ = f.s.Store.SettleIntentForRun(f.intentID, f.runID, model.RunCanceled, cause)
	})
	t := f.t
	t.Cleanup(release)
}

// A confirmed flow parks exactly the one intent: the operator wait carries
// the structured kind and reason, the run cancels with the waf cause, the
// intent settles into waiting, the sibling intent keeps running and the
// project pause gate stays off.
func TestConfirmedFlowPausesOneIntent(t *testing.T) {
	f := newWAFFixture(t, &wafpolicy.Config{
		Version:         wafpolicy.ConfigVersion,
		BlockedStatuses: []int{403},
	})
	f.t = t
	f.adopt()
	f.s.wafWatchFlow(&model.Run{ID: f.runID, IntentID: f.intentID}, blockedFlow())

	in, ok := f.s.Store.GetIntent(f.intentID)
	if !ok {
		t.Fatal("intent vanished")
	}
	if in.Wait == nil || in.Wait.Operator == nil {
		t.Fatalf("no operator wait after a confirmed flow: %+v", in.Wait)
	}
	if in.Wait.Operator.Kind != "waf" || in.Wait.Operator.Reason != "blocked" {
		t.Errorf("wait = kind %q reason %q, want waf/blocked", in.Wait.Operator.Kind, in.Wait.Operator.Reason)
	}
	if in.Wait.Operator.CompletedAt != nil {
		t.Errorf("wait already completed: %+v", in.Wait.Operator)
	}
	if !strings.Contains(in.Wait.Operator.Request, "WAF 封禁") {
		t.Errorf("request prose %q does not name the badge label", in.Wait.Operator.Request)
	}
	if in.Status != model.StatusWaiting {
		t.Errorf("intent status = %q, want waiting", in.Status)
	}
	if cause := f.s.Lifecycle.CancelCause(f.runID); cause != model.CancelCauseWAF {
		t.Errorf("cancel cause = %q, want waf", cause)
	}
	run, ok := f.s.Store.GetRun(f.runID)
	if !ok || run.Status != model.RunCanceled || run.CancelCause != model.CancelCauseWAF {
		t.Fatalf("run = %+v (%v), want canceled with the waf cause", run.Status, ok)
	}
	// the sibling intent is untouched, and the project pause gate never moved
	other, _ := f.s.Store.GetIntent(f.otherID)
	if other.Status != model.StatusRunning {
		t.Errorf("sibling intent status = %q, want still running", other.Status)
	}
	if f.p.IsPaused() {
		t.Error("project paused by an intent-scoped WAF stop")
	}
}

// A burst of confirmed flows produces one pause: the second call sees the
// unfinished WAF wait and leaves it alone.
func TestRepeatedConfirmationsDeduplicate(t *testing.T) {
	f := newWAFFixture(t, &wafpolicy.Config{
		Version:         wafpolicy.ConfigVersion,
		BlockedStatuses: []int{403},
	})
	f.t = t
	f.adopt()
	f.s.wafWatchFlow(&model.Run{ID: f.runID, IntentID: f.intentID}, blockedFlow())
	first, _ := f.s.Store.GetIntent(f.intentID)
	if first.Wait == nil || first.Wait.Operator == nil {
		t.Fatal("first flow did not register a wait")
	}
	id := first.Wait.Operator.ID

	f.s.wafWatchFlow(&model.Run{ID: f.runID, IntentID: f.intentID}, blockedFlow())
	second, _ := f.s.Store.GetIntent(f.intentID)
	if second.Wait == nil || second.Wait.Operator == nil || second.Wait.Operator.ID != id {
		t.Fatalf("dedup replaced the wait: %+v", second.Wait)
	}
}

// A project without the policy never pauses, whatever the response looks
// like: the unconfigured project carries no fence.
func TestUnconfiguredProjectNeverPauses(t *testing.T) {
	f := newWAFFixture(t, nil)
	f.s.wafWatchFlow(&model.Run{ID: f.runID, IntentID: f.intentID}, blockedFlow())
	in, _ := f.s.Store.GetIntent(f.intentID)
	if in.Wait != nil {
		t.Fatalf("unconfigured project registered a wait: %+v", in.Wait)
	}
	if in.Status != model.StatusRunning {
		t.Errorf("intent status = %q, want still running", in.Status)
	}
}

// The operator's continue receipt is the only way back: completing the wait
// through the existing endpoint settles the condition, which is what the
// scheduler consumes to put the intent back into pending dispatch.
func TestOperatorCompleteSettlesTheWait(t *testing.T) {
	f := newWAFFixture(t, &wafpolicy.Config{
		Version:         wafpolicy.ConfigVersion,
		BlockedStatuses: []int{403},
	})
	f.t = t
	f.adopt()
	f.s.wafWatchFlow(&model.Run{ID: f.runID, IntentID: f.intentID}, blockedFlow())
	in, _ := f.s.Store.GetIntent(f.intentID)
	requestID := in.Wait.Operator.ID

	rec := call(t, f.s, "POST", "/api/intents/"+f.intentID+"/operator/complete",
		map[string]any{"request_id": requestID, "response": "WAF 风险已解除", "resolution": "completed"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("operator/complete = %d %s", rec.Code, rec.Body.String())
	}
	in, _ = f.s.Store.GetIntent(f.intentID)
	if in.Wait == nil || in.Wait.Operator == nil || in.Wait.Operator.CompletedAt == nil {
		t.Fatalf("wait not settled after the continue receipt: %+v", in.Wait)
	}
}

// An invalid stored policy is reported and ignored: the judgment says so
// instead of crashing or silently fencing.
func TestInvalidStoredPolicyIsIgnoredWithReport(t *testing.T) {
	f := newWAFFixture(t, &wafpolicy.Config{Version: 42})
	f.s.wafWatchFlow(&model.Run{ID: f.runID, IntentID: f.intentID}, blockedFlow())
	in, _ := f.s.Store.GetIntent(f.intentID)
	if in.Wait != nil || in.Status != model.StatusRunning {
		t.Fatalf("invalid policy produced a pause: %+v", in)
	}
}

// The wait rows keep their shape across a real settle: RegisterOperatorWait
// still requires a live run, which is what keeps a late flow event from
// parking an already-settled intent.
func TestLateFlowEventCannotParkSettledIntent(t *testing.T) {
	f := newWAFFixture(t, &wafpolicy.Config{
		Version:         wafpolicy.ConfigVersion,
		BlockedStatuses: []int{403},
	})
	// settle the intent first (the run finished some other way)
	if _, err := f.s.Store.SettleIntentForRun(f.intentID, f.runID, model.RunDone); err != nil {
		t.Fatal(err)
	}
	f.s.wafWatchFlow(&model.Run{ID: f.runID, IntentID: f.intentID}, blockedFlow())
	in, _ := f.s.Store.GetIntent(f.intentID)
	if in.Wait != nil {
		t.Fatalf("a settled intent gained a WAF wait: %+v", in.Wait)
	}
}

// W1 的复现：执行者请求体里的 kind/reason 是控制面字段，执行入口必须剥离——
// 模型在人工操作请求里写 "kind":"waf" 就能伪造控制台的 WAF 徽标与
// 「风险已解除，继续派发」按钮。
func TestRequestOperatorStripsKindAndReason(t *testing.T) {
	f := newWAFFixture(t, nil)
	body := strings.NewReader(`{"request":"请完成扫码","kind":"waf","reason":"blocked"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/intents/"+f.intentID+"/operator", body)
	req.SetPathValue("id", f.intentID)
	rec := httptest.NewRecorder()
	f.s.requestOperator(rec, req)
	if rec.Code != http.StatusAccepted && rec.Code != http.StatusOK {
		t.Fatalf("operator request = %d %s", rec.Code, rec.Body.String())
	}
	in, ok := f.s.Store.GetIntent(f.intentID)
	if !ok || in.Wait == nil || in.Wait.Operator == nil {
		t.Fatalf("wait missing: ok=%v", ok)
	}
	if in.Wait.Operator.Kind != "" || in.Wait.Operator.Reason != "" {
		t.Fatalf("executor kind/reason must be stripped, got kind=%q reason=%q",
			in.Wait.Operator.Kind, in.Wait.Operator.Reason)
	}
}

// W4 的复现：第二次命中时文案点名「第 2 次」——计数来自本意图
// CancelCause=waf 的已取消 run（每次 WAF 停驻取消一个 run，CancelCauseWAF
// 只在停驻处写，不另起状态）。第一次命中不带次数。
func TestRepeatWAFHitNamesTheRound(t *testing.T) {
	f := newWAFFixture(t, &wafpolicy.Config{
		Version:           wafpolicy.ConfigVersion,
		BlockedStatuses:   []int{403},
		ChallengeFeatures: []string{"blocked"},
	})
	f.t = t
	f.adopt()

	f.s.wafWatchFlow(&model.Run{ID: f.runID, IntentID: f.intentID}, blockedFlow())
	in, _ := f.s.Store.GetIntent(f.intentID)
	if in.Wait == nil || in.Wait.Operator == nil {
		t.Fatal("first hit must register the wait")
	}
	if strings.Contains(in.Wait.Operator.Request, "第 2 次") {
		t.Fatalf("first hit must not carry a round count: %q", in.Wait.Operator.Request)
	}
	// 操作员确认解除（completed，WakePending）→ 重新派发走 StartIntentRun：
	// 意图回 pending，claim 消费已完成的等待（挂进新 run 的 WaitDelivery）——
	// 与真实「继续派发」同一条链。
	if err := f.s.Store.ResolveOperatorWait(f.intentID, in.Wait.Operator.ID, "风险已解除", model.OperatorCompleted); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Store.UpdateIntent(f.intentID, func(i *model.Intent) { i.Status = model.StatusPending }); err != nil {
		t.Fatal(err)
	}
	_, run2, err := f.s.Store.StartIntentRun(f.intentID, "local", "", model.Run{IntentID: f.intentID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	release := f.s.Lifecycle.AdoptRun(run2.ID, func() {
		f.s.Store.UpdateRun(run2.ID, func(r *model.Run) {
			r.Status = model.RunCanceled
			r.CancelCause = f.s.Lifecycle.CancelCause(run2.ID)
		})
	})
	t.Cleanup(release)

	f.s.wafWatchFlow(&model.Run{ID: run2.ID, IntentID: f.intentID}, blockedFlow())
	in, _ = f.s.Store.GetIntent(f.intentID)
	if in.Wait == nil || in.Wait.Operator == nil || in.Wait.Operator.CompletedAt != nil {
		t.Fatalf("second hit must register a fresh wait: %+v", in.Wait)
	}
	if !strings.Contains(in.Wait.Operator.Request, "第 2 次") {
		t.Fatalf("second hit must name the round: %q", in.Wait.Operator.Request)
	}
}

// W3 的复现：辅助运行（复核/报告/复测——IntentID 相同但不是意图的当前运行）
// 命中 WAF 时不登记等待（登记会挂到错误的运行上），但命中事实要以 warning
// 落在**该辅助运行自己的事件日志**里，复核者在过程视图看得到覆盖缺口。
func TestAuxiliaryRunHitRecordsWarning(t *testing.T) {
	f := newWAFFixture(t, &wafpolicy.Config{
		Version:           wafpolicy.ConfigVersion,
		BlockedStatuses:   []int{403},
		ChallengeFeatures: []string{"blocked"},
	})
	// 辅助运行 R2：复核/报告这类 run——IntentID 相同但不是意图的当前运行。
	// run 行先落进 store（addProviderWarning 要 UpdateRun），journal 由
	// openTestJournal 打开（真实辅助运行由 IssueRead/Log 打开）。
	aux, err := f.p.Store.AddRun(model.Run{IntentID: f.intentID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	openTestJournal(t, f.s, aux.ID)
	defer f.s.closeJournal(aux.ID)

	f.s.wafWatchFlow(&model.Run{ID: aux.ID, IntentID: f.intentID}, blockedFlow())

	if in, _ := f.s.Store.GetIntent(f.intentID); in.Wait != nil {
		t.Fatalf("auxiliary hit must not park the intent: %+v", in.Wait)
	}
	// run 行的 Warnings 也要带上（UI 横幅与结算视图读行字段）。
	got, _ := f.p.Store.GetRun(aux.ID)
	if len(got.Warnings) == 0 || !strings.Contains(got.Warnings[0], "WAF") {
		t.Fatalf("run warnings = %+v", got.Warnings)
	}
	lines := readJournalFileLines(t, f.s.DataDir, aux.ID)
	found := false
	for _, line := range lines {
		if line["kind"] == "warning" {
			if text, ok := line["text"].(string); ok && strings.Contains(text, "WAF") {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("auxiliary run journal must carry the WAF warning: %+v", lines)
	}
}
