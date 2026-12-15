package kalman

// 4z fork-owned. One construction for "this run's facts as acceptance
// evidence": the evaluator stop line judges its dry rounds on it and the
// settlement record freezes the run gain from it. One definition, one place —
// a change to the acceptance-evidence keys is made here and both readers move
// together, so the board's progress and the record cannot disagree.

import (
	"github.com/c1ayooo/4zrcin/internal/evalstop"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// RunEvidence reads one run's ledger facts into the stop line's evidence set:
// the facts the run declared, not notes and not other runs' rows. Conditions
// are recorded on the evidence rows; a declaration that is still pending
// settlement has none yet, and its coverage key then carries the scope and
// result without a condition. The key is still a key: the same pending
// declaration re-read adds nothing.
func RunEvidence(st *store.Store, runID string) evalstop.Evidence {
	out := evalstop.NewEvidence()
	if st == nil {
		return out
	}
	for _, f := range st.RunFacts(runID) {
		var conditions []string
		for _, id := range f.EvidenceIDs {
			if ev, ok := st.EvidenceByID(id); ok {
				if label := ev.Conditions.Label(); label != "" {
					conditions = append(conditions, label)
				}
			}
		}
		out.AddFact(f, conditions...)
	}
	return out
}
