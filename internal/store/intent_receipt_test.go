package store

import (
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// A declared completion is graded on every read by the material still behind
// its cited facts: claims that stand on a recorded original are intact, claims
// that stand without one are partial material, and claims that moved or were
// withdrawn are broken. The old bug reported the first two as the same thing:
// a receipt citing a note or a bare fact looked exactly as solid as one citing
// a preserved original, and only a claim-version change was ever signalled.
func TestDoneReceiptGradesCitedMaterialOnRead(t *testing.T) {
	s := open(t)
	producer, err := s.CreateIntent(model.Intent{Title: "证据来源"})
	if err != nil {
		t.Fatal(err)
	}
	const digest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	preserved, err := s.AddEvidence(model.Evidence{
		IntentID: producer.ID, URI: ".evidence/objects/" + digest, Digest: digest, Size: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	undigested, err := s.AddEvidence(model.Evidence{IntentID: producer.ID, URI: "notes/proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	addFact := func(kind string, evidenceIDs ...string) model.Fact {
		t.Helper()
		f, err := s.AddFact(model.Fact{
			IntentID: producer.ID, Kind: kind, Title: kind + " fact", EvidenceIDs: evidenceIDs,
		})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	backed := addFact("host", preserved.ID)
	bare := addFact("host")
	clue := addFact("note", preserved.ID)
	noDigest := addFact("host", undigested.ID)
	dangling := addFact("host", "e_not_in_ledger")

	grade := func(fact model.Fact) model.Intent {
		t.Helper()
		in, err := s.CreateIntent(model.Intent{Title: "按记录收口"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) {
			i.Status = model.StatusDone
			i.DoneDeclaredBy = model.StopActorCommander
			i.DoneNote = "按已记录的事实收口"
			i.DoneFactIDs = []string{fact.ID}
			i.DoneFactClaims = map[string]uint64{fact.ID: fact.ClaimVersion}
		}); err != nil {
			t.Fatal(err)
		}
		got, ok := s.GetIntent(in.ID)
		if !ok {
			t.Fatal("intent disappeared")
		}
		return got
	}

	intact := grade(backed)
	if intact.DoneReceiptStale || len(intact.DoneReceiptPartial) != 0 {
		t.Fatalf("a fact on a preserved original graded as %+v", intact)
	}

	cases := []struct {
		name   string
		fact   model.Fact
		reason string
	}{
		{"no evidence", bare, "没有引用原件"},
		{"clue only", clue, "线索"},
		{"evidence without a digest", noDigest, "没有保全摘要"},
		{"evidence row missing", dangling, "不在账本里"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := grade(c.fact)
			if got.DoneReceiptStale {
				t.Fatalf("partial material marked the claim stale: %+v", got)
			}
			if len(got.DoneReceiptPartial) != 1 || got.DoneReceiptPartial[0].Fact != c.fact.ID {
				t.Fatalf("partial material = %+v, want one entry for %s", got.DoneReceiptPartial, c.fact.ID)
			}
			if !strings.Contains(got.DoneReceiptPartial[0].Reason, c.reason) {
				t.Fatalf("reason = %q, want it to mention %q", got.DoneReceiptPartial[0].Reason, c.reason)
			}
		})
	}

	// The grade is a read-side observation: the stored receipt keeps only what
	// the settler accepted.
	s.mu.RLock()
	var stored model.Intent
	for _, row := range s.db.Intents {
		if row.ID == intact.ID {
			stored = row
		}
	}
	s.mu.RUnlock()
	if stored.DoneReceiptStale || len(stored.DoneReceiptPartial) != 0 || len(stored.DoneReceiptChanged) != 0 {
		t.Fatalf("read-side grading was written back into the receipt: %+v", stored)
	}
}

// A moved claim is the stronger observation: the receipt is broken even when
// the material behind it was already incomplete, so the reader is not asked to
// reconcile two grades for one entry.
func TestDoneReceiptBrokenWinsOverPartialMaterial(t *testing.T) {
	s := open(t)
	in, err := s.CreateIntent(model.Intent{Title: "按记录收口"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.AddFact(model.Fact{IntentID: in.ID, Kind: "host", Title: "10.0.0.5 可执行命令"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusDone
		i.DoneDeclaredBy = model.StopActorCommander
		i.DoneNote = "按已记录的事实收口"
		i.DoneFactIDs = []string{f.ID}
		i.DoneFactClaims = map[string]uint64{f.ID: f.ClaimVersion}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFact(f.ID, func(f *model.Fact) { f.Summary = "回显来自另一台主机" }); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetIntent(in.ID)
	if !got.DoneReceiptStale || len(got.DoneReceiptChanged) != 1 || got.DoneReceiptChanged[0] != f.ID {
		t.Fatalf("moved claim = stale:%v changed:%v", got.DoneReceiptStale, got.DoneReceiptChanged)
	}
	if len(got.DoneReceiptPartial) != 0 {
		t.Fatalf("broken receipt also reported partial material: %+v", got.DoneReceiptPartial)
	}
	if got.DoneFactClaims[f.ID] != f.ClaimVersion {
		t.Fatalf("receipt was rewritten after the fact moved: %+v", got)
	}
}
