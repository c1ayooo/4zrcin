package decider

import (
	"context"
	"strings"
	"testing"
)

// The runner is what turns the Capacity callback into the round prompt's
// headroom line. The prompt builder is tested on its own with a hand-filled
// RoundContext, so a runner that never asked the callback would send rounds
// with no line at all and nothing else would fail.
func TestRunnerFeedsRoundCapacityFromTheCallback(t *testing.T) {
	r := NewRunner(newStore(t), nil, "")
	r.ModelName = "fixture"
	running, limit := 2, 3
	r.Capacity = func() (int, int) { return running, limit }
	var prompts []string
	r.Commander = func(_ context.Context, prompt string, _ bool) (RoundResult, error) {
		prompts = append(prompts, prompt)
		return RoundResult{Tokens: 1}, nil
	}
	r.Run(context.Background(), "manual", true)
	if len(prompts) != 1 || !strings.Contains(prompts[0], "并发：上限 3，在跑 2，空闲 1。") {
		t.Fatalf("the round prompt lacks the headroom the callback reported:\n%s", prompts)
	}

	// Read per round: a runtime-settings change must reach the next prompt.
	running, limit = 3, 0
	r.Run(context.Background(), "manual", true)
	if len(prompts) != 2 || !strings.Contains(prompts[1], "并发：上限不限，在跑 3，空闲不限。") {
		t.Fatalf("the second round did not re-read the headroom:\n%s", prompts)
	}
}

// A caller with no lifecycle to ask (nil callback) sends no line rather than a
// made-up number.
func TestRunnerOmitsCapacityWithoutACallback(t *testing.T) {
	r := NewRunner(newStore(t), nil, "")
	r.ModelName = "fixture"
	var prompt string
	r.Commander = func(_ context.Context, p string, _ bool) (RoundResult, error) {
		prompt = p
		return RoundResult{Tokens: 1}, nil
	}
	d := r.Run(context.Background(), "manual", true)
	if prompt == "" {
		t.Fatalf("the fixture round never reached the commander: %+v", d)
	}
	if strings.Contains(prompt, "并发：上限") {
		t.Fatalf("a round without a capacity callback must carry no headroom line:\n%s", prompt)
	}
}
