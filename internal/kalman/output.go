package kalman

// 4z: 工单 04——模型读面的产出概况与历史尝试。结算记录冻结了「这次运行留下了
// 什么」；本文件把它读成两类读者要的东西：
//
//   - RunOutput：一次失败运行的产出概况（事实/线索条数、否定观察条数、覆盖观察
//     的新格/一致/翻转计数），供注意力原因在渲染进轮次输入前并入；
//   - Attempt：一条待派发意图的历史尝试（结束类别与产出），供 board 的待派发行。
//
// 一次读取把索引只建一遍：批量读者（board 的一次读取、一批注意力原因）用
// AttemptsForDB / OutputIndex 各建一次索引再逐条取；Attempts / FailedRunOutput
// 是给批量之外读者的一次性形式，内部走同一条索引路径，两条路不会给出两个答案。
//
// 全部读时计算，不写库；计数只来自该运行自己的结算记录与 ClassifyRun 的读时
// 分类，不合成分数、不推断原因。对模型可见的文字只用账本既有的说法
// （事实、线索、观察、覆盖、翻转）。

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// AttemptLimit bounds the attempt history carried on one direction row. It is
// the same glance the task book's own-history index keeps: one bound, one
// definition (model.HistoryRunMax), so the two readers cannot drift apart.
const AttemptLimit = model.HistoryRunMax // 4z: 上限唯一出处（internal/model/run_purpose.go）

// Attempt is one settled attempt of a direction: the category derived from the
// run's terminal status and its frozen settlement record, plus the output that
// record holds. A run that never went through the settlement carries no
// category and no output — absence, never a zero-output claim. Facts/Notes are
// pointers so the two shapes cannot melt together (the same convention as
// decider.Decision.ContextPercent): without a record neither key rides the
// JSON, and a settled run that landed nothing reads "facts":0 — a real zero,
// not a missing observation painted as one.
type Attempt struct {
	Run      string `json:"run"`
	Category string `json:"outcome_category,omitempty"`
	Facts    *int   `json:"facts,omitempty"`
	Notes    *int   `json:"notes,omitempty"`
	// StartedAt/EndedAt are the recorded run times, carried so the row orders
	// and reads without a second fetch. Recorded times, not clock readings.
	StartedAt time.Time  `json:"started_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
}

// AttemptIndex is the runs half of one read: each direction's own settled runs
// grouped once. A reader that serves many directions in one read (the board's
// dispatch rows, one attention batch) builds it once instead of scanning every
// run row per direction.
type AttemptIndex struct {
	byIntent map[string][]model.Run
}

// AttemptsForDB is the one call a read makes for the attempt rows, in the
// manner of PremiseIndexForDB.
func AttemptsForDB(db store.DB) *AttemptIndex {
	ix := &AttemptIndex{byIntent: make(map[string][]model.Run, len(db.Runs))}
	for i := range db.Runs {
		r := &db.Runs[i]
		// The same selection the one-shot form applies: a running run is not an
		// attempt yet, and support runs (report/verifier/retest/backfill) are
		// the operator's work, not the direction's (model.IsSupportPurpose).
		if r.Status == model.RunRunning || model.IsSupportPurpose(r.Purpose) {
			continue
		}
		ix.byIntent[r.IntentID] = append(ix.byIntent[r.IntentID], *r)
	}
	return ix
}

// Attempts lists a direction's settled attempts oldest first, so the row reads
// as a timeline; over the bound the oldest rows drop and the newest stay.
func (ix *AttemptIndex) Attempts(intentID string) []Attempt {
	rows := append([]model.Run(nil), ix.byIntent[intentID]...)
	// Oldest first, ties broken by id so the order is deterministic.
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].StartedAt.Equal(rows[j].StartedAt) {
			return rows[i].ID < rows[j].ID
		}
		return rows[i].StartedAt.Before(rows[j].StartedAt)
	})
	if len(rows) > AttemptLimit {
		rows = rows[len(rows)-AttemptLimit:]
	}
	out := make([]Attempt, 0, len(rows))
	for _, r := range rows {
		out = append(out, Attempt{
			Run:       r.ID,
			Category:  Category(r),
			Facts:     settleFacts(r),
			Notes:     settleNotes(r),
			StartedAt: r.StartedAt,
			EndedAt:   r.EndedAt,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// latestFailedRun picks the direction's newest failed attempt: by start time,
// ties broken by the larger id (the later row of a same-instant pair).
func (ix *AttemptIndex) latestFailedRun(intentID string) *model.Run {
	var latest *model.Run
	for i := range ix.byIntent[intentID] {
		r := &ix.byIntent[intentID][i]
		if latest == nil || runAfter(r, latest) {
			latest = r
		}
	}
	return latest
}

// Attempts is the one-shot form for a reader outside a batch read: it builds
// the run index for one direction id.
func Attempts(db store.DB, intentID string) []Attempt {
	return AttemptsForDB(db).Attempts(intentID)
}

// OutputIndex is both halves of one read: the attempt index plus the premise
// index. The attention batch (and any reader that serves many directions and
// classifies observations) builds it once; the one-shot forms below are its
// per-id conveniences, so the two paths cannot grow different answers.
type OutputIndex struct {
	*AttemptIndex
	// Premises carries the coverage cells and the per-run observation groups
	// the classification reads.
	Premises *PremiseIndex
}

// OutputIndexForDB builds both indexes over one frozen ledger clone.
func OutputIndexForDB(db store.DB) *OutputIndex {
	return &OutputIndex{
		AttemptIndex: AttemptsForDB(db),
		Premises:     PremiseIndexForDB(db, time.Now()),
	}
}

// FailedRunOutput reads the output profile of a direction's latest failed
// attempt against this index. Absence rules are the one-shot form's.
func (ix *OutputIndex) FailedRunOutput(intentID string) *RunOutput {
	latest := ix.latestFailedRun(intentID)
	if latest == nil || latest.Status != model.RunFailed || latest.Settle == nil {
		return nil
	}
	if !HasOutput(*latest) {
		return nil
	}
	out := &RunOutput{Facts: latest.Settle.Facts, Notes: latest.Settle.Notes}
	for _, c := range ix.Premises.ClassifyRun(latest.ID) {
		switch c.Class {
		case ClassNewCell:
			out.NewCell++
		case ClassConsistent:
			out.Consistent++
		case ClassFlip:
			out.Flip++
		}
		if isNegativeResult(c.Result) {
			out.Negative++
		}
	}
	return out
}

// settleFacts/settleNotes read the frozen record's counts; a row without one
// reports nothing rather than zeros. The value is copied out at read time, so
// the attempt never points into the ledger's record.
func settleFacts(r model.Run) *int {
	if r.Settle == nil {
		return nil
	}
	v := r.Settle.Facts
	return &v
}

func settleNotes(r model.Run) *int {
	if r.Settle == nil {
		return nil
	}
	v := r.Settle.Notes
	return &v
}

// Support runs (report/verifier/retest/backfill) are excluded at both call
// sites below through the model's one definition (model.IsSupportPurpose,
// internal/model/run_purpose.go): the dispatch surface reads the same
// predicate, so the two surfaces cannot disagree.

// RunOutput is the output profile of one failed attempt: what the ledger holds
// from that run, in the shape an attention reason needs. Facts/Notes come from
// the frozen settlement record; Negative and the three class counts come from
// the read-time classification of the run's attributable observations.
type RunOutput struct {
	Facts      int `json:"facts"`
	Notes      int `json:"notes"`
	Negative   int `json:"negative_observations"`
	NewCell    int `json:"new_cells"`
	Consistent int `json:"consistent"`
	Flip       int `json:"flips"`
}

// FailedRunOutput reads the output profile of a direction's latest failed
// attempt. It is nil unless the newest settled attempt is a failed run with a
// settlement record that holds output — the only case where the profile changes
// the reader's judgement ("was this a wasted run?"). A done latest attempt, a
// legacy row without a record, and a failed-silent run all stay nil: the plain
// failure reason already says everything there is to say. It is the one-shot
// form: a reader that serves many directions in one batch builds OutputIndex
// once and calls OutputIndex.FailedRunOutput.
func FailedRunOutput(db store.DB, intentID string) *RunOutput {
	return OutputIndexForDB(db).FailedRunOutput(intentID)
}

// runAfter orders attempts: by start time, ties broken by the larger id (the
// later row of a same-instant pair).
func runAfter(a, b *model.Run) bool {
	if a.StartedAt.Equal(b.StartedAt) {
		return a.ID > b.ID
	}
	return a.StartedAt.After(b.StartedAt)
}

// Summary renders the profile in the ledger's own words, short enough to ride
// an attention reason. Every number changes what the reader does next; nothing
// here is clock-derived.
func (o *RunOutput) Summary() string {
	var b strings.Builder
	b.WriteString("产出概况：")
	fmt.Fprintf(&b, "事实 %d 条", o.Facts)
	if o.Notes > 0 {
		fmt.Fprintf(&b, "、线索 %d 条", o.Notes)
	}
	fmt.Fprintf(&b, "，否定观察 %d 条", o.Negative)
	classes := o.NewCell + o.Consistent + o.Flip
	if classes > 0 {
		fmt.Fprintf(&b, "；覆盖观察：新格 %d、一致 %d、翻转 %d", o.NewCell, o.Consistent, o.Flip)
	}
	return b.String()
}
