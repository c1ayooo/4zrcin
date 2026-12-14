package decider

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/retrieval"
)

func TestFailedGlobalCallRetainsEventsAndBacksOffAutomaticCalls(t *testing.T) {
	s := newStore(t)
	_, _ = s.AddGoal(model.Goal{Statement: "goal"})
	r := NewRunner(s, nil, "")
	r.ModelName = "fixture"
	calls := 0
	r.Commander = func(context.Context, string, bool) (RoundResult, error) {
		calls++
		return RoundResult{}, errors.New("API unavailable")
	}
	before := s.CommanderAttention().DeliveredThrough
	d := r.Run(context.Background(), "operator", true)
	if d == nil || d.Error == "" || d.AttentionDelivered {
		t.Fatal("failure was marked delivered")
	}
	if s.CommanderAttention().DeliveredThrough != before {
		t.Fatal("failed API consumed events")
	}
	if r.Run(context.Background(), "fact", false) != nil || calls != 1 {
		t.Fatal("failure storm bypassed recovery backoff")
	}
	r.Pause()
	if r.Run(context.Background(), "operator", true) != nil {
		t.Fatal("forced call bypassed pause")
	}
	r.Resume()
	r.Commander = func(context.Context, string, bool) (RoundResult, error) {
		calls++
		d, _ := s.PendingDelivery("commander")
		return RoundResult{}, s.AcknowledgeDelivery("commander", d.ID)
	}
	if got := r.Run(context.Background(), "operator", true); got == nil || !got.AttentionDelivered || calls != 2 {
		t.Fatal("recovery did not consume original demand")
	}
}

func TestPauseDuringSuccessfulTransportDoesNotConsumeEvents(t *testing.T) {
	s := newStore(t)
	_, _ = s.AddGoal(model.Goal{Statement: "goal"})
	r := NewRunner(s, nil, "")
	r.ModelName = "fixture"
	r.Commander = func(context.Context, string, bool) (RoundResult, error) { r.Pause(); return RoundResult{}, nil }
	d := r.Run(context.Background(), "operator", true)
	if d == nil || d.AttentionDelivered || s.CommanderAttention().DeliveredThrough != 0 {
		t.Fatal("pause consumed pending events")
	}
	ctx, err := retrieval.WorkingContext(s, "commander")
	if err != nil || ctx.DeliveryID == "" {
		t.Fatal("pause lost pending input")
	}
}

func TestEventArrivingDuringRoundRemainsForNextGlobalDecision(t *testing.T) {
	s := newStore(t)
	_, _ = s.AddGoal(model.Goal{Statement: "first"})
	r := NewRunner(s, nil, "")
	r.ModelName = "fixture"
	r.Commander = func(context.Context, string, bool) (RoundResult, error) {
		d, _ := s.PendingDelivery("commander")
		if err := s.AcknowledgeDelivery("commander", d.ID); err != nil {
			return RoundResult{}, err
		}
		_, err := s.AddGoal(model.Goal{Statement: "arrived during round"})
		return RoundResult{}, err
	}
	if d := r.Run(context.Background(), "operator", true); d == nil || !d.AttentionDelivered {
		t.Fatal("first delivery failed")
	}
	if len(s.CommanderAttention().Reasons) == 0 {
		t.Fatal("round consumed an event it did not receive")
	}
}

func TestRestartedRunnerFindsPendingGlobalEventAfterAPIError(t *testing.T) {
	s := newStore(t)
	_, _ = s.AddGoal(model.Goal{Statement: "goal"})
	r := NewRunner(s, nil, "")
	r.ModelName = "fixture"
	r.Commander = func(context.Context, string, bool) (RoundResult, error) {
		return RoundResult{}, errors.New("API unavailable")
	}
	r.Run(context.Background(), "operator", true)
	next := NewRunner(s, nil, "")
	next.ModelName = "fixture"
	next.Heartbeat = time.Millisecond
	next.Commander = func(context.Context, string, bool) (RoundResult, error) {
		d, _ := s.PendingDelivery("commander")
		return RoundResult{}, s.AcknowledgeDelivery("commander", d.ID)
	}
	if d := next.Run(context.Background(), "heartbeat", false); d == nil || !d.AttentionDelivered {
		t.Fatal("runner restart lost durable demand")
	}
}

// R12: a direction whose last run failed (pending, no stop actor, the failure
// recorded) waits for a decision, so it triggers attention. A direction someone
// stopped carries the actor on the row — a decision already made — and must not
// spend a round.
func TestNeedsAttentionForFailedPendingNotForStopped(t *testing.T) {
	st := newStore(t)
	r := NewRunner(st, nil, "")

	failed, err := st.CreateIntent(model.Intent{Title: "上一轮失败"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(failed.ID, func(i *model.Intent) {
		i.StoppedReason = "运行失败：传输"
	}); err != nil {
		t.Fatal(err)
	}
	if !r.needsAttention() {
		t.Fatal("a last-round failure must wake the commander: only a decision continues it")
	}

	if _, err := st.UpdateIntent(failed.ID, func(i *model.Intent) {
		i.StoppedBy = model.StopActorWatchdog
	}); err != nil {
		t.Fatal(err)
	}
	if r.needsAttention() {
		t.Fatal("a watchdog-stopped direction is a decision already made; it must not wake the commander")
	}

	// Queued work still wakes the loop: dispatching it is this loop's job.
	if _, err := st.CreateIntent(model.Intent{Title: "排队中的方向"}); err != nil {
		t.Fatal(err)
	}
	if !r.needsAttention() {
		t.Fatal("queued work must wake the commander")
	}
}

// M1: a failed pending direction is the only thing in the ledger — no goal, no
// other work. The "fact" wake must reach the model: the attention reason the
// store raises for the unowned failure is the round's input, and the round must
// not be refused at the reasons gate. Before the fix the round returned nil
// without a single model call and the activity card claimed local progress.
func TestRunReachesTheModelForAFailedPendingDirection(t *testing.T) {
	st := newStore(t)
	in, err := st.CreateIntent(model.Intent{Title: "上一轮失败的方向"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		r.Status = model.RunFailed
		r.ExitReason = "拨号失败"
		ended := time.Now()
		r.EndedAt = &ended
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SettleIntentForRun(in.ID, run.ID, model.RunFailed); err != nil {
		t.Fatal(err)
	}

	r := NewRunner(st, nil, "")
	r.ModelName, r.Debounce, r.Heartbeat = "fixture", time.Millisecond, time.Hour
	calls := 0
	var prompts []string
	r.Commander = func(_ context.Context, p string, _ bool) (RoundResult, error) {
		calls++
		prompts = append(prompts, p)
		return RoundResult{}, nil
	}
	if d := r.Run(context.Background(), "fact", false); d == nil {
		t.Fatalf("the round was refused for a failed pending direction; activity=%+v", r.Status().Activity)
	}
	if calls != 1 {
		t.Fatalf("commander calls = %d, want 1", calls)
	}
	last := r.Status().LastAttention
	found := false
	for _, a := range last {
		if a.IntentID == in.ID && strings.Contains(a.Detail, "运行失败") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the round's attention lost the failure reason: %+v", last)
	}
}
