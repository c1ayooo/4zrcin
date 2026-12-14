package store

import (
	"fmt"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

func BenchmarkEvidenceList(b *testing.B) {
	for _, n := range []int{1000, 100000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			var s Store
			for i := range n {
				id := fmt.Sprintf("e_%06d", i)
				s.db.Evidence = append(s.db.Evidence, model.Evidence{ID: id, Size: 1})
				s.db.Facts = append(s.db.Facts, model.Fact{ID: "f_" + id, EvidenceIDs: []string{id}})
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				page, ok := s.EvidencePage(EvidenceQuery{Limit: 50})
				if !ok || len(page.Evidence) != 50 || len(page.FactIDs[page.Evidence[0].ID]) != 1 {
					b.Fatal("unexpected page")
				}
			}
		})
	}
}
