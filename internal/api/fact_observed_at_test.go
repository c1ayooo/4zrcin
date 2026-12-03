package api

import (
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// A fact's technique is stable but the environment values it recorded
// (addresses, sessions, identifiers) move with restarts, and the version
// freeze only sees ledger edits — never the scene drifting under an old
// assertion. Before this change the brief gave no way to tell a 5-minute-old
// premise from a 5-day-old one, and a real commander refused to premise on
// fresh facts at all ("实例 IP 每轮会变"). The row front carries the
// observation time in the stored zone, never as "N ago": the brief states the
// round's current time to compare against, and a relative rendering would tie
// tests to the clock. Whether the scene has moved and what to re-establish is
// the reader's judgement — no gate, downgrade or ordering comes with the time.
func TestFactRowsCarryObservationTime(t *testing.T) {
	at := time.Date(2026, 11, 30, 12, 58, 0, 0, time.FixedZone("CST", 8*3600))
	db := testDB()
	dated := db.Facts[0]
	dated.ObservedAt = &at
	db.Facts = []model.Fact{dated}
	in := db.Intents[0]
	in.FromFactIDs = []string{dated.ID}
	in.ContextFactIDs = []string{dated.ID}

	p := BuildPrompt(db, in, "", "", "", 0, false)
	if !strings.Contains(p, " · 观察于 2026-11-30 12:58") {
		t.Fatalf("fact row missing the observation time:\n%s", p)
	}
	// Both the premise and the reference section state what the rows are and
	// what the time is for.
	if n := strings.Count(p, "这些是观察当时的断言（行首带观察时间，对照本轮的当前时间）"); n != 2 {
		t.Fatalf("observation-time header sentence appeared %d times, want it in both sections:\n%s", n, p)
	}

	// A fact without a stated observation time omits the segment: absence must
	// not render as a fabricated time.
	undated := dated
	undated.ObservedAt = nil
	db.Facts = []model.Fact{undated}
	in.FromFactIDs = []string{undated.ID}
	p = BuildPrompt(db, in, "", "", "", 0, false)
	if strings.Contains(p, "观察于") {
		t.Fatalf("undated fact rendered an observation time:\n%s", p)
	}
}

// Readiness carries the same timestamp so the commander can judge a premise's
// age from the page it already reads, without opening each fact row.
func TestReadinessPremiseCarriesObservedAt(t *testing.T) {
	s, p := newBindingServer(t)
	at := time.Date(2026, 11, 30, 12, 58, 0, 0, time.UTC)
	f, err := p.Store.AddFact(model.Fact{Kind: "service", Title: "10.0.0.5:8080", ObservedAt: &at})
	if err != nil {
		t.Fatal(err)
	}
	in, err := p.Store.CreateIntent(model.Intent{Title: "下游", FromFactIDs: []string{f.ID}})
	if err != nil {
		t.Fatal(err)
	}
	ready := s.readiness(p.Store.Snapshot(), in, false)
	if len(ready.Premises) != 1 {
		t.Fatalf("premises = %d, want 1", len(ready.Premises))
	}
	if got := ready.Premises[0].ObservedAt; got != "2026-11-30 12:58" {
		t.Fatalf("readiness observed_at = %q, want the stored-zone rendering", got)
	}
}
