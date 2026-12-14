package model

import (
	"encoding/json"
	"testing"
)

// R10: the removed concepts must not survive anywhere in the wire shape — not
// as false-y fields, not as keys a console could keep reading. A stopped
// direction is expressed by stopped_by/stopped_reason alone.
func TestIntentJSONCarriesStopsNotHolds(t *testing.T) {
	in := Intent{ID: "in_1", Status: StatusPending, StoppedBy: StopActorOperator, StoppedReason: "操作员停测"}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for _, removed := range []string{"hold", "held_by", "hold_reason", "aborted", "bootstrap", "claimed_by"} {
		if _, ok := fields[removed]; ok {
			t.Fatalf("intent JSON still carries %q", removed)
		}
	}
	for _, kept := range []string{"stopped_by", "stopped_reason"} {
		if _, ok := fields[kept]; !ok {
			t.Fatalf("intent JSON lost %q", kept)
		}
	}
	// An unstopped row carries none of it.
	quiet, err := json.Marshal(Intent{ID: "in_2", Status: StatusPending})
	if err != nil {
		t.Fatal(err)
	}
	var quietFields map[string]any
	if err := json.Unmarshal(quiet, &quietFields); err != nil {
		t.Fatal(err)
	}
	for _, absent := range []string{"stopped_by", "stopped_reason"} {
		if _, ok := quietFields[absent]; ok {
			t.Fatalf("a bare pending row carries %q", absent)
		}
	}
}

// Settled is done or parked. A pending direction whose last run failed is not
// settled: it waits for a decision.
func TestSettledIsDoneOrParked(t *testing.T) {
	for _, tc := range []struct {
		status string
		want   bool
	}{
		{StatusDone, true},
		{StatusParked, true},
		{StatusPending, false},
		{StatusRunning, false},
		{StatusWaiting, false},
	} {
		if got := Settled(tc.status); got != tc.want {
			t.Fatalf("Settled(%q) = %v", tc.status, got)
		}
	}
}

// CancelStopsIntent names the causes that mean somebody decided to stop the
// direction; model_stall is a liveness stop and settles differently.
func TestCancelStopsIntent(t *testing.T) {
	for _, cause := range []string{CancelCauseOperator, CancelCausePark, CancelCauseWorkerKill} {
		if !CancelStopsIntent(cause) {
			t.Fatalf("CancelStopsIntent(%q) = false", cause)
		}
	}
	for _, cause := range []string{CancelCauseModelStall, CancelCauseSteer, CancelCausePause, CancelCauseRestart, CancelCauseWatchdog, CancelCauseEvalNoProgress, CancelCauseEvalBudget, CancelCauseEvalError, ""} {
		if CancelStopsIntent(cause) {
			t.Fatalf("CancelStopsIntent(%q) = true", cause)
		}
	}
}
