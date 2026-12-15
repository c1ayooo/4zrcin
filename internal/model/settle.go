package model

// 4z fork-owned. The settlement record the kalman branch stamps onto a run row
// (internal/kalman generates it; this file only carries the shape, the same way
// ReviewQuoteCheck rides with Review). Everything in it is mechanically provable
// from the run's own ledger rows; the record is written once at settlement and
// never rewritten afterwards.

// SettleRecord is what one run left in the ledger, recorded in the same
// settlement that writes the run's terminal status. A nil record on a settled
// row means the row never went through that settlement (an old row, or a
// crash-sweep convergence) — it is absence, not a zero-output claim.
type SettleRecord struct {
	// Facts is the run's landed facts other than notes; Notes is the note count.
	// Any fact on the row (including notes) is "output"; whether it reached
	// acceptance level is a different question nobody merges into this one.
	Facts int `json:"facts"`
	Notes int `json:"notes"`
	// VerifiedEvidence counts the run's declared originals that a reader can
	// verify (a digest the bytes can be checked against). An existing but
	// unverifiable row counts in neither counter — it says so by being absent.
	// The EvidenceIDs on a settled row are the authoritative set settlement
	// attached, so an id absent from the ledger cannot occur on the real write
	// path and counts nowhere.
	VerifiedEvidence int `json:"verified_evidence"`
	// MissingEvidence counts the originals the run declared that the ledger has
	// no bytes for: the distinct file citations (model.RefFile) on the run's
	// facts. A declared file that did not resolve is kept as a citation instead
	// of dropping the fact (internal/ledger/declare.go, "文件不存在（已作为引用
	// 保留）"), so this reads the citation, not the warnings and not an evidence
	// id.
	MissingEvidence int `json:"missing_evidence"`
	// Gain is the run's gain over the empty set it started from, in the
	// evaluator stop line's four acceptance-evidence categories. It is the same
	// computation the stop line judges at each verdict boundary
	// (evalstop.Evidence.GainOver), so the record and the stop line cannot
	// disagree: one definition of "this run added acceptance evidence". Notes
	// never count as facts; a note with a scope, a result and a declared
	// original counts as coverage.
	Gain SettleGain `json:"gain"`
	// PremiseDrift lists the frozen premises whose assertion version changed
	// while the run was live. Corrections after settlement never enter: the
	// record is frozen at settlement, and later drift stays with the read-time
	// premise_changed projection.
	PremiseDrift []PremiseDrift `json:"premise_drift,omitempty"`
	// FactClaims is the provenance list of a run-completed direction: which rows
	// this run landed and the assertion version each had at settlement, frozen
	// in landing order. Pointers only (fact id + claim version), never the
	// prose — a reader who wants the text reads the fact. A row corrected or
	// withdrawn afterwards never rewrites this list; the difference between it
	// and the current ledger is what the read-time provenance (internal/kalman)
	// serves, the same reading the done receipt does.
	FactClaims []SettledFactClaim `json:"fact_claims,omitempty"`
}

// SettledFactClaim is one row a run landed, frozen at settlement as a pointer.
type SettledFactClaim struct {
	FactID       string `json:"fact_id"`
	ClaimVersion uint64 `json:"claim_version"`
}

// SettleGain is the four acceptance-evidence categories of one run's gain,
// mirroring the stop line's Gain (internal/evalstop) so the frozen record and
// the live judgement share one shape.
type SettleGain struct {
	Facts        int `json:"facts"`
	Capabilities int `json:"capabilities"`
	Access       int `json:"access"`
	// Coverage is newly covered scope×condition×result space, negative outcomes
	// included: mapping denied space is progress even when nothing was obtained.
	Coverage int `json:"coverage"`
}

// PremiseDrift is one frozen premise that moved under a live run.
type PremiseDrift struct {
	FactID string `json:"fact_id"`
	// From is the assertion version frozen at dispatch; To is the version at
	// settlement. 0 for To means the row is no longer in the ledger.
	From uint64 `json:"from"`
	To   uint64 `json:"to"`
}
