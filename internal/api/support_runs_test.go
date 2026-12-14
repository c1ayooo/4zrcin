package api

// 4z product file. Review, report and retest runs hang on the intent they
// serve — they carry its ID — so every path that selects runs by IntentID would
// read operator-side support work as the direction's own. These pin the
// supportPurpose filter on each path that reaches a session or its usage.
// Saker's kernel has no such filter: a finished review shows up as the
// direction's "last run", its commands as the direction's probes and its
// tokens as the direction's spend.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// The "本意图历史" index is executor context: a completed verification or an
// inconclusive retest is not an earlier attempt of this direction.
func TestOwnHistoryLeavesOutSupportRuns(t *testing.T) {
	db := historyFixture()
	base := time.Date(2026, 11, 24, 21, 45, 0, 0, time.Local)
	later := base.Add(time.Hour)
	laterEnd := later.Add(5 * time.Minute)
	db.Runs = append(db.Runs,
		model.Run{ID: "r_review", IntentID: "in_x", Purpose: "verifier", Status: model.RunDone, StopReason: "已完成核验", StartedAt: later, EndedAt: &laterEnd},
		model.Run{ID: "r_report", IntentID: "in_x", Purpose: "report", Status: model.RunFailed, StopReason: "报告写失败", StartedAt: later.Add(time.Minute), EndedAt: &laterEnd},
		model.Run{ID: "r_retest", IntentID: "in_x", Purpose: "retest", Status: model.RunFailed, StopReason: "复测超时", StartedAt: later.Add(2 * time.Minute), EndedAt: &laterEnd},
		model.Run{ID: "r_backfill", IntentID: "in_x", Purpose: "backfill", Status: model.RunFailed, StopReason: "补写产物两轮都不合格", StartedAt: later.Add(3 * time.Minute), EndedAt: &laterEnd}, // 4z: 补写也是辅助运行
	)

	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	for _, leaked := range []string{"`r_review`", "`r_report`", "`r_retest`", "`r_backfill`", "已完成核验", "报告写失败", "复测超时", "补写产物两轮都不合格"} {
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

// The handoff note's attempt list is what the next executor reads first. A
// retest of this direction that ended inconclusive must not be one of "the
// attempts so far": the replacement would inherit a failure it never had.
func TestHandoffAttemptsLeaveOutSupportRuns(t *testing.T) {
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "交接", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	own, err := p.Store.AddRun(model.Run{IntentID: in.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateRun(own.ID, func(r *model.Run) {
		r.Status, r.StopReason = model.RunFailed, "目标超时，三次握手未完成"
	}); err != nil {
		t.Fatal(err)
	}
	for _, purpose := range []string{"verifier", "report", "retest"} {
		r, err := p.Store.AddRun(model.Run{IntentID: in.ID, Purpose: purpose})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Store.UpdateRun(r.ID, func(r *model.Run) {
			r.Status, r.StopReason = model.RunFailed, "支持运行 "+purpose+" 的停止原因"
		}); err != nil {
			t.Fatal(err)
		}
	}

	h := s.buildHandoff(in, "接班")
	if len(h.Attempts) != 1 || !strings.Contains(h.Attempts[0], "三次握手未完成") {
		t.Fatalf("attempts = %+v, want only the direction's own run", h.Attempts)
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
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "用量", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		purpose string
		tokens  int
	}{{"", 100}, {"verifier", 900}, {"report", 900}, {"retest", 900}} {
		r, err := p.Store.AddRun(model.Run{IntentID: in.ID, Purpose: row.purpose})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Store.UpdateRun(r.ID, func(r *model.Run) {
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

// supportPurpose is the one classification the paths above share: a retest is
// operator-side support work exactly like a review or a report draft.
func TestSupportPurposeCoversRetest(t *testing.T) {
	for _, purpose := range []string{"verifier", "report", "retest"} {
		if !supportPurpose(purpose) {
			t.Fatalf("supportPurpose(%q) = false", purpose)
		}
	}
	for _, purpose := range []string{"", "commander", "executor"} {
		if supportPurpose(purpose) {
			t.Fatalf("supportPurpose(%q) = true, want the session's own runs excluded", purpose)
		}
	}
}
