package report

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

func BenchmarkValidateEvidence(b *testing.B) {
	for _, n := range []int{1000, 100000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			dir := b.TempDir()
			if err := os.Mkdir(filepath.Join(dir, EvidenceDir), 0o755); err != nil {
				b.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, IndexFile), []byte("# Report"), 0o600); err != nil {
				b.Fatal(err)
			}
			db := store.DB{Evidence: make([]model.Evidence, n)}
			for i := range n {
				db.Evidence[i] = model.Evidence{ID: fmt.Sprintf("e_%06d", i), Name: "sample.txt"}
			}
			var findings []Finding
			for i := n - 100; i < n; i++ {
				e := db.Evidence[i]
				rel := EvidenceDir + "/" + e.ID + "-" + e.Name
				if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), []byte("sample"), 0o600); err != nil {
					b.Fatal(err)
				}
				f := model.Fact{ID: "f_" + e.ID, Kind: "vuln", ClaimVersion: 1, EvidenceIDs: []string{e.ID}}
				db.Facts = append(db.Facts, f)
				findings = append(findings, Finding{Fact: f.ID, FactClaimVersion: 1, Evidence: []string{rel}})
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				for _, check := range validateFindings(dir, db, findings, nil) {
					if !check.OK {
						b.Fatal(check)
					}
				}
			}
		})
	}
}
