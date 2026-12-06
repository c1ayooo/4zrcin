package store

import (
	"strings"
	"sync"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// 蜜罐线索的去重单元是「目标 × 签名」，范围是整个项目：任何意图的运行
// 再命中都刷新同一条笔记，而不是每个意图各落一条（真实运行里两个意图各
// 访问同一靶标一次，账本里曾出现四条标题完全相同的笔记）。查找与新增在
// 同一把存储锁内完成——两个运行同时首次命中也只能落一条。
func TestUpsertDerivedNoteDedupesAcrossIntents(t *testing.T) {
	s := open(t)
	title := "蜜罐命中：10.0.0.5:2222（Cowrie）"
	note := func(intentID, runID, summary, doc string) model.Fact {
		return model.Fact{
			IntentID: intentID, SourceRunID: runID, Kind: "note", Title: title,
			Summary: summary, Doc: doc, DeclaredConfidence: "observed",
			Origin: model.OriginDerived, EntityRef: "10.0.0.5:2222", Tags: []string{"honeypot"},
		}
	}
	refresh := func(summary, doc string) func(*model.Fact) {
		return func(f *model.Fact) { f.Summary, f.Doc = summary, doc }
	}

	// 意图 A 的运行首次命中：新增，来源指向 in_a / r_1。
	f1, existed, err := s.UpsertDerivedNote(note("in_a", "r_1", "第一次", "第一次观测"),
		refresh("第一次", "第一次观测"))
	if err != nil {
		t.Fatal(err)
	}
	if existed {
		t.Fatal("first hit must add the note")
	}
	if f1.IntentID != "in_a" || f1.SourceRunID != "r_1" {
		t.Fatalf("created note origin = %s/%s", f1.IntentID, f1.SourceRunID)
	}

	// 意图 B 的运行再命中同一目标同一签名：刷新 summary/doc，来源保持
	// in_a / r_1——一条事实的来源运行不搬到别的意图。
	f2, existed, err := s.UpsertDerivedNote(note("in_b", "r_2", "第二次", "第二次观测"),
		refresh("第二次", "第二次观测（运行 r_2，意图 in_b）"))
	if err != nil {
		t.Fatal(err)
	}
	if !existed {
		t.Fatal("the second hit must refresh, not add")
	}
	if f2.ID != f1.ID {
		t.Fatalf("refreshed row moved: %s != %s", f2.ID, f1.ID)
	}
	if f2.IntentID != "in_a" || f2.SourceRunID != "r_1" {
		t.Fatalf("refresh moved the origin: %s/%s", f2.IntentID, f2.SourceRunID)
	}
	if f2.Summary != "第二次" || !strings.Contains(f2.Doc, "r_2") || !strings.Contains(f2.Doc, "in_b") {
		t.Fatalf("refresh did not carry the latest observation: %q / %q", f2.Summary, f2.Doc)
	}

	// 全项目只有这一条。
	if n := countTitles(s, title); n != 1 {
		t.Fatalf("notes = %d, want 1", n)
	}

	// 不同签名、不同目标仍是各自的笔记。
	if _, _, err := s.UpsertDerivedNote(note("in_a", "r_1", "另一签名", "x"),
		refresh("另一签名", "x")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.UpsertDerivedNote(note("in_b", "r_3", "另一目标", "x"),
		refresh("另一目标", "x")); err != nil {
		t.Fatal(err)
	}
	// （上面两个 base 的标题不同、EntityRef 不同，各落一条；同一标题只一条。）
	if n := countTitles(s, title); n != 1 {
		t.Fatalf("notes for the pair = %d, want 1", n)
	}
}

// 两个运行同时首次命中同一目标 × 签名：查找与新增在同一把锁内，只能落
// 一条，两次调用一增一刷。
func TestUpsertDerivedNoteConcurrentFirstHitsLandOneRow(t *testing.T) {
	s := open(t)
	title := "蜜罐命中：10.0.0.9:80（Dione）"
	base := func(runID string) model.Fact {
		return model.Fact{
			IntentID: "in_a", SourceRunID: runID, Kind: "note", Title: title,
			Summary: "并发命中", Doc: "并发观测", DeclaredConfidence: "observed",
			Origin: model.OriginDerived, EntityRef: "10.0.0.9:80", Tags: []string{"honeypot"},
		}
	}
	var wg sync.WaitGroup
	added := make(chan bool, 2)
	for _, runID := range []string{"r_1", "r_2"} {
		wg.Add(1)
		go func(runID string) {
			defer wg.Done()
			_, existed, err := s.UpsertDerivedNote(base(runID), func(f *model.Fact) { f.Summary = "并发命中" })
			if err != nil {
				t.Error(err)
				return
			}
			added <- !existed
		}(runID)
	}
	wg.Wait()
	close(added)
	adds := 0
	for flag := range added {
		if flag {
			adds++
		}
	}
	if adds != 1 {
		t.Fatalf("concurrent first hits = %d adds, want exactly 1（另一路必须是刷新）", adds)
	}
	if n := countTitles(s, title); n != 1 {
		t.Fatalf("concurrent first hits landed %d rows, want 1", n)
	}
}

func countTitles(s *Store, title string) int {
	n := 0
	for _, f := range s.Snapshot().Facts {
		if f.Kind == "note" && f.Title == title {
			n++
		}
	}
	return n
}
