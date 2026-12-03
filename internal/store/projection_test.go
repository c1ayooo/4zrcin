package store

// ProjectSessionFacts caps a frozen session read at the current visibility of
// each assertion: unchanged and active rows keep their text, while withdrawn,
// re-stated or missing rows become placeholders. The 4.1 regression risk is that
// "verified" used to decide which rows kept their text; now the only state is
// withdrawal plus the assertion version the frozen read was taken at.

import (
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

func TestProjectSessionFactsKeepsActiveRedactsWithdrawnAndRestated(t *testing.T) {
	s := open(t)
	kept, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "保留正文", Summary: "正文 A"})
	if err != nil {
		t.Fatal(err)
	}
	gone, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "已撤回", Summary: "正文 B"})
	if err != nil {
		t.Fatal(err)
	}
	moved, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "已更正", Summary: "正文 C"})
	if err != nil {
		t.Fatal(err)
	}

	// Freeze the read, then move the ledger on.
	rows := []model.Fact{
		kept,
		gone,
		moved,
		{ID: "f_missing", Kind: "vuln", Title: "已消失", Summary: "正文 D", ClaimVersion: 1, ClaimHash: "hash-gone"},
	}
	if _, err := s.WithdrawFact(gone.ID, "operator", "", "不是真实观察"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFact(moved.ID, func(f *model.Fact) { f.Summary = "正文 C（更正）" }); err != nil {
		t.Fatal(err)
	}
	s.ProjectSessionFacts(rows)

	if rows[0].ID != kept.ID || rows[0].Title != "保留正文" || rows[0].Summary != "正文 A" || rows[0].ClaimVersion != kept.ClaimVersion {
		t.Fatalf("an unchanged active row lost its text: %+v", rows[0])
	}
	for i, row := range rows[1:] {
		if row.Title != "" || row.Summary != "" || row.ClaimVersion != 0 || row.ClaimHash != "" {
			t.Fatalf("row %d kept withheld text: %+v", i+1, row)
		}
	}
	// The withdrawn placeholder keeps identity and the withdrawal mark; the
	// re-stated and missing ones keep identity only.
	if rows[1].ID != gone.ID || !rows[1].Withdrawn() {
		t.Fatalf("withdrawn placeholder lost its state: %+v", rows[1])
	}
	if rows[2].ID != moved.ID || rows[2].Withdrawn() {
		t.Fatalf("re-stated placeholder marked withdrawn: %+v", rows[2])
	}
	if rows[3].ID != "f_missing" || rows[3].Withdrawn() {
		t.Fatalf("missing placeholder wrong: %+v", rows[3])
	}
}

// A projection of the current snapshot is a no-op: the read was taken at the
// assertion that is still current, so nothing is withheld.
func TestProjectSessionFactsKeepsACurrentSnapshot(t *testing.T) {
	s := open(t)
	if _, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "cred", Title: "当前行", Summary: "body"}); err != nil {
		t.Fatal(err)
	}
	rows := s.Snapshot().Facts
	s.ProjectSessionFacts(rows)
	if len(rows) != 1 || rows[0].Title != "当前行" || rows[0].Summary != "body" {
		t.Fatalf("a current snapshot was redacted: %+v", rows)
	}
}
