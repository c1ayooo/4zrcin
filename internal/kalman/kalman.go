// Package kalman is the control plane's settlement record and outcome category
// (the kalman experimental branch, ticket 01).
//
// The branch's name borrows the shape of a filter — prediction, noisy
// observation, residual, gain — but nothing here is numeric. What it moves over
// is structure: settlement is where the harness's verdict and the ledger's
// output meet, so that meeting is recorded once, mechanically, on the run row,
// and every reader afterwards reads the same record instead of re-deriving it
// from prose.
//
// Everything in this package is an add-on. It does not change how a run's
// status maps to an intent state, does not touch any stop line, and does not
// gate dispatch. The category is derived at read time from the run status and
// the record; it has exactly this one definition.
//
// 词汇只落在账本既有的说法上（运行、事实、线索、前提）；「先验、残差、增益」只
// 留在规格与包名里，不进对模型与操作员可见的文案。
package kalman

import (
	"sort"

	"github.com/c1ayooo/4zrcin/internal/evalstop"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// The outcome categories. "With output" means any fact the run landed in the
// ledger, notes included; whether the run reached acceptance level is a
// judgement nobody merges into this count.
const (
	CategoryCompletedWithOutput = "completed_with_output"
	CategoryCompletedSilent     = "completed_silent"
	CategoryFailedWithOutput    = "failed_with_output"
	CategoryFailedSilent        = "failed_silent"
	CategoryCanceled            = "canceled"
)

// categoryLabels is the one identifier→中文短语 mapping, next to the constants
// it names. The wire keeps the identifier (outcome_category, attempts, the
// provenance row); only prose surfaces — the task book's own-history rows —
// render the phrase, so every surface translates the same way or not at all.
var categoryLabels = map[string]string{
	CategoryCompletedWithOutput: "完成但有产出",
	CategoryCompletedSilent:     "完成且无产出",
	CategoryFailedWithOutput:    "失败但有产出",
	CategoryFailedSilent:        "失败且无产出",
	CategoryCanceled:            "已取消",
}

// CategoryLabel renders one outcome category as the short phrase the prose
// surfaces read. An empty category stays empty (no record, no prose), and an
// identifier this build does not know renders as itself: a category is never
// rewritten into something it is not.
func CategoryLabel(cat string) string {
	if label, ok := categoryLabels[cat]; ok {
		return label
	}
	return cat
}

// Record reads one run's own ledger rows into the settlement record. It runs in
// the settlement that writes the run's terminal status, after ingest: by then
// the facts of both the file channel and the structured channel carry the
// source run. The record is written once and never recomputed, so what a reader
// sees later is what settlement saw then; a fact corrected afterwards stays
// readable as the difference between this record and the ledger (the same
// reading the done receipt does).
func Record(st *store.Store, runID string) *model.SettleRecord {
	run, ok := st.GetRun(runID)
	if !ok {
		// The caller settled a row it had just read; absence here means the row
		// is gone, and recording nothing is more honest than a fabricated zero.
		return nil
	}
	facts := st.RunFacts(runID)

	rec := &model.SettleRecord{}
	seen := make(map[string]bool)
	missingFiles := make(map[string]bool)
	for _, f := range facts {
		// The provenance list freezes the same rows the counters count: one
		// pass, one source, landing order preserved. Pointers only — the prose
		// stays in the fact rows, and a later correction reads as the difference
		// between this list and the ledger, never as a rewrite here.
		rec.FactClaims = append(rec.FactClaims, model.SettledFactClaim{FactID: f.ID, ClaimVersion: f.ClaimVersion}) // 4z: 运行完成溯源的冻结清单
		if f.Kind == "note" {
			rec.Notes++
		} else {
			rec.Facts++
		}
		for _, id := range f.EvidenceIDs {
			if seen[id] {
				continue
			}
			seen[id] = true
			// Only the originals this run cites are looked up, by id (a point
			// read over the record index): the read stays scoped to one run
			// instead of cloning the whole evidence table. An id that is not in
			// the ledger counts nowhere — the EvidenceIDs on a settled row are
			// the authoritative set settlement attached, so the real write path
			// cannot produce a dangling one.
			if e, ok := st.EvidenceByID(id); ok && store.EvidenceVerifiable(e) {
				rec.VerifiedEvidence++
			}
		}
		// 「声明的原件不存在」reads the ledger's real shape: a declared file that
		// did not resolve is kept as a file citation on the fact's Refs
		// (internal/ledger/declare.go, the evidenceMissing path — "文件不存在
		// （已作为引用保留）"), not as a dangling evidence id. A file named by
		// several facts is still one missing original.
		for _, ref := range f.Refs {
			if ref.Scheme == model.RefFile && ref.Locator != "" {
				missingFiles[ref.Locator] = true
			}
		}
	}
	rec.MissingEvidence = len(missingFiles)

	// The run gain: the evidence set the shared construction builds, judged
	// against the empty set the run started from — the same keys the evaluator
	// stop line judges at each boundary (evalstop.Evidence.GainOver), so the
	// frozen record and the live dry-round judgement share one definition.
	rec.Gain = settleGain(RunEvidence(st, runID).GainOver(evalstop.NewEvidence()))

	for id, frozen := range run.PremiseClaimVersions {
		current, ok := st.FactByID(id)
		if ok && current.ClaimVersion == frozen {
			continue
		}
		to := uint64(0)
		if ok {
			to = current.ClaimVersion
		}
		rec.PremiseDrift = append(rec.PremiseDrift, model.PremiseDrift{FactID: id, From: frozen, To: to})
	}
	// Map order is random; the reader gets a stable row keyed by fact id.
	sort.Slice(rec.PremiseDrift, func(i, j int) bool {
		return rec.PremiseDrift[i].FactID < rec.PremiseDrift[j].FactID
	})
	return rec
}

// settleGain copies the stop line's gain into the record's shape. A plain copy:
// the categories are the same four, so no count is renamed or re-derived here.
func settleGain(g evalstop.Gain) model.SettleGain {
	return model.SettleGain{
		Facts:        g.Facts,
		Capabilities: g.Capabilities,
		Access:       g.Access,
		Coverage:     g.Coverage,
	}
}

// Category derives the outcome category from the run status and its settlement
// record. A run without a record reads as no category — "never settled here",
// not a zero-output claim — and a row that is still running has none either.
func Category(r model.Run) string {
	if r.Settle == nil {
		return ""
	}
	switch r.Status {
	case model.RunCanceled:
		return CategoryCanceled
	case model.RunDone:
		if HasOutput(r) {
			return CategoryCompletedWithOutput
		}
		return CategoryCompletedSilent
	case model.RunFailed:
		if HasOutput(r) {
			return CategoryFailedWithOutput
		}
		return CategoryFailedSilent
	}
	return ""
}

// HasOutput is the one "did anything land" judgement the branch shares: any
// fact of this run in the ledger, notes included. The heat module's failure
// penalty reads it too, so the board and the category cannot disagree. A run
// without a settlement record predates the record: it falls back to its
// declared count, which is the judgement those rows always had.
func HasOutput(r model.Run) bool {
	if r.Settle != nil {
		return r.Settle.Facts > 0 || r.Settle.Notes > 0
	}
	return r.DeclaredFacts > 0
}

// Row is one run row as the run list serves it: the row plus the category
// derived at read time. The category is not a stored field, so the wrap is
// where it reaches the wire without rewriting anything the row already
// carries. One exception, same spirit: the settlement record's fact_claims
// list (the frozen provenance of a run-completed direction) does not ride list
// rows — it grows with the run's landed facts and no list reader reads it.
// The ledger's record stays whole; the provenance projection reads it there.
type Row struct {
	model.Run
	OutcomeCategory string `json:"outcome_category,omitempty"`
}

// Rows wraps a run list for the wire. It must not filter or reorder: the list
// endpoint's own visibility rules stay where they are. A record with a
// provenance list is copied before the list is dropped, so the caller's rows
// are untouched.
func Rows(runs []model.Run) []Row {
	out := make([]Row, len(runs))
	for i, r := range runs {
		if s := r.Settle; s != nil && len(s.FactClaims) > 0 {
			trimmed := *s
			trimmed.FactClaims = nil
			r.Settle = &trimmed
		}
		out[i] = Row{Run: r, OutcomeCategory: Category(r)}
	}
	return out
}
