package api

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// Review and retest runs hang on the intent they serve — they carry its ID — so
// every baseline path that selects runs by IntentID would read operator-side
// support work as the direction's own. These pin the supportPurpose filter on
// each path that reaches a session or its budget.

// The "本意图历史" index is executor context: a completed verification or an
// inconclusive retest is not an earlier attempt of this direction.
func TestOwnHistoryLeavesOutSupportRuns(t *testing.T) {
	db := historyFixture()
	base := time.Date(2026, 11, 24, 21, 45, 0, 0, time.Local)
	later := base.Add(time.Hour)
	laterEnd := later.Add(5 * time.Minute)
	db.Runs = append(db.Runs,
		model.Run{ID: "r_review", IntentID: "in_x", Purpose: "verifier", Status: model.RunDone, StopReason: "已完成核验", StartedAt: later, EndedAt: &laterEnd},
		model.Run{ID: "r_retest", IntentID: "in_x", Purpose: "retest", Status: model.RunFailed, StopReason: "复测超时", StartedAt: later.Add(time.Minute), EndedAt: &laterEnd},
	)

	p := BuildPrompt(db, db.Intents[0], "", "", 0, false)
	for _, leaked := range []string{"`r_review`", "`r_retest`", "已完成核验", "复测超时"} {
		if strings.Contains(p, leaked) {
			t.Fatalf("history listed a support run as this direction's own (%s):\n%s", leaked, p)
		}
	}
	for _, want := range []string{"`r_prev`", "`r_old`"} {
		if !strings.Contains(p, want) {
			t.Fatalf("history lost the direction's own run %s:\n%s", want, p)
		}
	}
}

// The probe table is derived from journals and quotes their commands. A retest
// of this direction is not one of its probes, and a review run of another
// direction is not "another intent probed this too".
func TestProbeTableLeavesOutSupportRuns(t *testing.T) {
	s, p, intents, runs := probeFixture(t, "本意图", "别的意图")
	base := time.Date(2026, 11, 20, 18, 22, 0, 0, time.UTC)
	writeProbeJournal(t, s, runs[0].ID, probeJournalLine(base, "bash", "curl -sS http://113.219.171.189:9012/"))

	support := []struct {
		intent  int
		purpose string
		command string
	}{
		// A retest of this direction, probing an address its own runs never did.
		{0, "retest", "curl -sS http://120.253.17.48:32000/retest"},
		// A review of the other direction, touching the address this one did.
		{1, "verifier", "curl -sS http://113.219.171.189:9012/"},
	}
	for i, row := range support {
		r, err := p.Store.AddRun(model.Run{IntentID: intents[row.intent].ID, Purpose: row.purpose, Node: "local"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Store.UpdateRun(r.ID, func(r *model.Run) { r.Status = model.RunDone }); err != nil {
			t.Fatal(err)
		}
		writeProbeJournal(t, s, r.ID, probeJournalLine(base.Add(time.Duration(i+1)*time.Hour), "bash", row.command))
	}

	section := s.probeSection(intents[0], p.Store.Snapshot())
	if !strings.Contains(section, "113.219.171.189:9012 — 探过 1 次") {
		t.Fatalf("the direction's own probe is missing:\n%s", section)
	}
	if strings.Contains(section, "120.253.17.48") {
		t.Fatalf("a retest journal became this direction's probe:\n%s", section)
	}
	if strings.Contains(section, "另有") {
		t.Fatalf("a review run counted as another intent's probe:\n%s", section)
	}
}

// The intent's usage is its own runs' usage. The endpoint answers the intent's
// own session too, so support work must not appear there even as a total.
func TestIntentUsageCountsOnlyTheDirectionsOwnRuns(t *testing.T) {
	s, _ := newBindingServer(t)
	in, err := s.Store.CreateIntent(model.Intent{Title: "用量", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		purpose string
		tokens  int
	}{{"", 100}, {"verifier", 900}, {"retest", 900}} {
		r, err := s.Store.AddRun(model.Run{IntentID: in.ID, Purpose: row.purpose})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Store.UpdateRun(r.ID, func(r *model.Run) {
			r.Status = model.RunDone
			r.Tokens = row.tokens
			r.Usage = model.Usage{Known: true, TotalTokens: row.tokens, InputTokens: row.tokens}
		}); err != nil {
			t.Fatal(err)
		}
	}

	rec := call(t, s, http.MethodGet, "/api/intents/"+in.ID+"/usage", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("usage = %d: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Direct struct {
			Runs       int `json:"runs"`
			TotalToken int `json:"total_tokens"`
		} `json:"direct"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Direct.Runs != 1 || body.Direct.TotalToken != 100 {
		t.Fatalf("direct usage = %+v, want only the direction's own run (1 run, 100 tokens)", body.Direct)
	}
}

// A watchdog cancel on a review or retest of this direction did not interrupt
// the direction: it must not spend its redispatch budget.
func TestRedispatchBudgetIgnoresSupportRuns(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, &handoffExec{}, dir, filepath.Join(dir, "cases"))
	stopRunServer(t, s, st)
	in, err := st.CreateIntent(model.Intent{Title: "复测不花预算", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	for _, purpose := range []string{"", "verifier", "retest", ""} {
		r, err := st.AddRun(model.Run{IntentID: in.ID, Purpose: purpose})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpdateRun(r.ID, func(r *model.Run) {
			r.Status = model.RunCanceled
			r.CancelCause = model.CancelCauseWatchdog
		}); err != nil {
			t.Fatal(err)
		}
	}

	if n := s.redispatchesUsed(in.ID, ""); n != 2 {
		t.Fatalf("redispatches used = %d, want 2 (the direction's own two interruptions)", n)
	}
}

// The dismiss endpoint is for a finished direction's handoff warnings. A
// review or retest run has an intent ID but no handoff: refusing it keeps the
// 409 rule one rule instead of "anything that hangs on a done intent".
func TestDismissRunWarningsRefusesSupportRuns(t *testing.T) {
	s, _ := newBindingServer(t)
	in, err := s.Store.CreateIntent(model.Intent{Title: "已结束意图", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	run, err := s.Store.AddRun(model.Run{IntentID: in.ID, Purpose: "retest"})
	if err != nil {
		t.Fatal(err)
	}

	rec := call(t, s, http.MethodPost, "/api/runs/"+run.ID+"/warnings/dismiss", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("dismiss on a retest run = %d: %s, want 409", rec.Code, rec.Body.String())
	}
	got, _ := s.Store.GetRun(run.ID)
	if got.WarningsDismissed {
		t.Fatalf("the refusal still flipped warnings_dismissed: %+v", got)
	}
}
