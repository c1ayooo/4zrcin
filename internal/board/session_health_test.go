package board

// Session health on the board: the pulse must carry the lossy-memory and
// acceptance counters, and the attention must appear only after a threshold.
// The attention is material for the commander, so these tests also pin that it
// is not a stop: nothing here expects the run to change status.

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

func runningTask(t *testing.T, st *store.Store) (model.Intent, model.Run) {
	t.Helper()
	in, err := st.CreateIntent(model.Intent{Title: "长会话", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local", Status: model.RunRunning})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusRunning
		i.RunID = run.ID
	}); err != nil {
		t.Fatal(err)
	}
	return in, run
}

// A run that has compacted twice and failed two eval rounds carries both
// counters in its pulse and gets one attention row. The row is a suggestion:
// the trigger list is machine-readable, the text names the choice, and the run
// status is untouched.
func TestBuildSessionHealthPulseAndAttention(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	in, run := runningTask(t, st)

	// Fresh run: no threshold, no attention. This is the false-positive guard.
	if v := Build(st, 20); len(v.RunAttention) != 0 {
		t.Fatalf("fresh run already has attention: %+v", v.RunAttention)
	}

	compactedAt := time.Now().Add(-5 * time.Minute)
	acceptedAt := time.Now().Add(-time.Minute)
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		r.Compactions = 2
		r.LastCompactionAt = &compactedAt
		r.LastAcceptanceAt = &acceptedAt
		r.DryEvalRounds = 2
		r.HandoffRecommended = true
		r.HandoffReasons = []string{model.HandoffReasonCompactions, model.HandoffReasonDryEvalRounds}
	}); err != nil {
		t.Fatal(err)
	}

	v := Build(st, 20)
	if len(v.Running) != 1 || v.Running[0].Pulse == nil {
		t.Fatalf("running = %+v", v.Running)
	}
	p := v.Running[0].Pulse
	if p.Compactions != 2 || p.DryEvalRounds != 2 || p.LastCompactionAt == nil || p.LastAcceptanceAt == nil {
		t.Fatalf("pulse lost session health: %+v", p)
	}
	if len(v.RunAttention) != 1 {
		t.Fatalf("attention = %+v, want one row", v.RunAttention)
	}
	a := v.RunAttention[0]
	if a.Run != run.ID || a.IntentID != in.ID {
		t.Fatalf("attention identity = %+v", a)
	}
	if !slices.Contains(a.Reasons, model.HandoffReasonCompactions) || !slices.Contains(a.Reasons, model.HandoffReasonDryEvalRounds) {
		t.Fatalf("attention reasons = %v", a.Reasons)
	}
	if slices.Contains(a.Reasons, AcceptanceStaleReason) {
		t.Fatalf("a recent acceptance verdict still produced the stale reason: %v", a.Reasons)
	}
	if !strings.Contains(a.Detail, "考虑换执行者接手或收口") || !strings.Contains(a.Detail, "不自动停止") {
		t.Fatalf("attention detail = %q", a.Detail)
	}

	// A fact declared while the run works is progress, not an acceptance
	// verdict: it must not erase the lossy-memory signal. (The pulse's
	// declared_facts and the attention are different facts about the run.)
	if _, err := st.AddFact(model.Fact{IntentID: in.ID, Title: "运行中声明的发现"}); err != nil {
		t.Fatal(err)
	}
	if v := Build(st, 20); len(v.RunAttention) != 1 {
		t.Fatalf("a fact cleared the session-health attention: %+v", v.RunAttention)
	}

	// After settlement the recommendation stays with the direction: a pending
	// direction whose last run crossed the threshold must show the note in the
	// next round, otherwise the commander only sees it while the worker lives.
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) { r.Status = model.RunDone }); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusPending
		i.RunID = run.ID
	}); err != nil {
		t.Fatal(err)
	}
	v = Build(st, 20)
	if len(v.RunAttention) != 1 || v.RunAttention[0].Run != run.ID {
		t.Fatalf("settled recommendation disappeared from the board: %+v", v.RunAttention)
	}
	if !strings.Contains(v.RunAttention[0].Detail, "已记录交接建议") {
		t.Fatalf("settled attention detail = %q", v.RunAttention[0].Detail)
	}
}

// Without any verdict the acceptance clock starts at the run's start: a run
// with no eval configured must still become visible after the stale window.
func TestRunAttentionStaleAcceptanceStartsAtRunStart(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_, run := runningTask(t, st)
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		r.StartedAt = time.Now().Add(-40 * time.Minute)
		// Below both handoff thresholds: the stale clock is the only trigger.
		r.Compactions = 1
		r.DryEvalRounds = 1
	}); err != nil {
		t.Fatal(err)
	}

	v := Build(st, 20)
	if len(v.RunAttention) != 1 {
		t.Fatalf("attention = %+v, want the stale verdict row", v.RunAttention)
	}
	a := v.RunAttention[0]
	if !slices.Equal(a.Reasons, []string{AcceptanceStaleReason}) {
		t.Fatalf("reasons = %v, want only %s", a.Reasons, AcceptanceStaleReason)
	}
	if !strings.Contains(a.Detail, "没有验收评估结论") {
		t.Fatalf("detail = %q", a.Detail)
	}
}
