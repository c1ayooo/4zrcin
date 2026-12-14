package model

// 4z fork-owned. The deterministic quote check a review record carries next
// to the model's verdict (internal/verifier/quotes.go).

// ReviewQuoteCheck is the per-review quote tally: three totals plus one row
// per quote, so a reader can see every transcribed line and where it landed.
type ReviewQuoteCheck struct {
	Matched    int               `json:"matched"`
	Unmatched  int               `json:"unmatched"`
	NotChecked int               `json:"not_checked"`
	Items      []ReviewQuoteItem `json:"items"`
}

// ReviewQuoteItem is one extracted quote's outcome. EvidenceID/Start/End are
// set only when the quote was located verbatim (byte offsets into that
// evidence body, End exclusive).
type ReviewQuoteItem struct {
	Quote      string `json:"quote"`
	Verdict    string `json:"verdict"` // matched|unmatched|not_checked
	EvidenceID string `json:"evidence_id,omitempty"`
	Start      int64  `json:"start,omitempty"`
	End        int64  `json:"end,omitempty"`
}
