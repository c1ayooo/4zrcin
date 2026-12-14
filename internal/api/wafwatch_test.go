package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/c1ayooo/4zcontrol/wafpolicy"
	"github.com/c1ayooo/4zrcin/internal/aop/traffic"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/project"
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
	s, p := newBindingServer(t)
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
	return &wafFixture{t: t, s: s, p: p, intentID: intent.ID, runID: run.ID, otherID: other.ID, otherRun: otherRun.ID}
}

func blockedFlow() *traffic.Flow {
	return &traffic.Flow{
		Request:  &traffic.HttpRequest{Url: "https://target.example.com/login"},
		Response: &traffic.HttpResponse{StatusCode: 403, Body: []byte("blocked")},
	}
}

func blockedOnly() *wafpolicy.Config {
	return &wafpolicy.Config{Version: wafpolicy.ConfigVersion, BlockedStatuses: []int{403}}
}

func (f *wafFixture) blockedRun() model.Run {
	return model.Run{ID: f.runID, IntentID: f.intentID}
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
	f := newWAFFixture(t, blockedOnly())
	f.adopt()
	f.s.wafWatchFlow(f.blockedRun(), blockedFlow())

	in, ok := f.s.Store.GetIntent(f.intentID)
	if !ok {
		t.Fatal("intent vanished")
	}
	if in.Wait == nil || in.Wait.Operator == nil {
		t.Fatalf("no operator wait after a confirmed flow: %+v", in.Wait)
	}
	if in.Wait.Operator.Kind != model.OperatorWaitKindWAF || in.Wait.Operator.Reason != wafpolicy.ReasonBlocked.String() {
		t.Errorf("wait = kind %q reason %q, want waf/blocked", in.Wait.Operator.Kind, in.Wait.Operator.Reason)
	}
	if in.Wait.Operator.CompletedAt != nil {
		t.Errorf("wait already completed: %+v", in.Wait.Operator)
	}
	if !strings.Contains(in.Wait.Operator.Request, "WAF 封禁") || !strings.Contains(in.Wait.Operator.Request, "target.example.com") {
		t.Errorf("request prose %q must name the badge label and the target", in.Wait.Operator.Request)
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
	if f.s.paused.Load() || f.p.IsPaused() {
		t.Error("project paused by an intent-scoped WAF stop")
	}
}

// 复现的失败（Saker 内核）：结算只认 operator_wait 与 action_wait 两个让出原因，
// waf 落进普通取消分支——等待被清掉、意图回待派发，下一次派发又打进同一道
// 防护。waf 加入让出一家后，等待留住，意图停在 waiting。
func TestWAFStopKeepsTheWaitThroughSettle(t *testing.T) {
	f := newWAFFixture(t, blockedOnly())
	f.adopt()
	f.s.wafWatchFlow(f.blockedRun(), blockedFlow())
	in, _ := f.s.Store.GetIntent(f.intentID)
	if in.Status != model.StatusWaiting || in.Wait == nil || in.Wait.Operator == nil || in.Wait.Operator.CompletedAt != nil {
		t.Fatalf("a WAF stop must settle to waiting behind its open wait: status=%s wait=%+v", in.Status, in.Wait)
	}
	if in.Attempts != 0 {
		t.Fatalf("the yielded turn must refund the attempt: attempts=%d", in.Attempts)
	}
}

// A burst of confirmed flows produces one pause: the second call sees the
// unfinished WAF wait and leaves it alone.
func TestRepeatedConfirmationsDeduplicate(t *testing.T) {
	f := newWAFFixture(t, blockedOnly())
	f.adopt()
	f.s.wafWatchFlow(f.blockedRun(), blockedFlow())
	first, _ := f.s.Store.GetIntent(f.intentID)
	if first.Wait == nil || first.Wait.Operator == nil {
		t.Fatal("first flow did not register a wait")
	}
	id := first.Wait.Operator.ID

	f.s.wafWatchFlow(f.blockedRun(), blockedFlow())
	second, _ := f.s.Store.GetIntent(f.intentID)
	if second.Wait == nil || second.Wait.Operator == nil || second.Wait.Operator.ID != id {
		t.Fatalf("dedup replaced the wait: %+v", second.Wait)
	}
}

// A project without the policy never pauses, whatever the response looks
// like: the unconfigured project carries no fence.
func TestUnconfiguredProjectNeverPauses(t *testing.T) {
	f := newWAFFixture(t, nil)
	f.s.wafWatchFlow(f.blockedRun(), blockedFlow())
	in, _ := f.s.Store.GetIntent(f.intentID)
	if in.Wait != nil {
		t.Fatalf("unconfigured project registered a wait: %+v", in.Wait)
	}
	if in.Status != model.StatusRunning {
		t.Errorf("intent status = %q, want still running", in.Status)
	}
}

// An invalid stored policy is reported and ignored: the judgment says so
// instead of crashing or silently fencing.
func TestInvalidStoredPolicyIsIgnoredWithReport(t *testing.T) {
	f := newWAFFixture(t, &wafpolicy.Config{Version: 42})
	f.s.wafWatchFlow(f.blockedRun(), blockedFlow())
	in, _ := f.s.Store.GetIntent(f.intentID)
	if in.Wait != nil || in.Status != model.StatusRunning {
		t.Fatalf("invalid policy produced a pause: %+v", in)
	}
}

// The operator's continue receipt is the only way back: completing the wait
// through the existing endpoint settles the condition, which is what the
// scheduler consumes to put the intent back into pending dispatch.
func TestOperatorCompleteSettlesTheWait(t *testing.T) {
	f := newWAFFixture(t, blockedOnly())
	f.adopt()
	f.s.wafWatchFlow(f.blockedRun(), blockedFlow())
	in, _ := f.s.Store.GetIntent(f.intentID)
	requestID := in.Wait.Operator.ID

	rec := call(t, f.s, http.MethodPost, "/api/intents/"+f.intentID+"/operator/complete",
		map[string]any{"request_id": requestID, "response": "WAF 风险已解除", "resolution": "completed"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("operator/complete = %d %s", rec.Code, rec.Body.String())
	}
	in, _ = f.s.Store.GetIntent(f.intentID)
	if in.Wait == nil || in.Wait.Operator == nil || in.Wait.Operator.CompletedAt == nil {
		t.Fatalf("wait not settled after the continue receipt: %+v", in.Wait)
	}
}

// The wait rows keep their shape across a real settle: RegisterOperatorWait
// still requires a live run, which is what keeps a late flow event from
// parking an already-settled intent.
func TestLateFlowEventCannotParkSettledIntent(t *testing.T) {
	f := newWAFFixture(t, blockedOnly())
	// settle the intent first (the run finished some other way)
	if _, err := f.s.Store.SettleIntentForRun(f.intentID, f.runID, model.RunDone); err != nil {
		t.Fatal(err)
	}
	f.s.wafWatchFlow(f.blockedRun(), blockedFlow())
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

// 登记处是唯一的写入门：kind 只能是空或 waf，reason 不能脱离 kind 单独出现。
// 没有这条，账本里就能留下一个谁都不认识的等待种类。
func TestOperatorWaitKindIsClosedAtTheWriteGate(t *testing.T) {
	for _, tc := range []struct {
		name    string
		wait    model.OperatorWait
		wantErr bool
	}{
		{"unknown kind", model.OperatorWait{Request: "扫码", Kind: "fence"}, true},
		{"reason without a kind", model.OperatorWait{Request: "扫码", Reason: "blocked"}, true},
		{"the control plane's own mark", model.OperatorWait{Request: "扫码", Kind: model.OperatorWaitKindWAF, Reason: "blocked"}, false},
		{"a plain human request", model.OperatorWait{Request: "扫码"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWAFFixture(t, nil)
			_, err := f.s.Store.RegisterOperatorWait(f.intentID, f.runID, tc.wait)
			if (err != nil) != tc.wantErr {
				t.Fatalf("RegisterOperatorWait(%+v) err = %v, wantErr %t", tc.wait, err, tc.wantErr)
			}
		})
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
	f.adopt()

	f.s.wafWatchFlow(f.blockedRun(), blockedFlow())
	in, _ := f.s.Store.GetIntent(f.intentID)
	if in.Wait == nil || in.Wait.Operator == nil {
		t.Fatal("first hit must register the wait")
	}
	if strings.Contains(in.Wait.Operator.Request, "第 2 次") {
		t.Fatalf("first hit must not carry a round count: %q", in.Wait.Operator.Request)
	}
	// 操作员确认解除（completed）→ 重新派发走 StartIntentRun：与真实
	// 「继续派发」同一条链。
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
		_, _ = f.s.Store.SettleIntentForRun(f.intentID, run2.ID, model.RunCanceled, f.s.Lifecycle.CancelCause(run2.ID))
	})
	t.Cleanup(release)

	f.s.wafWatchFlow(model.Run{ID: run2.ID, IntentID: f.intentID}, blockedFlow())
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
// 落在该辅助运行自己的行上（结算时进它的事件日志），复核者在过程视图看得到
// 覆盖缺口。
func TestAuxiliaryRunHitRecordsWarning(t *testing.T) {
	f := newWAFFixture(t, blockedOnly())
	// 辅助运行：复核/报告这类 run——IntentID 相同但不是意图的当前运行。
	aux, err := f.p.Store.AddRun(model.Run{IntentID: f.intentID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}

	f.s.wafWatchFlow(model.Run{ID: aux.ID, IntentID: f.intentID}, blockedFlow())

	if in, _ := f.s.Store.GetIntent(f.intentID); in.Wait != nil {
		t.Fatalf("auxiliary hit must not park the intent: %+v", in.Wait)
	}
	got, _ := f.p.Store.GetRun(aux.ID)
	if len(got.Warnings) != 1 || !strings.Contains(got.Warnings[0], "WAF") {
		t.Fatalf("run warnings = %+v", got.Warnings)
	}
	// The settle flush is what journals a run's warnings; the line exists once.
	openTestJournal(t, f.s, aux.ID)
	defer f.s.closeJournal(aux.ID)
	f.s.flushRunWarnings(aux.ID)
	lines := readJournalFileLines(t, f.s.DataDir, aux.ID)
	warnings := 0
	for _, line := range lines {
		if text, _ := line["text"].(string); line["kind"] == "warning" && strings.Contains(text, "WAF") {
			warnings++
		}
	}
	if warnings != 1 {
		t.Fatalf("the auxiliary run's journal must carry the WAF warning once: %+v", lines)
	}
}

// 日志的那一处钩子：保全下来的 HTTP 观察经 appendRunEvent 走到判定。没有
// 这一行，捕获照存，但没有任何一条流会被判——策略配了等于没配。
func TestASavedFlowEventReachesTheJudgment(t *testing.T) {
	for _, tc := range []struct {
		name   string
		policy *wafpolicy.Config
		want   string
	}{
		{"confirmed", blockedOnly(), model.StatusWaiting},
		{"unconfigured", nil, model.StatusRunning},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWAFFixture(t, tc.policy)
			f.p.WafPolicy = tc.policy
			f.adopt()
			openTestJournal(t, f.s, f.runID)
			defer f.s.closeJournal(f.runID)
			flow := &traffic.Flow{Id: "1", Complete: true,
				Request:  &traffic.HttpRequest{Method: "GET", Url: "https://target.example.com/login"},
				Response: &traffic.HttpResponse{StatusCode: 403, Body: []byte("blocked")}}
			if err := f.s.appendRunEvent(f.runID, executor.Event{Kind: "http", SessionID: "s1", NativeEventID: "e1", NativeFlow: flow}); err != nil {
				t.Fatal(err)
			}
			in, _ := f.s.Store.GetIntent(f.intentID)
			if in.Status != tc.want {
				t.Fatalf("intent status after a saved 403 = %s, want %s (wait=%+v)", in.Status, tc.want, in.Wait)
			}
			lines := readJournalFileLines(t, f.s.DataDir, f.runID)
			if len(lines) != 1 || lines[0]["flow_ref"] == nil {
				t.Fatalf("the capture must still be saved and referenced: %+v", lines)
			}
		})
	}
}

func wafPolicyCall(t *testing.T, s *Server, method, body string) (int, wafPolicySettings) {
	t.Helper()
	mux := http.NewServeMux()
	s.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(method, "/api/waf-policy", strings.NewReader(body)))
	var out wafPolicySettings
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// WAF 识别策略的两个接口：读取返回清单里的策略（存了非法值也原样返回并带
// 原因）；保存先整体校验再落盘，非法字段回 400 并带原因、原策略不动；null
// 清掉策略。判定侧每条捕获都读清单，保存后下一条即生效。
func TestWafPolicyRoutes(t *testing.T) {
	s, p := newBindingServer(t)
	valid := `{"waf_policy":{"version":1,"blocked_statuses":[403,429],"rate_limited_statuses":[429],"challenge_features":["请完成安全验证"]}}`

	code, out := wafPolicyCall(t, s, http.MethodGet, "")
	if code != http.StatusOK || out.WafPolicy != nil || out.WafPolicyError != "" {
		t.Fatalf("initial get = %d %+v, want an empty policy", code, out)
	}

	if code, _ := wafPolicyCall(t, s, http.MethodPut, valid); code != http.StatusOK {
		t.Fatalf("valid policy = %d", code)
	}
	stored := p.WafPolicyConfig()
	if stored == nil || len(stored.BlockedStatuses) != 2 || stored.ChallengeFeatures[0] != "请完成安全验证" {
		t.Fatalf("manifest waf_policy = %+v, want the saved policy", stored)
	}
	if code, out = wafPolicyCall(t, s, http.MethodGet, ""); code != http.StatusOK || out.WafPolicy == nil || out.WafPolicyError != "" {
		t.Fatalf("get after save = %d %+v", code, out)
	}
	// A reader can never mutate the manifest's own lists through what it was handed.
	out.WafPolicy.BlockedStatuses[0] = 500
	if p.WafPolicyConfig().BlockedStatuses[0] != 403 {
		t.Fatal("the handed-out policy aliases the manifest's list")
	}

	for _, tc := range []struct{ name, body string }{
		{"bad version", `{"waf_policy":{"version":2,"blocked_statuses":[403]}}`},
		{"status out of range", `{"waf_policy":{"version":1,"blocked_statuses":[99]}}`},
		{"status twice", `{"waf_policy":{"version":1,"blocked_statuses":[403,403]}}`},
		{"blank feature", `{"waf_policy":{"version":1,"challenge_features":["  "]}}`},
		{"negative slowdown", `{"waf_policy":{"version":1,"slowdown_ms":-1}}`},
		{"not an object", `{"waf_policy":"403"}`},
		{"missing field", `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, _ := wafPolicyCall(t, s, http.MethodPut, tc.body)
			if code != http.StatusBadRequest {
				t.Fatalf("%s = %d, want 400", tc.name, code)
			}
			if stored := p.WafPolicyConfig(); stored == nil || len(stored.BlockedStatuses) != 2 {
				t.Fatalf("%s changed the stored policy: %+v", tc.name, stored)
			}
		})
	}

	// A hand-edited manifest: the route returns what is stored and says why it
	// does not validate, so the console can show and fix it.
	p.WafPolicy = &wafpolicy.Config{Version: 42}
	code, out = wafPolicyCall(t, s, http.MethodGet, "")
	if code != http.StatusOK || out.WafPolicy == nil || out.WafPolicy.Version != 42 || !strings.Contains(out.WafPolicyError, "version") {
		t.Fatalf("get of an invalid stored policy = %d %+v", code, out)
	}

	if code, out = wafPolicyCall(t, s, http.MethodPut, `{"waf_policy":null}`); code != http.StatusOK || out.WafPolicy != nil {
		t.Fatalf("clear = %d %+v", code, out)
	}
	if p.WafPolicyConfig() != nil {
		t.Fatalf("policy after clear = %+v, want nil", p.WafPolicyConfig())
	}
}
