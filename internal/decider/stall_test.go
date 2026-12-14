package decider

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

func stallAlerted(d *Decision) bool {
	for _, note := range d.Notes {
		if strings.Contains(note, "没有新增验收证据") {
			return true
		}
	}
	return false
}

// 用例①: a dry direction gets one alert at the threshold and no repeat after
// it. 用例②: one round with real ledger progress zeroes the count, and the next
// alert requires another full episode. The alert is an observation only: no
// direction is created, stopped or held for it.
func TestStallEscalatesOnceAndResetsOnProgress(t *testing.T) {
	st := newStore(t)
	r := NewRunner(st, nil, "")
	r.ModelName = "fixture"
	r.Commander = func(context.Context, string, bool) (RoundResult, error) { return RoundResult{}, nil }
	round := func() *Decision {
		d := r.Run(context.Background(), "manual", true)
		if d == nil || d.Error != "" {
			t.Fatalf("round did not run: %+v", d)
		}
		return d
	}

	for i := 1; i < stallEscalationRounds; i++ {
		if stallAlerted(round()) {
			t.Fatalf("escalated at round %d, before the threshold %d", i, stallEscalationRounds)
		}
	}
	d := round()
	if !stallAlerted(d) {
		t.Fatalf("round %d did not escalate: %+v", stallEscalationRounds, d.Notes)
	}
	if got := r.Status().Stalled; got != stallEscalationRounds {
		t.Fatalf("visible stall count = %d, want %d", got, stallEscalationRounds)
	}
	if d = round(); stallAlerted(d) {
		t.Fatalf("the alert repeated on the next round: %+v", d.Notes)
	}
	if got := r.Status().Stalled; got != stallEscalationRounds+1 {
		t.Fatalf("count after the alert round = %d, want %d", got, stallEscalationRounds+1)
	}

	// A closed direction is acceptance evidence: the episode ends and the
	// counter resets. A plain fact would not — it is knowledge, not acceptance.
	in, err := st.CreateIntent(model.Intent{Title: "已完成的验收方向"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	d = round()
	if stallAlerted(d) {
		t.Fatalf("a progress round escalated: %+v", d.Notes)
	}
	if got := r.Status().Stalled; got != 0 {
		t.Fatalf("count after progress = %d, want 0", got)
	}

	for i := 1; i < stallEscalationRounds; i++ {
		if stallAlerted(round()) {
			t.Fatalf("new episode escalated at round %d, before the threshold", i)
		}
	}
	if !stallAlerted(round()) {
		t.Fatal("the new episode did not escalate after a full dry run")
	}

	// Observation only: the alert created no open work and did not pause. The
	// one direction above is the test's own acceptance evidence (done), not
	// something the alert created.
	open := 0
	for _, in := range st.ListIntents() {
		if in.Status != model.StatusDone {
			open++
		}
	}
	if open != 0 {
		t.Fatalf("stall observation created an open direction: %d", open)
	}
	if r.Paused() {
		t.Fatal("stall observation paused the decider")
	}
	// A new runner on the same ledger resumes the count instead of showing a
	// fresh zero and hiding a direction that has been dry for the whole episode.
	restarted := NewRunner(st, nil, "")
	if got := restarted.Status().Stalled; got != stallEscalationRounds {
		t.Fatalf("count after runner restart = %d, want %d", got, stallEscalationRounds)
	}
}

// Directions opened during a dry episode are not progress, and the alert must
// name them: the operator has to see "splitting directions, producing no facts"
// instead of a bare "no progress". This is the case the live 334-round replay
// found being masked (five escalations disappeared while directions were
// opened).
func TestDirectionOnlyStallAlertsWithDirectionCount(t *testing.T) {
	st := newStore(t)
	r := NewRunner(st, nil, "")
	r.ModelName = "fixture"
	r.Commander = func(context.Context, string, bool) (RoundResult, error) { return RoundResult{}, nil }

	for i := 1; i <= stallEscalationRounds; i++ {
		if _, err := st.CreateIntent(model.Intent{Title: fmt.Sprintf("拆出来的意图 %d", i)}); err != nil {
			t.Fatal(err)
		}
		d := r.Run(context.Background(), "manual", true)
		if d == nil || d.Error != "" {
			t.Fatalf("round %d did not run: %+v", i, d)
		}
		if i < stallEscalationRounds && stallAlerted(d) {
			t.Fatalf("round %d escalated early: %+v", i, d.Notes)
		}
		if i == stallEscalationRounds {
			note := ""
			for _, n := range d.Notes {
				if strings.Contains(n, "没有新增验收证据") {
					note = n
				}
			}
			if !strings.Contains(note, "期间新开 6 条") {
				t.Fatalf("direction-only alert does not name the directions: %q", note)
			}
		}
	}
	// The next round keeps opening directions but must not repeat the alert.
	if _, err := st.CreateIntent(model.Intent{Title: "再拆一条"}); err != nil {
		t.Fatal(err)
	}
	if d := r.Run(context.Background(), "manual", true); stallAlerted(d) {
		t.Fatalf("the alert repeated while the same episode continued: %+v", d.Notes)
	}
}

// A fact in the middle of the window is knowledge, not acceptance: it must not
// end the dry episode or hide the fact that no direction moved to done. This is
// the regression the b-02 ledger showed — a note written each round reset the
// watchdog while the direction produced nothing acceptable.
func TestKnowledgeMidwayDoesNotResetStall(t *testing.T) {
	st := newStore(t)
	r := NewRunner(st, nil, "")
	r.ModelName = "fixture"
	r.Commander = func(context.Context, string, bool) (RoundResult, error) { return RoundResult{}, nil }

	for i := 1; i <= stallEscalationRounds; i++ {
		if _, err := st.CreateIntent(model.Intent{Title: fmt.Sprintf("第 %d 轮拆的意图", i)}); err != nil {
			t.Fatal(err)
		}
		if i == 3 {
			if _, err := st.AddFact(model.Fact{Kind: "note", Title: "卡点 note", Tags: []string{model.TagAttempt}}); err != nil {
				t.Fatal(err)
			}
		}
		d := r.Run(context.Background(), "manual", true)
		if d == nil || d.Error != "" {
			t.Fatalf("round %d did not run: %+v", i, d)
		}
		if i < stallEscalationRounds && stallAlerted(d) {
			t.Fatalf("round %d alerted before the threshold: %+v", i, d.Notes)
		}
		if i == stallEscalationRounds && !stallAlerted(d) {
			t.Fatalf("round %d did not alert: knowledge was counted as acceptance: %+v", i, d.Notes)
		}
	}
	if got := r.Status().Stalled; got != stallEscalationRounds {
		t.Fatalf("count after the mid-window note = %d, want %d", got, stallEscalationRounds)
	}
}
