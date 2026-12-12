package board

import (
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// NextFilter narrows which queued directions an executor may claim. An empty
// field filters nothing; the zero filter means "any independent direction".
type NextFilter struct {
	// Skills is the capability match: a candidate must carry at least one of
	// these skills. Empty means the caller named no capability, not "none
	// available".
	Skills []string
	// Node is an exact placement match. Empty means any node, including the
	// default one (a direction with an empty Node runs on the default node).
	Node string
	// Exclude skips directions the caller already knows about — its own
	// finished direction, or one it just failed to start.
	Exclude []string
}

// Next returns the queued directions an executor may claim, hottest first. It
// is a read model plus the same independence predicate dispatch uses; it claims
// nothing. The caller still goes through StartRun's CAS per candidate, so two
// executors reading the same list race there, not here (docs/07 §4.1).
//
// Heat only orders the list: a cold direction is still returned, because a low
// score is a planning hint, not an admission rule.
func Next(db store.DB, f NextFilter) []FrontierItem {
	if len(db.Intents) == 0 {
		return nil
	}
	// BuildFromDB already computes heat over every pending direction and sorts
	// before truncating; asking for one row per intent keeps the full frontier.
	view := BuildFromDB(db, len(db.Intents))
	byID := make(map[string]model.Intent, len(db.Intents))
	for _, in := range db.Intents {
		byID[in.ID] = in
	}
	excluded := make(map[string]bool, len(f.Exclude))
	for _, id := range f.Exclude {
		excluded[id] = true
	}
	skills := make(map[string]bool, len(f.Skills))
	for _, s := range f.Skills {
		if s != "" {
			skills[s] = true
		}
	}
	out := make([]FrontierItem, 0, len(view.Frontier))
	for _, fi := range view.Frontier {
		if !fi.Independent || excluded[fi.ID] {
			continue
		}
		in, ok := byID[fi.ID]
		if !ok {
			continue
		}
		if f.Node != "" && in.Node != f.Node {
			continue
		}
		if len(skills) > 0 && !sharesSkill(in.Skills, skills) {
			continue
		}
		out = append(out, fi)
	}
	return out
}

func sharesSkill(have []string, want map[string]bool) bool {
	for _, s := range have {
		if want[s] {
			return true
		}
	}
	return false
}
