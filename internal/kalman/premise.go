package kalman

// 4z: 卡尔曼支线工单 02——前提可靠性标注、覆盖格翻转清单与「新格/一致/翻转」
// 读时分类。全部读时计算，不写库；投影只给指针（事实 id 与断言版本），不产生、
// 不合并、不改写事实；单次观察永远不标「已确认」（从未被反驳不等于已确认）。
// 跟踪单位是覆盖格，归属沿用 coverage 包已经算好的 cell 与 Observations，
// 这里不另写一套归属规则。

import (
	"sort"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/coverage"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// FlipLimit bounds the flip list on the board. It is a glance, same rank as
// the coverage blind-spot list; the full enumeration stays with the coverage API.
const FlipLimit = 10

// NoteLimit bounds the annotations carried by one direction row.
const NoteLimit = 8

// The three read-time outcomes of one coverage observation relative to the
// earlier observations on the same cell (spec B/C: 账本增益的三种读时结果).
const (
	ClassNewCell    = "new_cell"
	ClassConsistent = "consistent"
	ClassFlip       = "flip"
)

// PremiseNote is the reliability annotation of one premise: an assembly of
// signals the ledger already holds, never a synthesized score. AgeSeconds is a
// read-time clock value and must not enter the decision digest (the heat rule).
type PremiseNote struct {
	Fact string `json:"fact"`
	// Cell is the coverage cell key (host|kind|selector|condition) the fact's
	// attributable observation lands on. Empty when the fact carries none: no
	// result tag, several originals, a cited original the ledger has no row
	// for, or a hypothesis. Unattributable material is never inferred into one.
	Cell string `json:"cell,omitempty"`
	// Observations counts the attributable observations on that cell, this
	// fact's own included.
	Observations int `json:"observations,omitempty"`
	// Consistent is true only when the cell holds at least two observations
	// and all of them recorded the same result. A single observation is a
	// single observation: it never reads as confirmed.
	Consistent bool `json:"consistent,omitempty"`
	// Negative marks the fact's own result tag as a negative conclusion
	// (blocked / denied / not-found).
	Negative bool `json:"negative,omitempty"`
	// AgeSeconds is now minus the observation time (ObservedAt, else
	// CreatedAt). Clock-derived; never enters the decision digest.
	AgeSeconds int64 `json:"age_seconds,omitempty"`
	// Corrections counts recorded assertion versions beyond the first.
	Corrections int `json:"corrections,omitempty"`
	// Verifications lists review verdicts bound to the current assertion
	// version; verdicts bound to an older version are history, not listed.
	Verifications []VerificationNote `json:"verifications,omitempty"`
	// Retests lists retest rows bound to the current assertion version.
	Retests []RetestNote `json:"retests,omitempty"`
	// Unreconciled marks that the fact's entity has a completed external
	// action with no fact observed on it afterwards (the same gap
	// board/coordination.go reports as no_fact). A reading hint, not a verdict.
	Unreconciled bool `json:"unreconciled,omitempty"`
}

// VerificationNote is one review verdict bound to the assertion version the
// annotation is attached to.
type VerificationNote struct {
	Verdict string    `json:"verdict"` // pass|needs_evidence|reject
	At      time.Time `json:"at"`
}

// RetestNote is one post-fix retest bound to the assertion version the
// annotation is attached to.
type RetestNote struct {
	Status    string    `json:"status"`
	StartedAt time.Time `json:"started_at"`
}

// Flip is one coverage cell whose attributable observations disagree. It is
// the residual made visible ("the site changed"), never a judgement about
// which result is right.
type Flip struct {
	Key          string `json:"key"`
	Host         string `json:"host"`
	SelectorKind string `json:"selector_kind"`
	Selector     string `json:"selector"`
	Condition    string `json:"condition,omitempty"`
	// Results lists the differing observations ordered by observation time
	// (ObservedAt, else CreatedAt), each pointing at its fact and assertion
	// version.
	Results []FlipObservation `json:"results"`
}

// FlipObservation is one side of a flip.
type FlipObservation struct {
	Result       string    `json:"result"`
	Fact         string    `json:"fact"`
	ClaimVersion uint64    `json:"claim_version"`
	At           time.Time `json:"at"`
}

// CellObservation is one attributable observation placed on a coverage cell,
// with the observation time the classification and the flip order need. The
// coverage package's Observation carries no time; the fact row supplies it
// (ObservedAt, else CreatedAt).
type CellObservation struct {
	Cell         string
	Result       string
	Fact         string
	ClaimVersion uint64
	At           time.Time
}

// ClassifyCellObservation classes one observation against the earlier
// observations of the same cell: no earlier observation is a new cell, all
// results equal is consistent, any differing result is a flip. "Earlier" is by
// observation time; equal times fall back to the fact id so the class is
// deterministic regardless of row order.
func ClassifyCellObservation(earlier []CellObservation, obs CellObservation) string {
	flip, seen := false, false
	for _, e := range earlier {
		if e.Cell != obs.Cell || !earlierObs(e, obs) {
			continue
		}
		seen = true
		if e.Result != obs.Result {
			flip = true
		}
	}
	switch {
	case !seen:
		return ClassNewCell
	case flip:
		return ClassFlip
	default:
		return ClassConsistent
	}
}

// earlierObs reports whether a was observed before b, equal times broken by
// the smaller fact id.
func earlierObs(a, b CellObservation) bool {
	if !a.At.Equal(b.At) {
		return a.At.Before(b.At)
	}
	return a.Fact < b.Fact
}

// ClassifiedObservation is one run observation and its class, as returned by
// ClassifyRun.
type ClassifiedObservation struct {
	Fact         string `json:"fact"`
	Cell         string `json:"cell"`
	Result       string `json:"result"`
	ClaimVersion uint64 `json:"claim_version"`
	Class        string `json:"class"` // ClassNewCell | ClassConsistent | ClassFlip
}

// ClassifyRun classes the coverage observations of one run's facts against the
// earlier observations of the same cells. It is the one-shot form for readers
// outside a board read (settlement, a single run): it builds the whole index
// for one run id. A reader that serves many runs in one read builds the index
// once and calls PremiseIndex.ClassifyRun.
func ClassifyRun(db store.DB, runID string) []ClassifiedObservation {
	return PremiseIndexForDB(db, time.Now()).ClassifyRun(runID)
}

// ClassifyRun classes one run's observations against this already-built index.
func (ix *PremiseIndex) ClassifyRun(runID string) []ClassifiedObservation {
	var out []ClassifiedObservation
	for _, id := range ix.byRun[runID] {
		ci, ok := ix.cells[id]
		if !ok {
			continue
		}
		f := ix.facts[id]
		earlier := ix.byCell[ci.key]
		obs := CellObservation{Cell: ci.key, Result: f.Result(), Fact: id, ClaimVersion: f.ClaimVersion, At: stateAt(f)}
		out = append(out, ClassifiedObservation{
			Fact:         id,
			Cell:         ci.key,
			Result:       obs.Result,
			ClaimVersion: obs.ClaimVersion,
			Class:        ClassifyCellObservation(earlier, obs),
		})
	}
	return out
}

// cellInfo is where one fact's attributable observation landed.
type cellInfo struct {
	key       string
	host      string
	kind      string
	selector  string
	condition string
}

// PremiseIndex is built once per board read. It folds the coverage cells, the
// review/retest bindings and the action-reconciliation gaps into the maps the
// per-direction annotation queries.
type PremiseIndex struct {
	now    time.Time
	facts  map[string]model.Fact
	byRun  map[string][]string
	byCell map[string][]CellObservation
	cells  map[string]cellInfo

	reviewsByFact map[string][]model.Review
	retestsByFact map[string][]model.Retest
	unreconciled  map[string]bool

	flips []Flip
}

// PremiseIndexForDB is the one-shot form: it builds the coverage itself. A
// reader that already built the coverage for the same clone (a board read's
// summary and blind spots) calls PremiseIndexFor instead, so the cells fold
// once per read.
func PremiseIndexForDB(db store.DB, now time.Time) *PremiseIndex {
	return PremiseIndexFor(db, now, coverage.Build(db))
}

// PremiseIndexFor builds the index over a coverage the caller computed on the
// same frozen clone. Passing it in keeps one board read at one coverage.Build,
// not two; the coverage is a pure read-time fold, so reuse changes nothing
// about what the index sees.
func PremiseIndexFor(db store.DB, now time.Time, cov coverage.Coverage) *PremiseIndex {
	ix := &PremiseIndex{
		now:           now,
		facts:         make(map[string]model.Fact, len(db.Facts)),
		byRun:         make(map[string][]string),
		byCell:        make(map[string][]CellObservation),
		cells:         make(map[string]cellInfo),
		reviewsByFact: make(map[string][]model.Review),
		retestsByFact: make(map[string][]model.Retest),
		unreconciled:  make(map[string]bool),
	}
	for _, f := range db.Facts {
		if f.ID == "" || f.Withdrawn() {
			continue
		}
		ix.facts[f.ID] = f
		if f.SourceRunID != "" {
			ix.byRun[f.SourceRunID] = append(ix.byRun[f.SourceRunID], f.ID)
		}
	}
	for _, r := range db.Reviews {
		if r.FactID != "" {
			ix.reviewsByFact[r.FactID] = append(ix.reviewsByFact[r.FactID], r)
		}
	}
	for _, r := range db.Retests {
		if r.FactID != "" {
			ix.retestsByFact[r.FactID] = append(ix.retestsByFact[r.FactID], r)
		}
	}
	ix.foldCells(cov)
	ix.foldActions(db.Actions)
	return ix
}

// foldCells places every attributable observation on its cell with its
// observation time, and marks the cells whose observations disagree.
func (ix *PremiseIndex) foldCells(cov coverage.Coverage) {
	for _, c := range cov.Cells {
		for _, o := range c.Observations {
			f, ok := ix.facts[o.Fact]
			if !ok {
				continue
			}
			co := CellObservation{
				Cell:         c.Key,
				Result:       o.Result,
				Fact:         o.Fact,
				ClaimVersion: o.ClaimVersion,
				At:           stateAt(f),
			}
			ix.cells[o.Fact] = cellInfo{key: c.Key, host: c.Host, kind: c.SelectorKind, selector: c.Selector, condition: c.Condition}
			ix.byCell[c.Key] = append(ix.byCell[c.Key], co)
		}
	}
	for key, obs := range ix.byCell {
		if len(obs) < 2 || sameResult(obs) {
			continue
		}
		sorted := append([]CellObservation(nil), obs...)
		sort.SliceStable(sorted, func(i, j int) bool { return earlierObs(sorted[i], sorted[j]) })
		ci := ix.cells[sorted[0].Fact]
		flip := Flip{Key: key, Host: ci.host, SelectorKind: ci.kind, Selector: ci.selector, Condition: ci.condition}
		for _, o := range sorted {
			flip.Results = append(flip.Results, FlipObservation{
				Result: o.Result, Fact: o.Fact, ClaimVersion: o.ClaimVersion, At: o.At,
			})
		}
		ix.flips = append(ix.flips, flip)
	}
	// Freshest flip first, then by cell key: the ordering reads recorded times
	// only, so it is stable while nothing is written.
	sort.SliceStable(ix.flips, func(i, j int) bool {
		a, b := ix.flips[i], ix.flips[j]
		if !a.Results[len(a.Results)-1].At.Equal(b.Results[len(b.Results)-1].At) {
			return a.Results[len(a.Results)-1].At.After(b.Results[len(b.Results)-1].At)
		}
		return a.Key < b.Key
	})
}

// foldActions marks the entities where a completed external action left no
// fact observed afterwards. It is the same gap board/coordination.go reports
// as no_fact: the entity's newest fact time must fall at or before the
// action's completion, or the entity has no fact at all.
func (ix *PremiseIndex) foldActions(actions []model.ExternalAction) {
	last := make(map[string]time.Time)
	for _, f := range ix.facts {
		ref := strings.TrimSpace(f.EntityRef)
		if ref == "" {
			continue
		}
		if at := stateAt(f); at.After(last[ref]) {
			last[ref] = at
		}
	}
	for _, a := range actions {
		if a.State != model.ActionCompleted {
			continue
		}
		ref := strings.TrimSpace(a.EntityRef)
		if ref == "" {
			continue
		}
		if !last[ref].After(a.UpdatedAt) {
			ix.unreconciled[ref] = true
		}
	}
}

// ForIntent annotates one direction's premises: the mounted facts; when it
// mounts none, the result observations on its target entities — reading
// context only, never a mount (in the manner of heat's woken_by).
func (ix *PremiseIndex) ForIntent(in model.Intent, targets map[string]bool) []PremiseNote {
	if len(in.FromFactIDs) > 0 {
		var out []PremiseNote
		for _, id := range in.FromFactIDs {
			f, ok := ix.facts[id]
			if !ok || f.Unusable() {
				continue
			}
			out = append(out, ix.note(f))
			if len(out) >= NoteLimit {
				break
			}
		}
		return out
	}
	var cands []model.Fact
	for _, f := range ix.facts {
		if f.Result() == "" || !targets[strings.TrimSpace(f.EntityRef)] {
			continue
		}
		cands = append(cands, f)
	}
	if len(cands) == 0 {
		return nil
	}
	sort.SliceStable(cands, func(i, j int) bool {
		a, b := stateAt(cands[i]), stateAt(cands[j])
		if !a.Equal(b) {
			return a.After(b)
		}
		return cands[i].ID < cands[j].ID
	})
	if len(cands) > NoteLimit {
		cands = cands[:NoteLimit]
	}
	out := make([]PremiseNote, 0, len(cands))
	for _, f := range cands {
		out = append(out, ix.note(f))
	}
	return out
}

// note assembles one premise's annotation from the recorded signals.
func (ix *PremiseIndex) note(f model.Fact) PremiseNote {
	n := PremiseNote{
		Fact:        f.ID,
		Negative:    isNegativeResult(f.Result()),
		AgeSeconds:  ageSeconds(ix.now, stateAt(f)),
		Corrections: corrections(f),
	}
	if ci, ok := ix.cells[f.ID]; ok {
		obs := ix.byCell[ci.key]
		n.Cell = ci.key
		n.Observations = len(obs)
		n.Consistent = len(obs) >= 2 && sameResult(obs)
	}
	for _, r := range ix.reviewsByFact[f.ID] {
		if r.ClaimVersion != f.ClaimVersion {
			continue
		}
		n.Verifications = append(n.Verifications, VerificationNote{Verdict: r.Verdict, At: r.CreatedAt})
	}
	for _, r := range ix.retestsByFact[f.ID] {
		if r.AssertionVersion != f.ClaimVersion {
			continue
		}
		n.Retests = append(n.Retests, RetestNote{Status: r.Status, StartedAt: r.StartedAt})
	}
	n.Unreconciled = ix.unreconciled[strings.TrimSpace(f.EntityRef)]
	return n
}

// NoteForFact is one mounted fact's annotation for a reader that wants a single
// row (the task book's source-fact lines; ticket 04). It computes the same note
// ForIntent attaches and changes nothing about it. An unknown or unusable id
// yields an empty note: nothing to say is not a verdict.
func (ix *PremiseIndex) NoteForFact(id string) PremiseNote {
	f, ok := ix.facts[id]
	if !ok || f.Unusable() {
		return PremiseNote{Fact: id}
	}
	return ix.note(f)
}

// Flips returns the bounded flip list, freshest first.
func (ix *PremiseIndex) Flips(limit int) []Flip {
	if limit <= 0 {
		limit = FlipLimit
	}
	if len(ix.flips) > limit {
		return append([]Flip(nil), ix.flips[:limit]...)
	}
	if len(ix.flips) == 0 {
		return nil
	}
	return append([]Flip(nil), ix.flips...)
}

// sameResult reports whether every observation on a cell recorded the same
// result.
func sameResult(obs []CellObservation) bool {
	for _, o := range obs[1:] {
		if o.Result != obs[0].Result {
			return false
		}
	}
	return true
}

// isNegativeResult reads the dead-end convention's negative conclusions.
func isNegativeResult(result string) bool {
	switch result {
	case strings.TrimPrefix(model.ResultBlocked, model.ResultPrefix),
		strings.TrimPrefix(model.ResultDenied, model.ResultPrefix),
		strings.TrimPrefix(model.ResultNotFound, model.ResultPrefix):
		return true
	}
	return false
}

// corrections counts the assertion versions beyond the first.
func corrections(f model.Fact) int {
	if f.ClaimVersion > 1 {
		return int(f.ClaimVersion - 1)
	}
	return 0
}

// stateAt is the observation time a fact row carries: ObservedAt when the
// writer recorded one, else the row's created time. Same rule coverage's
// cells and coordination's reconciliation use.
func stateAt(f model.Fact) time.Time {
	if f.ObservedAt != nil {
		return *f.ObservedAt
	}
	return f.CreatedAt
}

// ageSeconds renders the distance to now in seconds; a zero row time or a
// future observation reads as "no age", never as a guessed number.
func ageSeconds(now time.Time, at time.Time) int64 {
	if at.IsZero() || at.After(now) {
		return 0
	}
	return int64(now.Sub(at).Seconds())
}
