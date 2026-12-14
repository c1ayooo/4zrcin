package wafwatch

import (
	"strings"
	"testing"

	"github.com/c1ayooo/4zcontrol/wafpolicy"
	"github.com/c1ayooo/4zrcin/internal/aop/traffic"
)

func flowWith(status int32, body string) *traffic.Flow {
	return &traffic.Flow{
		Request:  &traffic.HttpRequest{Url: "https://target.example.com/login"},
		Response: &traffic.HttpResponse{StatusCode: status, Body: []byte(body)},
	}
}

func blockedOnly() *wafpolicy.Config {
	return &wafpolicy.Config{
		Version:         wafpolicy.ConfigVersion,
		BlockedStatuses: []int{403},
	}
}

// Judge must confirm from the status-code path alone: the operator's
// blocked_statuses group turns a captured 403 into a confirmed pause.
func TestJudgeConfirmsFromStatusPath(t *testing.T) {
	pause, reason, err := Judge(blockedOnly(), flowWith(403, ""))
	if err != nil {
		t.Fatalf("Judge: %v", err)
	}
	if !pause || reason != wafpolicy.ReasonBlocked {
		t.Fatalf("pause=%v reason=%v, want confirmed/blocked", pause, reason)
	}
}

// The challenge path needs no status at all: a feature substring in the
// response body confirms, whatever the status code is.
func TestJudgeConfirmsFromChallengeFeature(t *testing.T) {
	cfg := &wafpolicy.Config{
		Version:           wafpolicy.ConfigVersion,
		ChallengeFeatures: []string{"请完成安全验证"},
	}
	pause, reason, err := Judge(cfg, flowWith(200, "<html>请完成安全验证</html>"))
	if err != nil {
		t.Fatalf("Judge: %v", err)
	}
	if !pause || reason != wafpolicy.ReasonChallenge {
		t.Fatalf("pause=%v reason=%v, want confirmed/challenge", pause, reason)
	}
	// a body without the feature is not a challenge, even on the same status
	pause, reason, err = Judge(cfg, flowWith(200, "<html>normal page</html>"))
	if err != nil {
		t.Fatalf("Judge: %v", err)
	}
	if pause {
		t.Fatalf("ordinary 200 confirmed: pause=%v reason=%v", pause, reason)
	}
}

// The rate-limited path reports its own reason: 429 under the rate group is
// confirmed/rate_limited, not blocked.
func TestJudgeReportsRateLimitReason(t *testing.T) {
	cfg := &wafpolicy.Config{
		Version:             wafpolicy.ConfigVersion,
		RateLimitedStatuses: []int{429},
	}
	pause, reason, err := Judge(cfg, flowWith(429, ""))
	if err != nil {
		t.Fatalf("Judge: %v", err)
	}
	if !pause || reason != wafpolicy.ReasonRateLimited {
		t.Fatalf("pause=%v reason=%v, want confirmed/rate_limited", pause, reason)
	}
}

// A nil policy is the configured-off state: nothing pauses, nothing errors.
func TestJudgeWithoutConfigNeverPauses(t *testing.T) {
	pause, _, err := Judge(nil, flowWith(403, ""))
	if err != nil {
		t.Fatalf("Judge(nil): %v", err)
	}
	if pause {
		t.Fatal("nil policy paused a flow")
	}
}

// An invalid policy is reported and ignored: the typo must not crash the
// event loop and must not silently become a fence either.
func TestJudgeWithInvalidConfigIsAnError(t *testing.T) {
	cfg := &wafpolicy.Config{Version: 99}
	pause, _, err := Judge(cfg, flowWith(403, ""))
	if err == nil {
		t.Fatal("Judge(invalid config): want error")
	}
	if pause {
		t.Fatal("invalid config paused a flow")
	}
}

// ReasonLabel is the fixed badge mapping the console and the pause message
// share; an unknown reason labels empty instead of guessing.
func TestReasonLabelMapping(t *testing.T) {
	cases := map[wafpolicy.Reason]string{
		wafpolicy.ReasonBlocked:     "WAF 封禁",
		wafpolicy.ReasonChallenge:   "WAF 挑战",
		wafpolicy.ReasonRateLimited: "WAF 限流",
		wafpolicy.ReasonNone:        "",
		wafpolicy.Reason(42):        "",
	}
	for reason, want := range cases {
		if got := ReasonLabel(reason); got != want {
			t.Errorf("ReasonLabel(%d) = %q, want %q", int(reason), got, want)
		}
	}
}

// An exchange without a response carries no status and no challenge: it can
// never confirm.
func TestJudgeWithoutResponseNeverConfirms(t *testing.T) {
	cfg := &wafpolicy.Config{
		Version:           wafpolicy.ConfigVersion,
		BlockedStatuses:   []int{403},
		ChallengeFeatures: []string{"请完成安全验证"},
	}
	flow := &traffic.Flow{Request: &traffic.HttpRequest{Url: "https://target.example.com/"}}
	pause, _, err := Judge(cfg, flow)
	if err != nil {
		t.Fatalf("Judge: %v", err)
	}
	if pause {
		t.Fatal("response-less flow confirmed")
	}
}

// 挑战特征只扫正文前 maxChallengeScanBytes（256 KiB）：标记整体落在截断点之前
// 才确认；落在之后、或被截断点切开，都按「未确认挑战」处理——保守方向是漏判
// 不停驻，不会误停。这两条把一个有意的取舍钉住：上限或方向改了而文档
// （docs/01-architecture.md 的 WAF 段）没跟上时，这里会红。
func TestChallengeScanStopsAtTheCap(t *testing.T) {
	// The value itself is pinned too: the cases below are laid out relative to
	// the constant, so a silently raised cap would keep them green.
	if maxChallengeScanBytes != 256<<10 {
		t.Fatalf("maxChallengeScanBytes = %d, want the documented 256 KiB", maxChallengeScanBytes)
	}
	cfg := &wafpolicy.Config{Version: wafpolicy.ConfigVersion, ChallengeFeatures: []string{"cf-marker"}}
	const feature = "cf-marker"
	pad := strings.Repeat("x", maxChallengeScanBytes)

	// 标记紧贴截断点之前、完整可见：确认。
	head := pad[:maxChallengeScanBytes-len(feature)] + feature
	if d := DetectionFromFlow(*cfg, flowWith(200, head+" trailing bytes beyond the cap")); !d.Challenge {
		t.Fatal("a marker wholly inside the scanned head must confirm")
	}
	// 标记从截断点之后才开始：不确认。
	if d := DetectionFromFlow(*cfg, flowWith(200, pad+feature)); d.Challenge {
		t.Fatal("a marker beyond the scanned head must not confirm")
	}
	// 标记被截断点切开：不确认。
	if d := DetectionFromFlow(*cfg, flowWith(200, pad[:maxChallengeScanBytes-3]+feature)); d.Challenge {
		t.Fatal("a marker split by the cut must not confirm")
	}
}
