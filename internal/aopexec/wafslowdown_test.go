package aopexec

import (
	"context"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/executor"
)

// 4z: the request's WAF outbound slowdown reaches the hub as the pacing
// payload on the turn, and nothing else about the turn changes.
func TestRunCarriesTheWafSlowdownOfTheRequest(t *testing.T) {
	h := &fakeHost{sessions: map[string]bool{}, rejectTurn: true}
	ex, done := newFake(t, h)
	defer done()
	for _, tc := range []struct {
		name string
		ms   int
	}{
		{"slowed", 1500},
		{"not slowed", 0},
	} {
		work := t.TempDir()
		if _, err := ex.Run(context.Background(), executor.Request{
			IntentID: "in_1", Prompt: "继续", WorkDir: work, WafSlowdownMS: tc.ms,
		}, func(executor.Event) {}); err == nil {
			t.Fatalf("%s: want the fake host's protocol rejection", tc.name)
		}
		h.mu.Lock()
		got := h.wafSlowdowns[len(h.wafSlowdowns)-1]
		h.mu.Unlock()
		if got != tc.ms {
			t.Fatalf("%s: the hub saw min_interval_ms=%d, want %d", tc.name, got, tc.ms)
		}
	}
}
