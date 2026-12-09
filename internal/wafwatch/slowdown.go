// The dispatch-side of the WAF slowdown (the second WAF phase): whether one
// dispatch is the resumed-after-WAF run, and at what interval. The state is
// derived from the ledger at dispatch time — an intent that carries an
// already-resolved WAF operator wait is exactly the wake the operator's 继续
// produced — so no new flag is stored and the condition cannot outlive the
// wait it derives from.
package wafwatch

import (
	"github.com/c1ayooo/4zcontrol/wafpolicy"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// SlowdownOf reports the outbound minimum interval (ms) this dispatch must
// carry to the node. ok is true only when the intent's operator wait is a
// WAF wait the operator already resolved (completed or unavailable — the
// slowdown is the conservative direction either way) and the policy
// configures a positive interval. Everything else dispatches unpaced: an
// unfinished wait, an executor's own human request, a nil or interval-less
// policy.
func SlowdownOf(in model.Intent, cfg *wafpolicy.Config) (ms int, ok bool) {
	if cfg == nil || in.Wait == nil || in.Wait.Operator == nil ||
		in.Wait.Operator.Kind != "waf" || in.Wait.Operator.CompletedAt == nil {
		return 0, false
	}
	if cfg.SlowdownMS <= 0 {
		return 0, false
	}
	return cfg.SlowdownMS, true
}
