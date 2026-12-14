package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// A retest row is the ledger's record of one post-fix retest of a fact: it is
// appended when the retest starts (in progress) and concluded in place. The
// operator's page reads the fact's history from these rows, and the verifier's
// double-start check reads the in-progress one, so a row that is lost on
// restart either hides a conclusion from the operator or lets a second retest
// of the same fact start.

func TestRetestRowsSurviveRestartAndListNewestFirst(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	s := openLedger(t, path)
	f, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "/admin 越权"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "另一条"})
	if err != nil {
		t.Fatal(err)
	}

	// The store assigns the id and the start time the caller left empty.
	started, err := s.AddRetest(model.Retest{FactID: f.ID, AssertionVersion: 3, Status: model.RetestInProgress, RunID: "r_1"})
	if err != nil {
		t.Fatal(err)
	}
	if started.ID == "" || started.StartedAt.IsZero() {
		t.Fatalf("AddRetest left the row without an id or a start time: %+v", started)
	}
	// A later retest of the same fact, and one of another fact.
	later := time.Now().Add(time.Minute)
	newest, err := s.AddRetest(model.Retest{
		ID: "rt_r_2", FactID: f.ID, AssertionVersion: 4, Status: model.RetestInProgress, RunID: "r_2", StartedAt: later,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddRetest(model.Retest{FactID: other.ID, Status: model.RetestFixed}); err != nil {
		t.Fatal(err)
	}

	finished := time.Now()
	concluded, err := s.UpdateRetest(newest.ID, func(r *model.Retest) {
		r.Status, r.FinishedAt, r.Note, r.AssertionChanged = model.RetestFixed, &finished, "目标已下线", true
	})
	if err != nil {
		t.Fatal(err)
	}
	if concluded.ID != "rt_r_2" || concluded.Status != model.RetestFixed || concluded.FinishedAt == nil {
		t.Fatalf("UpdateRetest = %+v", concluded)
	}

	reopened := openLedger(t, path)
	rows := reopened.Retests(f.ID)
	if len(rows) != 2 || rows[0].ID != "rt_r_2" || rows[1].ID != started.ID {
		t.Fatalf("rows after restart = %+v, want the later retest first", rows)
	}
	if rows[0].Status != model.RetestFixed || rows[0].FinishedAt == nil || !rows[0].FinishedAt.Equal(finished) ||
		!rows[0].AssertionChanged || rows[0].Note != "目标已下线" || rows[0].RunID != "r_2" || rows[0].AssertionVersion != 4 {
		t.Fatalf("the conclusion did not survive the restart: %+v", rows[0])
	}
	if rows[1].Status != model.RetestInProgress {
		t.Fatalf("the unfinished retest changed across the restart: %+v", rows[1])
	}
	if all := reopened.AllRetests(); len(all) != 3 {
		t.Fatalf("AllRetests = %d rows, want every row for the restart sweeper", len(all))
	}

	// A fact with no history answers an empty list, never nil: handlers
	// serialize it straight into the JSON the console reads as an array.
	if empty := reopened.Retests("f_none"); empty == nil || len(empty) != 0 {
		t.Fatalf("Retests(unknown) = %#v, want an empty non-nil slice", empty)
	}
	if _, err := reopened.UpdateRetest("rt_nope", func(r *model.Retest) { r.Note = "x" }); !errors.Is(err, ErrRetestNotFound) {
		t.Fatalf("UpdateRetest(unknown) = %v, want ErrRetestNotFound", err)
	}
}

// A retest is operations bookkeeping: writing its rows must not move the
// revision the decider wakes on, nor the digest a report is staled by. It must
// also stay out of the news: a concluded retest is not a battlefield change.
func TestRetestWritesAreBookkeeping(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	revision, digest := s.Revision(), s.ContentHash()
	row, err := s.AddRetest(model.Retest{FactID: "f_1", AssertionVersion: 1, Status: model.RetestInProgress})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateRetest(row.ID, func(r *model.Retest) { r.Status = model.RetestReproduced }); err != nil {
		t.Fatal(err)
	}
	if s.Revision() != revision || s.ContentHash() != digest {
		t.Fatalf("a retest write moved the revision (%d -> %d) or the digest", revision, s.Revision())
	}
	if newsKind(retestKind) || reportKind(retestKind) || historyKind(retestKind) {
		t.Fatal("a retest row must not be news, report source or shared history")
	}

	// A snapshot owns its rows: the pointer a caller is handed must not reach
	// the live ledger.
	snapshot := s.Snapshot()
	snapshot.Retests[0].Status = model.RetestFixed
	live := s.Retests("f_1")[0]
	if live.Status != model.RetestReproduced {
		t.Fatalf("a snapshot edit reached the live row: %+v", live)
	}
}
