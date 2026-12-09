package api

import (
	"strings"
	"sync"
	"testing"

	"github.com/c1ayooo/4zcontrol/llmfail"
	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
)

const timeoutFailureOutput = "API error (408): request timeout"

// The shell maps the shared classifier's timeout class onto its own pause
// boundary: a provider timeout pauses like a credential rejection.
func TestTimeoutFailureClassifiesAndPauses(t *testing.T) {
	got := ClassifyProviderErrorText(timeoutFailureOutput)
	if got != providerFailureTimeout {
		t.Fatalf("class = %s, want timeout", got)
	}
	if !got.Pauses() {
		t.Fatal("timeout must pause")
	}
}

// Without an account chain, a run that failed on a provider timeout pauses the
// project exactly like an auth rejection.
func TestTimeoutFailurePausesProjectWhenRouteAbsent(t *testing.T) {
	f := newWorkerFixture(t)
	f.srv.afterProviderFailure("", "", model.RunFailed, executor.Result{IsError: true, Output: timeoutFailureOutput, StopReason: "error"})
	if !f.srv.paused.Load() {
		t.Fatal("provider timeout did not pause the project")
	}
}

// When the account chain absorbs the failure (it is switching accounts), the
// shell must not pause on a timeout.
func TestAbsorbedTimeoutFailureDoesNotPause(t *testing.T) {
	f := newWorkerFixture(t)
	f.srv.RouteFailure = func(keyID, class, msg string) (bool, string) {
		if class != "timeout" {
			t.Errorf("RouteFailure class = %q, want timeout", class)
		}
		return true, ""
	}
	f.srv.afterProviderFailure("", "", model.RunFailed, executor.Result{IsError: true, Output: timeoutFailureOutput, StopReason: "error"})
	if f.srv.paused.Load() {
		t.Fatal("absorbed timeout paused the project")
	}
}

// An exhausted chain hands the timeout back and the shell pauses with the
// chain's reason instead of the generic one.
func TestExhaustedChainTimeoutPausesWithChainReason(t *testing.T) {
	f := newWorkerFixture(t)
	var gotMsg string
	f.srv.RouteFailure = func(keyID, class, msg string) (bool, string) {
		gotMsg = msg
		return false, "账号链上全部可用账号均不可用"
	}
	f.srv.afterProviderFailure("", "", model.RunFailed, executor.Result{IsError: true, Output: timeoutFailureOutput, StopReason: "error"})
	if !f.srv.paused.Load() {
		t.Fatal("exhausted chain did not pause the project on timeout")
	}
	if !strings.Contains(gotMsg, "408") {
		t.Fatalf("RouteFailure msg = %q, want the provider text for the chain decision", gotMsg)
	}
}

// While the project is already paused on a model fault, later failures of the
// same class register nothing and notify nothing.
func TestPausedProjectDoesNotReregisterOrRenotifySameFault(t *testing.T) {
	f := newWorkerFixture(t)
	notifies := 0
	f.srv.ModelFaultPauseNotify = func(title, summary string) { notifies++ }
	res := executor.Result{IsError: true, Output: timeoutFailureOutput, StopReason: "error"}
	f.srv.afterProviderFailure("", "", model.RunFailed, res)
	f.srv.afterProviderFailure("", "", model.RunFailed, res)
	if !f.srv.paused.Load() || notifies != 1 {
		t.Fatalf("paused=%t notifies=%d, want paused with exactly one notification", f.srv.paused.Load(), notifies)
	}
	if f.srv.modelFaultDedupe.ShouldAnnounce(providerFailureTimeout) {
		t.Fatal("dedupe forgot the failure streak while the project stayed paused")
	}
}

// Two runs failing on the same class before the paused gate is visible must
// still produce exactly one registration and one notification.
func TestConcurrentSameFaultPausesAndNotifiesOnce(t *testing.T) {
	f := newWorkerFixture(t)
	notifies := 0
	var mu sync.Mutex
	f.srv.ModelFaultPauseNotify = func(title, summary string) {
		mu.Lock()
		notifies++
		mu.Unlock()
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f.srv.pauseForProviderFailure(llmfail.Timeout, "模型网关拒绝请求")
		}()
	}
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if notifies != 1 {
		t.Fatalf("concurrent failures notified %d times, want exactly once", notifies)
	}
}

// Resuming the project resets the dedupe: the next fault announces again.
func TestResumeResetsModelFaultDedupe(t *testing.T) {
	f := newWorkerFixture(t)
	notifies := 0
	f.srv.ModelFaultPauseNotify = func(title, summary string) { notifies++ }
	res := executor.Result{IsError: true, Output: timeoutFailureOutput, StopReason: "error"}
	f.srv.afterProviderFailure("", "", model.RunFailed, res)
	// Resuming is two moves: clear the runtime gate, persist the manifest
	// state. The dedupe reset rides the persist funnel.
	f.srv.SetPaused(false)
	if err := f.srv.setProjectPausedKind(false, ""); err != nil {
		t.Fatal(err)
	}
	f.srv.afterProviderFailure("", "", model.RunFailed, res)
	if notifies != 2 {
		t.Fatalf("notifications after resume = %d, want 2", notifies)
	}
}

// The notification names the project and the recovery path; it never carries
// provider error text.
func TestModelFaultNoticeCarriesNoProviderErrorText(t *testing.T) {
	f := newWorkerFixture(t)
	var title, summary string
	f.srv.ModelFaultPauseNotify = func(t, s string) { title, summary = t, s }
	f.srv.pauseForProviderFailure(providerFailureQuota, "模型网关拒绝请求")
	if !strings.Contains(title, "模型异常暂停") {
		t.Fatalf("title = %q, want 模型异常暂停", title)
	}
	if f.p.Name != "" && !strings.Contains(title, f.p.Name) {
		t.Fatalf("title = %q, want the project name", title)
	}
	if !strings.Contains(summary, "项目入口") || !strings.Contains(summary, "恢复") {
		t.Fatalf("summary = %q, want project entry and recovery advice", summary)
	}
	payload := title + "\n" + summary
	for _, leak := range []string{"invalid_api_key", "API error", "402", "insufficient"} {
		if strings.Contains(payload, leak) {
			t.Fatalf("notification leaked provider text %q: %s", leak, payload)
		}
	}
}

// A dropped AOP link never reaches the credential classifier: its recovery
// belongs to autoresume, and link text can carry local timeout words.
func TestTransportDeathNeverReachesClassifier(t *testing.T) {
	f := newWorkerFixture(t)
	notifies := 0
	f.srv.ModelFaultPauseNotify = func(title, summary string) { notifies++ }
	res := executor.Result{
		IsError:      true,
		StopReason:   "error",
		Output:       "read tcp: i/o timeout\nAPI error (401): invalid_api_key",
		FailureClass: aop.FailureTransport,
	}
	f.srv.afterProviderFailure("", "", model.RunFailed, res)
	if f.srv.paused.Load() || notifies != 0 {
		t.Fatalf("transport death paused=%t notified=%d, want neither", f.srv.paused.Load(), notifies)
	}
}

// S3 乙-3：暂停期间换成新的故障类别要可见——quota 暂停后 auth 失败到达，
// 状态字段换成 auth、按 llmfail「交错类各通知一次」的语义为 auth 通知恰一次；
// 暂停种类（provider_fault）与已取消的运行都不动。再次 auth 不再通知。
func TestPausedProjectSwitchingFaultClassUpdatesAndNotifiesOnce(t *testing.T) {
	f := newWorkerFixture(t)
	notifies := 0
	f.srv.ModelFaultPauseNotify = func(title, summary string) { notifies++ }
	quota := executor.Result{IsError: true, Output: "API error (402): insufficient_quota", StopReason: "error"}
	auth := executor.Result{IsError: true, Output: "API error (401): invalid api key", StopReason: "error"}
	f.srv.afterProviderFailure("", "", model.RunFailed, quota)
	if !f.srv.paused.Load() || f.srv.ModelFaultClassOf() != "quota" {
		t.Fatalf("quota pause: paused=%t class=%q", f.srv.paused.Load(), f.srv.ModelFaultClassOf())
	}
	if notifies != 1 {
		t.Fatalf("quota notifications = %d, want 1", notifies)
	}

	// auth arrives while the project sits paused on quota: the class updates
	// (the state endpoint stops claiming quota), the new class notifies once,
	// the pause kind and the already-canceled runs are untouched.
	f.srv.afterProviderFailure("", "", model.RunFailed, auth)
	if f.srv.ModelFaultClassOf() != "auth" {
		t.Fatalf("class after the auth failure = %q, want auth", f.srv.ModelFaultClassOf())
	}
	if f.srv.projectState().Kind != pauseKindProviderFault {
		t.Fatalf("pause kind = %q, want provider_fault (unchanged)", f.srv.projectState().Kind)
	}
	if notifies != 2 {
		t.Fatalf("notifications after the class switch = %d, want 2 (quota then auth)", notifies)
	}

	// the same auth failure again: deduped, nothing new
	f.srv.afterProviderFailure("", "", model.RunFailed, auth)
	if f.srv.ModelFaultClassOf() != "auth" || notifies != 2 {
		t.Fatalf("repeated auth: class=%q notifies=%d, want auth/2", f.srv.ModelFaultClassOf(), notifies)
	}
}

// A pause the operator asked for is not a model fault. A provider failure
// that lands while the project sits on a manual pause (a run settling late)
// keeps that pause's own cause: no fault class is recorded and nothing
// announces "模型异常暂停" for a project the operator stopped on purpose.
// Reproduces the first S3 version, which moved the class and notified on any
// pause as soon as the class differed.
func TestManualPauseIgnoresLateProviderFailure(t *testing.T) {
	f := newWorkerFixture(t)
	notifies := 0
	f.srv.ModelFaultPauseNotify = func(title, summary string) { notifies++ }
	f.srv.paused.Store(true)
	f.srv.controlMu.Lock()
	f.srv.pauseCause = pauseCauseManual
	f.srv.controlMu.Unlock()

	auth := executor.Result{IsError: true, Output: "API error (401): invalid api key", StopReason: "error"}
	f.srv.afterProviderFailure("", "", model.RunFailed, auth)
	if got := f.srv.ModelFaultClassOf(); got != "" {
		t.Fatalf("fault class under a manual pause = %q, want empty", got)
	}
	if notifies != 0 {
		t.Fatalf("notifications under a manual pause = %d, want 0", notifies)
	}
	if kind := f.srv.projectState().Kind; kind != pauseKindManualPause {
		t.Fatalf("pause kind = %q, want %q", kind, pauseKindManualPause)
	}
}
