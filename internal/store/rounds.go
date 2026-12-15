package store

// 4z: 决策轮序列（卡尔曼支线期 2）。类型、追加与求和都在这个自有文件里；
// 上游内核只带走 memory.go 的一个字段与 progress.go 的一行调用。

import (
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// RoundSeriesLimit is how many counted decision rounds the board keeps.
const RoundSeriesLimit = 8

// RoundCell is one counted decision round's reading: the three progress
// counters the stall already judged, plus the run gain sum of the intent runs
// that ended inside the round's window (the same window the counters read,
// from the previous counted round's observation to this one). A cell exists
// only for a counted round: handoff rounds and rounds that never reached the
// model are not observed, so they leave no cell.
//
// Gain sums only runs that carry a settlement record. Runs that ended without
// one (old rows, or a crash-sweep convergence) count nowhere in the gain and
// are not drawn as a measured zero: Unmeasured names them instead. A zero gain
// with Unmeasured 0 is a real measured zero — the window's runs settled and
// added nothing.
type RoundCell struct {
	Activity   int              `json:"activity"`
	Knowledge  int              `json:"knowledge"`
	Acceptance int              `json:"acceptance"`
	Gain       model.SettleGain `json:"gain"`
	// Unmeasured counts the window's ended intent runs without a settlement
	// record. It is the difference between "no output" and "not measured".
	Unmeasured int       `json:"unmeasured,omitempty"`
	At         time.Time `json:"at"`
}

// appendRoundCell appends the finished round's cell to the durable series and
// keeps only the most recent RoundSeriesLimit cells. The series rides Memory
// with the rest of the round bookkeeping, so a restart preserves it, and the
// write stays versionless (the caller's flushNoRev) so it cannot wake the
// commander: the series describes rounds that are already over.
func appendRoundCell(mem *Memory, out RoundProgress, runs []model.Run, at time.Time) {
	cell := RoundCell{
		Activity:   out.Activity,
		Knowledge:  out.Knowledge,
		Acceptance: out.Acceptance,
		At:         at,
	}
	// The window opens at the previous counted round's observation; the first
	// counted round has no earlier watermark and sums every ended run so far,
	// the same cumulative first reading the activity counter gives. Runs settle
	// under the store lock, so nothing can end inside this observation.
	var start time.Time
	if mem.LastRoundAt != nil {
		start = *mem.LastRoundAt
	}
	for i := range runs {
		r := runs[i]
		if r.IntentID == "" || r.EndedAt == nil || !r.EndedAt.After(start) {
			continue
		}
		if r.Settle == nil {
			cell.Unmeasured++
			continue
		}
		cell.Gain.Facts += r.Settle.Gain.Facts
		cell.Gain.Capabilities += r.Settle.Gain.Capabilities
		cell.Gain.Access += r.Settle.Gain.Access
		cell.Gain.Coverage += r.Settle.Gain.Coverage
	}
	series := append(mem.RoundSeries, cell)
	if len(series) > RoundSeriesLimit {
		// The trim copies into a fresh slice: readers holding an older snapshot
		// keep the cells they saw, and later appends never rewrite their array.
		series = append([]RoundCell(nil), series[len(series)-RoundSeriesLimit:]...)
	}
	mem.RoundSeries = series
}

// RoundSeries returns the durable series, oldest first; the last cell is the
// last counted round. The slice is copied: callers must not see later rounds
// appear under them.
func (s *Store) RoundSeries() []RoundCell {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db.Memory == nil {
		return nil
	}
	return append([]RoundCell(nil), s.db.Memory.RoundSeries...)
}
