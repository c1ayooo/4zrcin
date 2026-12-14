package wafwatch

import (
	"testing"
	"time"

	"github.com/c1ayooo/4zcontrol/wafpolicy"
	"github.com/c1ayooo/4zrcin/internal/model"
)

func resolvedWafWait(kind string, completed bool) *model.Wait {
	w := &model.Wait{Operator: &model.OperatorWait{Kind: kind, ID: "op1"}}
	if completed {
		now := time.Now()
		w.Operator.CompletedAt = &now
	}
	return w
}

// TestSlowdownOfPacesResumedWafIntent pins the trigger: a dispatch that
// consumes an already-resolved WAF operator wait is the resumed run, and it
// paces at the policy's configured interval.
func TestSlowdownOfPacesResumedWafIntent(t *testing.T) {
	in := model.Intent{Wait: resolvedWafWait("waf", true)}
	cfg := &wafpolicy.Config{Version: wafpolicy.ConfigVersion, SlowdownMS: 1500}
	ms, ok := SlowdownOf(in, cfg)
	if !ok || ms != 1500 {
		t.Fatalf("SlowdownOf = %d ok=%v, want 1500 true", ms, ok)
	}
}

// TestSlowdownOfRefusesUnresolvedAndForeignWaits pins the scoping: an
// unfinished WAF wait (the operator has not clicked 继续), an executor's own
// human request, and a policy without an interval all dispatch unpaced.
func TestSlowdownOfRefusesUnresolvedAndForeignWaits(t *testing.T) {
	cfg := &wafpolicy.Config{Version: wafpolicy.ConfigVersion, SlowdownMS: 1500}
	cases := []struct {
		name string
		in   model.Intent
	}{
		{"unfinished waf wait", model.Intent{Wait: resolvedWafWait("waf", false)}},
		{"executor human request", model.Intent{Wait: resolvedWafWait("", true)}},
		{"no wait", model.Intent{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := SlowdownOf(tc.in, cfg); ok {
				t.Fatalf("%s must dispatch unpaced", tc.name)
			}
		})
	}
}

// TestSlowdownOfRefusesUnsetInterval pins the no-preset rule: a resolved WAF
// wait with no configured interval dispatches unpaced — the operator opted
// out by leaving the field empty, and the shell never invents a number.
func TestSlowdownOfRefusesUnsetInterval(t *testing.T) {
	in := model.Intent{Wait: resolvedWafWait("waf", true)}
	if _, ok := SlowdownOf(in, nil); ok {
		t.Fatal("nil policy must dispatch unpaced")
	}
	if _, ok := SlowdownOf(in, &wafpolicy.Config{Version: wafpolicy.ConfigVersion}); ok {
		t.Fatal("zero interval must dispatch unpaced")
	}
	if _, ok := SlowdownOf(in, &wafpolicy.Config{Version: wafpolicy.ConfigVersion, SlowdownMS: -5}); ok {
		t.Fatal("negative interval must dispatch unpaced")
	}
}
