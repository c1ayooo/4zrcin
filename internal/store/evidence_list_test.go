package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// A small page used to retain the backing array of every matching row. Insert
// older evidence first so the page also has to replace its initial candidates.
func TestEvidencePageKeepsOnlyPageCandidates(t *testing.T) {
	const rows, limit = 300, 3
	at := time.Unix(1000, 0)
	var s Store
	for i := range rows {
		s.db.Evidence = append(s.db.Evidence, model.Evidence{
			ID: fmt.Sprintf("e%03d", i), CreatedAt: at.Add(time.Duration(i/2) * time.Second), Size: 1,
		})
	}
	first, ok := s.EvidencePage(EvidenceQuery{Limit: limit})
	second, nextOK := s.EvidencePage(EvidenceQuery{Limit: limit, After: first.NextCursor})
	for i, tc := range []struct {
		page EvidencePage
		ok   bool
		ids  [limit]string
	}{
		{first, ok, [limit]string{"e298", "e299", "e296"}},
		{second, nextOK, [limit]string{"e297", "e294", "e295"}},
	} {
		if !tc.ok || tc.page.Total != rows || tc.page.TotalBytes != rows || len(tc.page.Evidence) != limit ||
			tc.page.NextCursor != tc.ids[limit-1] {
			t.Fatalf("page %d: %+v", i+1, tc.page)
		}
		if cap(tc.page.Evidence) > 4*limit {
			t.Fatalf("page %d retained space for %d rows", i+1, cap(tc.page.Evidence))
		}
		for j, row := range tc.page.Evidence {
			if row.ID != tc.ids[j] {
				t.Fatalf("page %d row %d: got %s, want %s", i+1, j+1, row.ID, tc.ids[j])
			}
		}
	}
}
func TestEvidencePageReturnsIsolatedConditions(t *testing.T) {
	// The copied page rows used to share their nested condition vectors with
	// the ledger, so mutating a returned row could silently change stored data.
	var s Store
	s.db.Evidence = []model.Evidence{{
		ID: "e1",
		Conditions: &model.EvidenceConditions{
			Request: &model.EvidenceRequest{Params: []string{"original"}},
		},
	}}
	page, ok := s.EvidencePage(EvidenceQuery{Limit: 1})
	if !ok || len(page.Evidence) != 1 {
		t.Fatalf("unexpected page: %+v", page)
	}
	page.Evidence[0].Conditions.Request.Params[0] = "changed"
	again, _ := s.EvidencePage(EvidenceQuery{Limit: 1})
	if got := again.Evidence[0].Conditions.Request.Params[0]; got != "original" {
		t.Fatalf("page changed the stored condition to %q", got)
	}
}
