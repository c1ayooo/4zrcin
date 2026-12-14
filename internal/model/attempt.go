package model

import "strings"

// The dead-end convention. A failed attempt is stored as an ordinary `note`
// fact; there is deliberately no new entity type. The tags carry the attempt
// marker and its result, the entity_ref says what was tried, and the doc holds
// the technique/payload family, the observed result and the evidence id or
// location. Readers (a later task book for the same entity) rely only on these
// structured fields, never on the title's wording.
const (
	// TagAttempt marks a note as "a path that was already tried".
	TagAttempt = "attempt"
	// Result tags are a small convention, not an enum gate: a writer may add
	// more detail in doc, and an unrecognized result still renders as written.
	ResultBlocked  = "result:blocked"
	ResultDenied   = "result:denied"
	ResultNotFound = "result:not-found"

	resultPrefix = "result:"

	// ResultPrefix is the exported spelling of the same convention, for
	// readers outside this file (the board's clue projection and the progress
	// metric) that must not invent a second prefix.
	ResultPrefix = resultPrefix
)

// AttemptResult reports whether f is a dead-end attempt record and returns its
// result tag value (blocked/denied/not-found/…), empty when the writer recorded
// none. The boundary is structural: only a note carrying the `attempt` tag
// qualifies. A withdrawn row is not a dead end to show — it is audit material.
func AttemptResult(f Fact) (string, bool) {
	if f.Kind != "note" || f.Withdrawn() {
		return "", false
	}
	attempt, result := false, ""
	for _, tag := range f.Tags {
		tag = strings.TrimSpace(tag)
		lower := strings.ToLower(tag)
		switch {
		case lower == TagAttempt:
			attempt = true
		case strings.HasPrefix(lower, resultPrefix):
			if v := strings.TrimSpace(tag[len(resultPrefix):]); v != "" {
				result = v
			}
		}
	}
	return result, attempt
}
