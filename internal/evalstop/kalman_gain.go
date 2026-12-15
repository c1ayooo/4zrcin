package evalstop

// 4z fork-owned. The kalman branch freezes a run's gain into its settlement
// record through this wrapper, so the record reads the same keys and
// categories the stop line judges — the gain has this one definition, and
// readers who persist it do not re-derive it.

// GainOver returns how much e adds over baseline, by category. It is the same
// computation the observer applies at every verdict boundary (its first judged
// boundary runs against an empty baseline — that is the run gain), exported
// for the settlement record (internal/kalman) instead of duplicating the keys.
func (e Evidence) GainOver(baseline Evidence) Gain { return baseline.gain(e) }
