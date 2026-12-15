package store

// 4z fork-owned. The kalman settlement record rides the run row; this file owns
// its detachment so the kernel's detachRun stays a single call.

import (
	"github.com/c1ayooo/4zrcin/internal/model"
)

// detachSettle copies a settlement record including its premise-drift slice and
// its frozen fact-claim list, so a caller mutating a returned run row cannot
// reach the ledger's slice memory. The frozen list is the provenance basis of a
// run-completed direction; sharing its backing with the ledger would let a
// reader rewrite what settlement saw.
func detachSettle(r *model.SettleRecord) *model.SettleRecord {
	if r == nil {
		return nil
	}
	out := *r
	out.PremiseDrift = append([]model.PremiseDrift(nil), r.PremiseDrift...)
	out.FactClaims = append([]model.SettledFactClaim(nil), r.FactClaims...) // 4z: 溯源冻结清单随读脱离
	return &out
}
