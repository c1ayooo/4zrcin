package board

import (
	"sort"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// Entity scope values classify one fact's recorded entity_ref against the
// direction's target entity set. They are display vocabulary: the scope is
// derived from the ledger on every read and never gates a dispatch or an
// evidence judgement.
const (
	// EntityScopeOwn marks a fact whose recorded entity belongs to the target the
	// direction is working on.
	EntityScopeOwn = "own"
	// EntityScopeOther marks a fact whose recorded entity belongs to a different
	// target. It can be an analogy or a lead, never this target's evidence.
	EntityScopeOther = "other"
	// EntityScopeUnknown marks a fact that records no entity, so no attribution
	// is possible from the ledger alone.
	EntityScopeUnknown = "unknown"
)

// TargetEntityRefs returns the entities this direction is aimed at. The
// explicitly recorded interest entities win; when that set is empty the
// entities of the direction's mounted facts are used, and only when those
// record none does it fall back to the facts it reads as references. Reading a
// fact never makes its entity a target while the direction already mounted a
// fact with a recorded entity: that is exactly how a cross-target reference
// stays visible as a reference.
func TargetEntityRefs(in model.Intent, facts map[string]model.Fact) map[string]bool {
	set := map[string]bool{}
	for _, ref := range in.InterestEntityRefs {
		if ref = strings.TrimSpace(ref); ref != "" {
			set[ref] = true
		}
	}
	if len(set) > 0 {
		return set
	}
	add := func(ids []string) {
		for _, id := range ids {
			if f, ok := facts[id]; ok {
				if ref := strings.TrimSpace(f.EntityRef); ref != "" {
					set[ref] = true
				}
			}
		}
	}
	add(in.FromFactIDs)
	if len(set) > 0 {
		return set
	}
	add(in.ContextFactIDs)
	add(in.PinnedFactIDs)
	return set
}

// TargetEntityRefList is the same set as a sorted list for a JSON view. Sorting
// keeps the displayed basis stable across snapshots.
func TargetEntityRefList(in model.Intent, facts map[string]model.Fact) []string {
	set := TargetEntityRefs(in, facts)
	out := make([]string, 0, len(set))
	for ref := range set {
		out = append(out, ref)
	}
	sort.Strings(out)
	return out
}

// FactEntityScope classifies one fact. An empty recorded entity is unknown; an
// entity in the target set is this direction's own; any other recorded entity
// belongs to another target.
func FactEntityScope(f model.Fact, target map[string]bool) string {
	if strings.TrimSpace(f.EntityRef) == "" {
		return EntityScopeUnknown
	}
	if target[f.EntityRef] {
		return EntityScopeOwn
	}
	return EntityScopeOther
}
