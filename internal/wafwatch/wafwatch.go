// Package wafwatch assembles one captured HTTP exchange into a WAF
// identification decision under the project's own policy. It is the shell
// side of wafpolicy: the node's captured flow event is the evidence, the
// operator's configuration (status-code groups and challenge features) is
// the threshold, and a confirmed verdict is a pause decision for the one
// intent the flow belonged to. There is no fingerprint input in this first
// cut — status codes and challenge features only — so the verdict space is
// none or confirmed. The dispatch-side of the outbound slowdown (the second
// phase) also lives here: SlowdownOf derives whether one dispatch is the
// resumed-after-WAF turn and at what interval. Nothing here reroutes
// traffic.
package wafwatch

import (
	"fmt"
	"strings"

	"github.com/c1ayooo/4zcontrol/wafpolicy"
	"github.com/c1ayooo/4zrcin/internal/aop/traffic"
)

// Judge collapses one captured flow into a pause decision under cfg. A nil
// cfg is the configured-off state: no identification, no pause. A cfg that
// fails its own validation is reported through err and ignored, the way other
// hand-edited settings are (a typo must not silently become "no fence", but
// it must not crash the event loop either). The reason is only meaningful
// when pause is true.
func Judge(cfg *wafpolicy.Config, flow *traffic.Flow) (pause bool, reason wafpolicy.Reason, err error) {
	if cfg == nil {
		return false, wafpolicy.ReasonNone, nil
	}
	thresholds, err := wafpolicy.Validate(*cfg)
	if err != nil {
		return false, wafpolicy.ReasonNone, fmt.Errorf("waf_policy 配置无效：%v", err)
	}
	verdict, reason := wafpolicy.Evaluate(DetectionFromFlow(*cfg, flow), thresholds)
	return wafpolicy.ShouldPause(verdict, reason).Pause, reason, nil
}

// DetectionFromFlow assembles one Detection round from a captured exchange:
// the response status code, and the challenge flag — true when any configured
// feature string appears in the response body as a substring. Features match
// the raw bytes the operator wrote, verbatim; an exchange without a response
// carries no status and no challenge.
// maxChallengeScanBytes bounds how much of one response body the challenge
// scan reads. The capture side retains up to 8 MiB per side
// (cyber-harness/pkg/config DefaultBodyMaxBytes); scanning all of it per
// feature is wasted work — WAF challenge pages carry their markers in the
// head. The cut can split a multi-byte rune or push a late marker out of
// view: that lands as "no challenge confirmed", the conservative answer.
const maxChallengeScanBytes = 256 << 10

func DetectionFromFlow(cfg wafpolicy.Config, flow *traffic.Flow) wafpolicy.Detection {
	d := wafpolicy.Detection{}
	if flow == nil || flow.GetResponse() == nil {
		return d
	}
	d.StatusCode = int(flow.GetResponse().GetStatusCode())
	body := flow.GetResponse().GetBody()
	if len(body) > maxChallengeScanBytes {
		body = body[:maxChallengeScanBytes]
	}
	for _, feature := range cfg.ChallengeFeatures {
		if strings.Contains(string(body), feature) {
			d.Challenge = true
			break
		}
	}
	return d
}

// ReasonLabel is the fixed reason-to-文案 mapping the console badge and the
// pause message share: blocked → WAF 封禁, challenge → WAF 挑战,
// rate_limited → WAF 限流.
func ReasonLabel(reason wafpolicy.Reason) string {
	switch reason {
	case wafpolicy.ReasonBlocked:
		return "WAF 封禁"
	case wafpolicy.ReasonChallenge:
		return "WAF 挑战"
	case wafpolicy.ReasonRateLimited:
		return "WAF 限流"
	default:
		return ""
	}
}
