package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// 复测台账是项目账本里的一种对象：落盘、按事实读回、重启后仍在。
// 它不是 news（不进 board 指纹）：复测本身不该让报告过期。
func TestRetestLedgerPersistsAcrossReopen(t *testing.T) {
	root := t.TempDir()
	st, err := Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now().Add(-time.Minute)
	added, err := st.AddRetest(model.Retest{
		FactID: "f_1", AssertionVersion: 2, Status: model.RetestInProgress,
		StartedAt: started, RunID: "r_7",
	})
	if err != nil {
		t.Fatal(err)
	}
	if added.ID == "" {
		t.Fatal("AddRetest must assign an id")
	}

	// 同一进程内按事实读回。
	if got := st.Retests("f_1"); len(got) != 1 || got[0].ID != added.ID {
		t.Fatalf("Retests = %+v", got)
	}
	if got := st.Retests("f_other"); len(got) != 0 {
		t.Fatalf("filter by fact failed: %+v", got)
	}

	// 出结论：状态、结束时间、断言变化一起落。
	now := time.Now()
	finished, err := st.UpdateRetest(added.ID, func(r *model.Retest) {
		r.Status = model.RetestFixed
		r.FinishedAt = &now
		r.Note = "复现失败，已修复"
		r.AssertionChanged = true
	})
	if err != nil {
		t.Fatal(err)
	}
	if finished.Status != model.RetestFixed || finished.FinishedAt == nil || !finished.AssertionChanged {
		t.Fatalf("conclusion = %+v", finished)
	}

	// 重启后读回：新实例同一账本。
	reopened, err := Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	rows := reopened.Retests("f_1")
	if len(rows) != 1 {
		t.Fatalf("after reopen: %+v", rows)
	}
	got := rows[0]
	if got.ID != added.ID || got.FactID != "f_1" || got.AssertionVersion != 2 ||
		got.Status != model.RetestFixed || got.RunID != "r_7" || got.FinishedAt == nil || !got.AssertionChanged {
		t.Fatalf("reopened row drifted: %+v", got)
	}
}
