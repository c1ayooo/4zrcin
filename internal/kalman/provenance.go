package kalman

// 卡尔曼支线工单 03：运行完成的意图溯源。
//
// 意图由运行完成落 done 时不写回执——回执字段保持为空，不替执行者说它接受了
// 什么。代替它的是读时溯源：完成时那次运行的结算记录冻结了该运行落账的事实与
// 断言版本（指针：事实 id 加断言版本），这里把冻结清单与当前事实行比对，标出
// 之后被更正或撤回的条目。溯源只在读时算，从不写回意图行；判定完成（settle）
// 路径的回执不经过这里。
//
// 「无产出依据」不是新字段：结算记录全零时结束类别是 completed_silent，它就是
// 「完成但无产出依据」的标注。旧运行行没有结算记录，溯源缺席——缺席不是
// 「无产出」的说法。

import (
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// DoneProvenance is the read-time provenance of a direction a run closed: what
// that run had landed at settlement and which of those rows have moved since.
// It is a projection, never a stored field — nothing here is written back.
type DoneProvenance struct {
	IntentID string `json:"intent_id"`
	RunID    string `json:"run_id"`
	// OutcomeCategory is the run's category at read time. For a settled run it
	// is completed_with_output or completed_silent; the silent one is the
	// "完成但无产出依据" marking.
	OutcomeCategory string `json:"outcome_category,omitempty"`
	// Facts is the frozen pointer list from the settlement record: the rows the
	// run had landed and the assertion version each had then, in landing order.
	// A silent run lands nothing and the key stays absent.
	Facts []model.SettledFactClaim `json:"facts,omitempty"`
	// Changed names the frozen entries whose current row has moved on: a later
	// assertion version, a withdrawal, or a row no longer in the ledger. The
	// reader compares against the same Facts list to see what it became.
	Changed []string `json:"changed,omitempty"`
}

// provenanceOf reads one direction's provenance from a run row and a current
// fact lookup. It answers only for the one completion kind that carries a run:
// a done direction closed by a settled done run. A declared completion has its
// own receipt (DoneFactClaims + DoneReceiptChanged); a legacy run without a
// record reads as absent.
func provenanceOf(in model.Intent, run model.Run, current func(id string) (model.Fact, bool)) *DoneProvenance {
	if in.Status != model.StatusDone || in.DoneDeclared() {
		return nil
	}
	if run.ID == "" || run.IntentID != in.ID || run.Status != model.RunDone || run.Settle == nil {
		return nil
	}
	p := &DoneProvenance{
		IntentID:        in.ID,
		RunID:           run.ID,
		OutcomeCategory: Category(run),
	}
	for _, c := range run.Settle.FactClaims {
		p.Facts = append(p.Facts, c)
		// The same three marks the done receipt reads: gone, corrected, or
		// withdrawn. Withdrawal keeps the claim version, so the version alone
		// would miss it.
		f, ok := current(c.FactID)
		if !ok || f.ClaimVersion != c.ClaimVersion || f.Unusable() {
			p.Changed = append(p.Changed, c.FactID)
		}
	}
	return p
}

// DoneProvenanceFor reads one intent's provenance from the store. nil means
// the intent was not closed by a settled run — absence, not an empty basis.
func DoneProvenanceFor(st *store.Store, in model.Intent) *DoneProvenance {
	if in.Status != model.StatusDone || in.DoneDeclared() || in.RunID == "" {
		return nil
	}
	run, ok := st.GetRun(in.RunID)
	if !ok {
		return nil
	}
	return provenanceOf(in, run, st.FactByID)
}

// DoneProvenanceRows reads the provenance of every run-closed done direction
// from a frozen ledger clone, newest created first, at most cap entries. The
// fact and run lookups come in from the caller: a board read has already built
// both indexes (the heat frontier needs them), so the provenance reuses them
// instead of rebuilding the same two maps. The maps must describe the same
// clone as db — BuildFromDB's own are exactly that.
func DoneProvenanceRows(db store.DB, cap int, factsByID map[string]model.Fact, runsByID map[string]model.Run) []DoneProvenance {
	if cap <= 0 {
		return nil
	}
	var out []DoneProvenance
	// The done list reads the slice backwards (newest created first); the
	// provenance follows the same order so the two lists read together.
	for i := len(db.Intents) - 1; i >= 0 && len(out) < cap; i-- {
		in := db.Intents[i]
		if in.Status != model.StatusDone || in.RunID == "" {
			continue
		}
		p := provenanceOf(in, runsByID[in.RunID], func(id string) (model.Fact, bool) {
			f, ok := factsByID[id]
			return f, ok
		})
		if p != nil {
			out = append(out, *p)
		}
	}
	return out
}
