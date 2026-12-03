package api

import (
	"github.com/c1ayooo/4zrcin/internal/board"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

const (
	operatorPremiseLimit = 4
)

type operatorPremiseIssue struct {
	FactID string `json:"fact_id"`
	Reason string `json:"reason"`
}

type operatorFrontierItem struct {
	board.FrontierItem
	StoppedBy            string                 `json:"stopped_by,omitempty"`
	PremiseIssues        []operatorPremiseIssue `json:"premise_issues,omitempty"`
	OmittedPremiseIssues int                    `json:"omitted_premise_issues,omitempty"`
	// NoEvidenceFacts names mounted facts that registered no evidence. It is an
	// annotation, not a blocker: the dispatch freeze records the digest gap and
	// the direction still runs.
	NoEvidenceFacts []string `json:"no_evidence_facts,omitempty"`
}

// operatorFrontier adds an operator-only view of prerequisite metadata. It
// never changes the frontier seen by a session or used by the scheduler, and it
// does not append parked directions: a parked direction is out of the working
// view until an explicit reopen. PremiseIssues lists the mounted facts that do
// not stand now (missing or withdrawn); Ready only says the direction itself can
// start, not that its facts are settled.
func (s *Server) operatorFrontier(db store.DB, frontier []board.FrontierItem) []operatorFrontierItem {
	intents := make(map[string]model.Intent, len(db.Intents))
	for _, in := range db.Intents {
		intents[in.ID] = in
	}
	facts := make(map[string]model.Fact, len(db.Facts))
	for _, f := range db.Facts {
		facts[f.ID] = f
	}
	out := make([]operatorFrontierItem, 0, len(frontier))
	appendRow := func(f board.FrontierItem, in model.Intent) {
		row := operatorFrontierItem{FrontierItem: f, StoppedBy: in.StoppedBy}
		for _, id := range in.FromFactIDs {
			fact, ok := facts[id]
			if !ok {
				row.PremiseIssues = appendLimitedPremiseIssue(row.PremiseIssues, &row.OmittedPremiseIssues,
					operatorPremiseIssue{FactID: id, Reason: "挂载记录不存在"})
				continue
			}
			if fact.Unusable() {
				row.PremiseIssues = appendLimitedPremiseIssue(row.PremiseIssues, &row.OmittedPremiseIssues,
					operatorPremiseIssue{FactID: id, Reason: "事实已撤回"})
			}
			if len(fact.EvidenceIDs) == 0 && len(row.NoEvidenceFacts) < operatorPremiseLimit {
				row.NoEvidenceFacts = append(row.NoEvidenceFacts, id)
			}
		}
		out = append(out, row)
	}
	for _, f := range frontier {
		appendRow(f, intents[f.ID])
	}
	return out
}

// appendLimitedPremiseIssue keeps at most operatorPremiseLimit rows visible and
// counts the rest, so the operator sees the shape of the list without it
// flooding the frontier.
func appendLimitedPremiseIssue(rows []operatorPremiseIssue, omitted *int, issue operatorPremiseIssue) []operatorPremiseIssue {
	if len(rows) == operatorPremiseLimit {
		*omitted++
		return rows
	}
	return append(rows, issue)
}

// evidencePreserved used to live here. It was never called: the advisory
// annotation above is computed from len(EvidenceIDs) == 0, and the dispatch-time
// record lives in store.PrepareRunInput (which notes a digest gap instead of
// refusing). Keeping an unused helper in this file made it look as if the
// frontier enforced digest integrity, which it does not.
