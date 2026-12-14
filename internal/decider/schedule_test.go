package decider

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/store"
)

// observed is what the stub commander saw: the round's prompt and the wake that
// started it. Activity carries the wake when the round starts, before the model
// is called.
type observed struct {
	prompt string
	wake   string
}

// startScheduleRunner runs a real loop with a fast retry base and no heartbeat,
// so a round happens only for a wake or for the timer under test.
func startScheduleRunner(
	t *testing.T,
	st *store.Store,
	commander func(r *Runner, prompt string) (RoundResult, error),
) (*Runner, chan observed) {
	t.Helper()
	seen := make(chan observed, 16)
	var r *Runner
	r = NewRunner(st, nil, "")
	r.ModelName = "fixture"
	r.Debounce = time.Millisecond
	r.Heartbeat = time.Hour
	r.RetryBase = 15 * time.Millisecond
	r.Session = func() RoundContext { return RoundContext{Resume: true} }
	r.Commander = func(_ context.Context, prompt string, _ bool) (RoundResult, error) {
		seen <- observed{prompt: prompt, wake: r.Status().Activity.Wake}
		return commander(r, prompt)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); r.Wait() })
	r.Start(ctx)
	return r, seen
}

func nextRound(t *testing.T, seen chan observed, what string) observed {
	t.Helper()
	select {
	case got := <-seen:
		return got
	case <-time.After(5 * time.Second):
		t.Fatalf("no round for %s", what)
	}
	return observed{}
}

func noRound(t *testing.T, seen chan observed, within time.Duration, why string) {
	t.Helper()
	select {
	case got := <-seen:
		t.Fatalf("%s: a round ran (wake %q): %.200s", why, got.wake, got.prompt)
	case <-time.After(within):
	}
}

func TestRetryBackoffDoublesAndCapsAtHeartbeat(t *testing.T) {
	base := 30 * time.Second
	for _, tc := range []struct {
		failures  int
		heartbeat time.Duration
		want      time.Duration
	}{
		{1, 5 * time.Minute, 30 * time.Second},
		{2, 5 * time.Minute, 60 * time.Second},
		{3, 5 * time.Minute, 120 * time.Second},
		{4, 5 * time.Minute, 240 * time.Second},
		{5, 5 * time.Minute, 5 * time.Minute},
		{40, 5 * time.Minute, 5 * time.Minute},
		// A short idle cadence caps the growth sooner.
		{1, time.Minute, 30 * time.Second},
		{2, time.Minute, 60 * time.Second},
		{3, time.Minute, time.Minute},
		// No cap must not overflow into a negative wait: growth stops at the
		// last doubling that still fits.
		{1000, 0, 30 * time.Second << 28},
	} {
		if got := retryBackoff(tc.failures, base, tc.heartbeat); got != tc.want {
			t.Fatalf("retryBackoff(%d, %s) = %s, want %s", tc.failures, tc.heartbeat, got, tc.want)
		}
	}
	if got := retryBackoff(1, 0, 0); got != 30*time.Second {
		t.Fatalf("a zero base = %s, want the 30s default", got)
	}
}

// A round that fails to deliver keeps its events and used to wait for the next
// five-minute heartbeat to be tried again: retryAfter said 30 seconds, but
// nothing but a wake ever looked at it. The loop now owns that wait.
func TestUndeliveredRoundRetriesWithoutWaitingForTheHeartbeat(t *testing.T) {
	st := openVerifyStore(t)
	verifyGoal(t, st)
	calls := 0
	r, seen := startScheduleRunner(t, st, func(*Runner, string) (RoundResult, error) {
		calls++
		if calls == 1 {
			return RoundResult{}, errors.New("executor transport reset")
		}
		return RoundResult{}, nil
	})
	r.Wake("operator")

	first := nextRound(t, seen, "the operator round")
	if first.wake != "operator" {
		t.Fatalf("first wake = %q", first.wake)
	}
	second := nextRound(t, seen, "the automatic retry")
	if second.wake != wakeRetry {
		t.Fatalf("retry wake = %q, want %q", second.wake, wakeRetry)
	}
	// The retry delivered the demand the failed round left behind, so nothing
	// further is owed and nothing else wakes the commander.
	noRound(t, seen, 150*time.Millisecond, "a delivered retry")
	if last := r.Status(); last.LastError != "" || !last.AttentionDelivered {
		t.Fatalf("the retry did not deliver the preserved demand: error=%q delivered=%v", last.LastError, last.AttentionDelivered)
	}
}

// The backoff grows while a round keeps failing, so a gateway that stays down
// is not hammered at the base interval forever.
func TestRetryBackoffGrowsAcrossConsecutiveFailures(t *testing.T) {
	for _, tc := range []struct {
		heartbeat time.Duration
		want      []time.Duration
	}{
		{0, []time.Duration{30 * time.Second, 60 * time.Second, 120 * time.Second}},
		{time.Minute, []time.Duration{30 * time.Second, 60 * time.Second, time.Minute}},
	} {
		st := openVerifyStore(t)
		verifyGoal(t, st)
		now := time.Date(2026, 11, 30, 18, 0, 0, 0, time.UTC)
		r := verifyRunner(t, st, &now)
		r.Heartbeat = tc.heartbeat
		r.Commander = func(context.Context, string, bool) (RoundResult, error) {
			return RoundResult{}, errors.New("executor transport reset")
		}
		for i, want := range tc.want {
			// Forced rounds are not gated by the backoff, so each one records
			// the wait the next automatic attempt would see.
			r.Run(context.Background(), "operator", true)
			r.mu.Lock()
			got := r.retryAfter.Sub(now)
			r.mu.Unlock()
			if got != want {
				t.Fatalf("heartbeat %s: retry %d backoff = %s, want %s", tc.heartbeat, i+1, got, want)
			}
		}
	}
}

// The retry timer must not spin. When the retry finds no host to run on, Run
// stops at the dispatch gate before the model and moves nothing: the attempt
// is spent and the heartbeat keeps its cadence, instead of a zero wait firing
// again and again.
func TestRetryTimerDoesNotSpinWhenTheHostIsNotReady(t *testing.T) {
	st := openVerifyStore(t)
	verifyGoal(t, st)
	var checks, rounds atomic.Int32
	r, seen := startScheduleRunner(t, st, func(*Runner, string) (RoundResult, error) {
		rounds.Add(1)
		return RoundResult{}, errors.New("executor transport reset")
	})
	r.DispatchReady = func() error {
		// The first round finds a host; from then on the host is not ready.
		if checks.Add(1) > 1 {
			return errors.New("本机宿主未就绪")
		}
		return nil
	}
	r.Wake("operator")
	nextRound(t, seen, "the operator round")
	deadline := time.Now().Add(5 * time.Second)
	for checks.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	noRound(t, seen, 200*time.Millisecond, "a retry that found no host")
	r.mu.Lock()
	pending := r.retryPending
	r.mu.Unlock()
	if pending || checks.Load() != 2 || rounds.Load() != 1 {
		t.Fatalf("retryPending=%v dispatch checks=%d rounds=%d, want one spent retry", pending, checks.Load(), rounds.Load())
	}
}

// A round with no deadline set must not mention one. The tool is documented
// where the commander reads its API reference; the prompt carries the deadline
// only as a fact once the commander has chosen to set it, never as a reminder
// to set one.
func TestNoDeadlineNoDeadlineTextInTheRound(t *testing.T) {
	st := openVerifyStore(t)
	verifyGoal(t, st)
	r, seen := startScheduleRunner(t, st, func(*Runner, string) (RoundResult, error) { return RoundResult{}, nil })
	r.Wake("operator")
	got := nextRound(t, seen, "the operator round")
	if strings.Contains(got.prompt, "截止") || strings.Contains(got.prompt, "commander_deadline") {
		t.Fatalf("a round with no deadline set mentions one:\n%.400s", got.prompt)
	}
}

func TestBeatJitterStaysInsideTheFirstTenth(t *testing.T) {
	if got := beatJitter(0); got != 0 {
		t.Fatalf("no heartbeat, jitter = %s", got)
	}
	for range 200 {
		if got := beatJitter(5 * time.Minute); got < 0 || got >= 30*time.Second {
			t.Fatalf("jitter = %s, want [0, 30s)", got)
		}
	}
}

// A deadline the commander set for itself must wake it when nothing else would:
// the board is unchanged at that moment, so no attention reason exists for it.
// Exactly one round is bought, labelled as the deadline, and it carries the note
// the commander left for itself.
func TestDeadlineWakeBuysOneRoundAndCarriesTheNote(t *testing.T) {
	st := openVerifyStore(t)
	due := time.Now().Add(40 * time.Millisecond)
	if err := st.SetCommanderDeadline(due, "18:45 收口并写报告", "r_1"); err != nil {
		t.Fatal(err)
	}
	_, seen := startScheduleRunner(t, st, func(*Runner, string) (RoundResult, error) { return RoundResult{}, nil })

	got := nextRound(t, seen, "the deadline")
	if got.wake != wakeDeadline {
		t.Fatalf("deadline wake = %q, want %q", got.wake, wakeDeadline)
	}
	for _, want := range []string{
		`"code":"commander_deadline"`,
		"指挥官自设截止时间：" + due.Format(time.RFC3339),
		"已到，超过 不到 1 分钟",
		"备注：18:45 收口并写报告",
	} {
		if !strings.Contains(got.prompt, want) {
			t.Fatalf("deadline round lacks %q:\n%.600s", want, got.prompt)
		}
	}
	noRound(t, seen, 200*time.Millisecond, "an announced deadline")
}

// While the deadline is still ahead it is only a fact in every round, next to
// the current time: no round is bought for it and nothing tells the commander
// what to do about it.
func TestDeadlineAheadIsOnlyAFactInThePrompt(t *testing.T) {
	st := openVerifyStore(t)
	due := time.Now().Add(2 * time.Hour)
	if err := st.SetCommanderDeadline(due, "", "r_1"); err != nil {
		t.Fatal(err)
	}
	r, seen := startScheduleRunner(t, st, func(*Runner, string) (RoundResult, error) { return RoundResult{}, nil })
	noRound(t, seen, 150*time.Millisecond, "a deadline two hours ahead")

	// An operator round shows the line; the round's reason stays the operator's.
	r.Wake("operator")
	got := nextRound(t, seen, "the operator round")
	want := "指挥官自设截止时间：" + due.Format(time.RFC3339) + "（剩余 1 小时 "
	if !strings.Contains(got.prompt, want) {
		t.Fatalf("round lacks %q:\n%.600s", want, got.prompt)
	}
	if !strings.Contains(got.prompt, `"code":"explicit_wake"`) || strings.Contains(got.prompt, "commander_deadline") {
		t.Fatalf("a deadline ahead changed the round's reason:\n%.300s", got.prompt)
	}
}

// Moving the deadline arms a new wake for the new moment, and clearing it
// cancels the one that was pending: both reach the loop through Reschedule,
// which nudges the timer without buying a round.
func TestDeadlineMoveAndClearRescheduleTheTimer(t *testing.T) {
	st := openVerifyStore(t)
	r, seen := startScheduleRunner(t, st, func(*Runner, string) (RoundResult, error) { return RoundResult{}, nil })

	set := func(d time.Duration) {
		t.Helper()
		if err := st.SetCommanderDeadline(time.Now().Add(d), "提醒", "r_1"); err != nil {
			t.Fatal(err)
		}
		r.Reschedule()
	}
	set(30 * time.Millisecond)
	if got := nextRound(t, seen, "the first deadline"); got.wake != wakeDeadline {
		t.Fatalf("first wake = %q", got.wake)
	}
	set(30 * time.Millisecond)
	if got := nextRound(t, seen, "the moved deadline"); got.wake != wakeDeadline {
		t.Fatalf("second wake = %q", got.wake)
	}

	set(300 * time.Millisecond)
	if err := st.ClearCommanderDeadline(); err != nil {
		t.Fatal(err)
	}
	r.Reschedule()
	noRound(t, seen, 500*time.Millisecond, "a cleared deadline")
}
