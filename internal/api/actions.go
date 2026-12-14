package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/evidence"
	"github.com/c1ayooo/4zrcin/internal/ledger"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// goalEvidenceProblem is the goal-completion evidence rule: the first problem
// with the cited facts, in citation order. A goal may only be closed on facts
// that exist, stand (not withdrawn), are assertions rather than notes, and carry
// their own evidence whose registered originals still hash to their digest. An
// empty result means the receipt can be written. This is not premise admission:
// mounting a fact never runs it, closing a goal on it does.
func (s *Server) goalEvidenceProblem(factIDs []string) string {
	for _, id := range factIDs {
		f, ok := s.Store.FactByID(id)
		if !ok {
			return fmt.Sprintf("引用事实 %s 不存在", id)
		}
		if f.Unusable() {
			return fmt.Sprintf("引用事实 %s 已撤回，不能支持目标达成", id)
		}
		if !model.ReviewableKind(f.Kind) {
			return fmt.Sprintf("引用事实 %s 是线索（%s），不能支持目标达成", id, f.Kind)
		}
		if len(f.EvidenceIDs) == 0 {
			return fmt.Sprintf("引用事实 %s 没有证据，不能支持目标达成", id)
		}
		for _, eid := range f.EvidenceIDs {
			e, exists := s.Store.EvidenceByID(eid)
			if !exists || !store.EvidenceVerifiable(e) {
				return fmt.Sprintf("引用事实 %s 的原件 %s 不在账本里或没有保全摘要", id, eid)
			}
			if err := evidence.Verify(s.CaseRoot, e); err != nil {
				return fmt.Sprintf("引用事实 %s 的原件 %s 校验失败：%v", id, eid, err)
			}
		}
	}
	return ""
}

// completeGoal is the commander's evidence-gated close. The operator's
// POST /api/goals/{id}/met pins by hand; this one enforces the same rule the
// decider always had: cite facts that stand and carry their own evidence, plus
// the one-line reason (note), because the ledger and the console have to be
// able to answer "why is this met" long after the commander's session is gone.
func (s *Server) completeGoal(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		From []string `json:"from"`
		Note string   `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json: "+err.Error())
		return
	}
	if problem := s.goalEvidenceProblem(req.From); problem != "" {
		writeErr(w, 400, "目标依据未通过证据校验，请先核验："+problem)
		return
	}
	// A commander session reaches this route with its run identity attached by
	// the auth gate; the operator's console does not. Recording which of the two
	// stamped the goal is what lets reopen protect the operator's judgement
	// without taking the commander's own correction path away (D97/D98).
	byRun := ""
	if who, ok := identityOf(r); ok {
		byRun = who.RunID
	}
	// A request may omit the id (the commander's action does): the ledger picks
	// the first unmet goal. Resolve it the same way here so the receipt names
	// the revision it was computed against.
	goalID := strings.TrimSpace(id)
	if goalID == "" {
		for _, goal := range s.Store.Goals() {
			if !goal.Met && !goal.Closed {
				goalID = goal.ID
				break
			}
		}
	}
	receipt := s.coverageReceipt(goalID, req.From)
	g, err := ledger.CompleteGoalByRun(s.Store, id, req.From, req.Note, byRun, receipt)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	// The decision log is where the round's reasons are read back; recording
	// the statement there said "what was closed" but never "why" (D96).
	s.recordAction("complete", g.ID, g.Note)
	writeJSON(w, 200, g)
}

// nominatePlaybook is the commander's write path into the project's knowledge
// table: candidate only, provenance required, never overwrites a confirmed row.
// The rules live in ledger so the decider's action and this endpoint cannot
// drift apart.
func (s *Server) nominatePlaybook(w http.ResponseWriter, r *http.Request) {
	var req model.Playbook
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json: "+err.Error())
		return
	}
	pb, changed, err := ledger.NominatePlaybook(s.Store, req)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.recordAction("playbook", pb.ID, pb.Title)
	writeJSON(w, 200, map[string]any{"playbook": pb, "changed": changed})
}
