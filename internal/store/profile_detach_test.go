package store

import (
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// Every read path hands out a detached row: a reader that mutates the write-up
// it was handed (or the row it passed in) must not reach the ledger through a
// shared slice. 复现的失败（补上 detachFact 的剖面克隆之前）：FactByID 脱离了，
// Snapshot、ListFacts、ReadFacts 却与账本共用同一份剖面的切片——读侧改一个字节，
// 内存里的账本就跟着变，直到下次重载。
func TestEveryReadPathDetachesTheWriteUp(t *testing.T) {
	s := open(t)
	f, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "越权", Summary: "s", SeverityNote: "依据",
		Profile: &model.VulnDetails{Assets: []string{"a.example"}, Steps: []model.VulnStep{{Title: "一步", Evidence: []string{"raw/a"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	// The row handed back from the write is not the ledger's to share either:
	// what the caller does with it afterwards must not matter.
	f.Profile.Assets[0] = "mutated"
	byID, _ := s.FactByID(f.ID)
	read, _, err := s.ReadFacts(nil, "")
	if err != nil {
		t.Fatal(err)
	}
	paths := map[string][]model.Fact{
		"FactByID": {byID}, "Snapshot": s.Snapshot().Facts, "ListFacts": s.ListFacts("in_1", 0), "ReadFacts": read,
	}
	for name, facts := range paths {
		if len(facts) != 1 {
			t.Fatalf("%s returned %d facts, want 1", name, len(facts))
		}
		got := facts[0]
		if got.Profile == nil || got.Profile.Assets[0] != "a.example" || got.SeverityNote != "依据" {
			t.Errorf("%s lost the write-up or the rationale: %+v", name, got.Profile)
		}
		// A reader's edit must stay with the reader.
		got.Profile.Assets[0] = "reader edit"
		got.Profile.Steps[0].Evidence[0] = "reader edit"
		again, _ := s.FactByID(f.ID)
		if again.Profile.Assets[0] != "a.example" || again.Profile.Steps[0].Evidence[0] != "raw/a" {
			t.Errorf("%s handed out a row that shares backing with the ledger: %+v", name, again.Profile)
		}
	}
	// A row without a write-up stays without one (nil is not turned into an empty struct).
	if _, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "note", Title: "无剖面", Summary: "s"}); err != nil {
		t.Fatal(err)
	}
	for _, got := range s.ListFacts("in_1", 0) {
		if got.Title == "无剖面" && got.Profile != nil {
			t.Fatalf("a fact without a write-up gained an empty one: %+v", got.Profile)
		}
	}
}
