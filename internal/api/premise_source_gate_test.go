package api

import (
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// A fact written by a direction that has not settled is frozen at its current
// assertion version and carried forward: refusing it blocked the real-time
// relay, so the next round could only mount older facts while fresh knowledge
// travelled through the commander's transcription. The freeze pins the version
// and a later correction surfaces as premise_changed.
func TestUnsettledPremiseSourceDispatchesWithAGapAndNotice(t *testing.T) {
	s, p := newBindingServer(t)
	src, err := p.Store.CreateIntent(model.Intent{Title: "来源意图", Description: "还在跑"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(src.ID, func(i *model.Intent) { i.Status = model.StatusRunning }); err != nil {
		t.Fatal(err)
	}
	f, err := p.Store.AddFact(model.Fact{IntentID: src.ID, Kind: "vuln", Title: "来源产出"})
	if err != nil {
		t.Fatal(err)
	}
	down, err := p.Store.CreateIntent(model.Intent{
		Title: "下游", Description: "引用一条还没收口的来源", FromFactIDs: []string{f.ID},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Readiness reports the row as it stands and carries the reminder on
	// Notice, not as a refusal.
	ready := s.readiness(p.Store.Snapshot(), down, false)
	if len(ready.Premises) != 1 {
		t.Fatalf("readiness premises = %d, want 1", len(ready.Premises))
	}
	row := ready.Premises[0]
	if row.Status != premiseRecorded || row.Reason != "" {
		t.Fatalf("unsettled source premise misreported: status=%q reason=%q", row.Status, row.Reason)
	}
	if !strings.Contains(row.Notice, src.ID) || !strings.Contains(row.Notice, "还没收口") ||
		!strings.Contains(row.Notice, "premise_changed") {
		t.Fatalf("readiness notice should name the live source and the re-read reminder: %q", row.Notice)
	}

	before := len(p.Store.Runs())
	rec := call(t, s, "POST", "/api/intents/"+down.ID+"/run", nil)
	if rec.Code != 202 {
		t.Fatalf("/run on an unsettled source = %d %s, want 202 (dispatch carries forward)", rec.Code, rec.Body.String())
	}
	if after := len(p.Store.Runs()); after != before+1 {
		t.Fatalf("dispatch did not create a run row (%d -> %d)", before, after)
	}
	var runID string
	for _, r := range p.Store.Runs() {
		if r.IntentID == down.ID {
			runID = r.ID
		}
	}
	waitRun(t, p, runID)
	// The carried-forward state is recorded as a dispatch gap in the run
	// journal, the same surface the evidence-chain gaps use: the direction ran,
	// and the record says it ran without a settled producer.
	deadline := time.Now().Add(2 * time.Second)
	found := false
	for !found && time.Now().Before(deadline) {
		for _, line := range readJournalFileLines(t, s.DataDir, runID) {
			if line["kind"] != "dispatch_gap" {
				continue
			}
			text, _ := line["text"].(string)
			if !strings.Contains(text, down.ID) || !strings.Contains(text, "还没收口") || !strings.Contains(text, "premise_changed") {
				t.Fatalf("dispatch_gap line does not name the direction and the frozen source: %q", text)
			}
			found = true
		}
		if !found {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if !found {
		t.Fatalf("the journal has no dispatch_gap line for the unsettled source")
	}
	if saved, _ := p.Store.GetRun(runID); saved.LastEventKind != "dispatch_gap" {
		t.Fatalf("board glance kind = %q, want dispatch_gap", saved.LastEventKind)
	}

	// Control: once the source has settled, the same readiness path carries no
	// notice — the reminder above is about the producer, not about the row's
	// review state.
	if _, err := p.Store.UpdateIntent(src.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	settled := s.readiness(p.Store.Snapshot(), down, false)
	if settled.Premises[0].Notice != "" {
		t.Fatalf("settled source still carries a notice: %q", settled.Premises[0].Notice)
	}
}
