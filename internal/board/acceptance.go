package board

import (
	"strings"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// acceptanceTagPrefix marks a fact as the ledger answer to an acceptance
// member: a declaration carrying tag "accept:<id>" binds to that member. The
// binding is data the executor writes through the ordinary declaration path —
// no new protocol field — and it is a claim, not a verdict: the board still
// checks evidence before calling a member "result".
const acceptanceTagPrefix = "accept:"

// deriveAcceptance returns a copy of the manifest with each member's status
// and evidence refs filled from this intent's facts. It is a read-time
// projection, never persisted: the ledger's facts are the truth, so a later
// correction or withdrawal changes the answer on the next board build.
//
// Rules (all judgements remain with the decider — a status never gates a run):
//   - result: a non-withdrawn fact carries the tag AND has at least one
//     verifiable evidence row (a digest a reader could check);
//   - no_evidence: such a fact exists but carries no verifiable evidence;
//   - unattributed: the fact names evidence, but the originals cannot be
//     bound to a result (nothing verifiable could be attributed);
//   - pending: no fact carries the tag.
//
// "excluded" is an operator decision recorded at receipt time (P2); this
// derivation never invents it.
func deriveAcceptance(a *model.Acceptance, intentID string, facts []model.Fact, evidenceByID map[string]model.Evidence) *model.Acceptance {
	if a == nil || len(a.Criteria) == 0 {
		return nil
	}
	out := &model.Acceptance{Mode: a.Mode, Criteria: make([]model.AcceptanceCriterion, len(a.Criteria))}
	// index this intent's live facts by the members they claim
	claims := make(map[string][]model.Fact)
	for _, f := range facts {
		if f.IntentID != intentID || f.Withdrawn() {
			continue
		}
		for _, tag := range f.Tags {
			if id, ok := strings.CutPrefix(tag, acceptanceTagPrefix); ok && id != "" {
				claims[id] = append(claims[id], f)
			}
		}
	}
	for i, c := range a.Criteria {
		out.Criteria[i] = model.AcceptanceCriterion{ID: c.ID, Text: c.Text, Status: model.AcceptancePending}
		fs := claims[c.ID]
		if len(fs) == 0 {
			continue
		}
		verifiable := 0
		named := 0
		refs := make([]string, 0)
		// A result must come from a fact that is not a bare hypothesis. A
		// generalization claims a whole class, so it needs at least two distinct
		// verifiable observations (enumerated evidence) to count; a single one is
		// shown as "unattributed" and never silently promoted to a universal
		// result. These are read-time signals, never gates on a run.
		result := false
		for _, f := range fs {
			factVerifiable := 0
			for _, eid := range f.EvidenceIDs {
				named++
				refs = append(refs, eid)
				if e, ok := evidenceByID[eid]; ok && store.EvidenceVerifiable(e) {
					factVerifiable++
					verifiable++
				}
			}
			switch f.ClaimForm {
			case model.ClaimHypothesis:
				// An inference never establishes a result.
			case model.ClaimGeneralization:
				if factVerifiable >= 2 {
					result = true
				}
			default: // observation or unshaped legacy fact
				if factVerifiable > 0 {
					result = true
				}
			}
		}
		out.Criteria[i].EvidenceRefs = refs
		switch {
		case result:
			out.Criteria[i].Status = model.AcceptanceResult
		case named > 0:
			out.Criteria[i].Status = model.AcceptanceUnattributed
		default:
			out.Criteria[i].Status = model.AcceptanceNoEvidence
		}
	}
	return out
}
