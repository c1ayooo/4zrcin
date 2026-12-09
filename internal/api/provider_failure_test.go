package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// The provider-failure classifier is the only thing that decides "this failed
// run was the gateway rejecting us", so its classes and the pause boundary are
// pinned here: only auth/quota rejection pauses the project, while rate limiting
// and transient errors must not (the external gateway owns backoff/rotation).
func TestClassifyProviderFailureClasses(t *testing.T) {
	cases := []struct {
		name   string
		output string
		want   providerFailure
	}{
		{"auth 401", "API error (401): invalid_api_key", providerFailureAuth},
		{"auth 403", "API error (403): permission denied", providerFailureAuth},
		{"quota 402", "API error (402): Insufficient Balance", providerFailureQuota},
		{"quota wording", "额度已用尽", providerFailureQuota},
		{"rate 429", "API error (429): too many requests", providerFailureRate},
		{"transient 5xx", "API error (500): upstream error", providerFailureTransient},
		{"transient network", "dial tcp: connection refused", providerFailureTransient},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyProviderFailure(executor.Result{IsError: true, Output: tc.output, StopReason: "error"})
			if got != tc.want {
				t.Fatalf("class = %s, want %s", got, tc.want)
			}
			wantPause := tc.want == providerFailureAuth || tc.want == providerFailureQuota
			if got.Pauses() != wantPause {
				t.Fatalf("Pauses = %t, want %t", got.Pauses(), wantPause)
			}
		})
	}
}

func TestClassifyProviderFailureIgnoresSuccessfulRun(t *testing.T) {
	got := classifyProviderFailure(executor.Result{Output: "API error (401): invalid_api_key", StopReason: "completed"})
	if got != providerFailureNone {
		t.Fatalf("successful run classified as %s", got)
	}
}

// A rejected gateway pauses the project so no further round burns on a dead
// credential; a rate limit must not pause, because the key is still good.
func TestProviderFailurePauseBoundary(t *testing.T) {
	for _, tc := range []struct {
		name   string
		output string
		pauses bool
	}{
		{"auth", "API error (401): invalid_api_key", true},
		{"quota", "API error (402): Insufficient Balance", true},
		{"rate", "API error (429): rate limit", false},
		{"transient", "API error (500): upstream error", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newWorkerFixture(t)
			f.srv.afterProviderFailure("", "", model.RunFailed, executor.Result{IsError: true, Output: tc.output, StopReason: "error"})
			if got := f.srv.paused.Load(); got != tc.pauses {
				t.Fatalf("paused = %t, want %t", got, tc.pauses)
			}
		})
	}
}

// S3 甲-1 复现：journal 里混着外壳自写的本地错误行（ErrorSource=shell，如
// 「媒体保全：… i/o timeout」）与 harness 的 provider 合同行。运行真实失败是
// Transient（500，不暂停），若把本地行读进分类文本，"i/o timeout" 会命中
// Timeout 规则把项目按「模型请求超时」暂停。按 ErrorSource 过滤后本地行不再
// 进证据，harness 的 provider 行照常进（对照断言）。
func TestLocalShellErrorsNeverBecomeProviderEvidence(t *testing.T) {
	f := newWorkerFixture(t)
	runID := "r_evallocal"
	dir := filepath.Join(f.srv.DataDir, "runs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	localLine, _ := json.Marshal(executor.Event{
		Kind: executor.KindError, Text: "媒体保全：dial tcp 10.0.0.5:443: i/o timeout",
		ErrorSource: executor.ErrorSourceShell,
	})
	plainLine, _ := json.Marshal(executor.Event{
		Kind: executor.KindToolResult, Text: "tool said: i/o timeout",
	})
	journal := strings.Join([]string{string(localLine), string(plainLine)}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, runID+".jsonl"), []byte(journal), 0o644); err != nil {
		t.Fatal(err)
	}

	evidence := f.srv.providerErrorEvidence(runID)
	if strings.Contains(evidence, "媒体保全") {
		t.Fatalf("shell-written local error leaked into the evidence: %q", evidence)
	}
	if strings.Contains(evidence, "tool said") {
		t.Fatalf("non-error event leaked into the evidence: %q", evidence)
	}

	// The run itself failed as Transient (500): with the local line filtered
	// out the class stays transient and the project keeps running — before the
	// filter, the journal's "i/o timeout" row read as a provider timeout.
	f.srv.afterProviderFailure(runID, "", model.RunFailed, executor.Result{
		IsError: true, Output: "API error (500): internal server error", StopReason: "error",
	})
	if f.srv.paused.Load() {
		t.Fatal("a transient failure was paused because a shell-local timeout line reached the classifier")
	}
	if f.srv.ModelFaultClassOf() != "" {
		t.Fatalf("model fault class = %q, want empty for a non-pausing failure", f.srv.ModelFaultClassOf())
	}

	// 对照：journal 里有一条 harness 写的 provider 401 行——它必须照常进证据，
	// 让这次失败按 auth 暂停。过滤只删外壳自写行，不删 provider 合同行。
	harnessLine, _ := json.Marshal(executor.Event{
		Kind: executor.KindError, Text: "API error (401): invalid api key",
	})
	f2Journal := strings.Join([]string{string(localLine), string(harnessLine)}, "\n") + "\n"
	f2 := newWorkerFixture(t)
	dir2 := filepath.Join(f2.srv.DataDir, "runs")
	if err := os.MkdirAll(dir2, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir2, runID+".jsonl"), []byte(f2Journal), 0o644); err != nil {
		t.Fatal(err)
	}
	f2.srv.afterProviderFailure(runID, "", model.RunFailed, executor.Result{
		IsError: true, Output: "API error (401): invalid api key", StopReason: "error",
	})
	if !f2.srv.paused.Load() || f2.srv.ModelFaultClassOf() != "auth" {
		t.Fatalf("harness provider 401 did not pause as auth: paused=%t class=%q",
			f2.srv.paused.Load(), f2.srv.ModelFaultClassOf())
	}
}
