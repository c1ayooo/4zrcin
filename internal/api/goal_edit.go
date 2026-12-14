package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// A source reference proves who supplied the instruction, not that every
// interpretation of its prose is correct. The operator can inspect both the
// message and the durable goal change. Only a live commander may act for them.
func (s *Server) authorizeGoalDefinition(w http.ResponseWriter, r *http.Request, messageID string) (string, string, bool) {
	if !harnessSession(r) {
		return "", "", true
	}
	c := s.caller(r)
	run, live := s.Store.GetRun(c.runID)
	msg, exists := s.nativeMessageByID(strings.TrimSpace(messageID))
	if !c.agent || c.participant != collab.CommanderID || !live || run.Purpose != "commander" || run.Status != model.RunRunning || !exists || msg.From != collab.OperatorID || msg.To != collab.CommanderID || strings.TrimSpace(msg.Text) == "" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "目标变更必须由操作员执行，或由当前指挥官引用操作员发给指挥官的明确指令 operator_message_id", "code": "goal_operator_only"})
		return "", "", false
	}
	// The reference is the IOA application id the commander was shown; the goal
	// keeps it as provenance. The message body stays in IOA.
	return strings.TrimSpace(messageID), c.runID, true
}

func (s *Server) goalByID(id string) model.Goal {
	for _, g := range s.Store.Goals() {
		if g.ID == id {
			return g
		}
	}
	return model.Goal{ID: id}
}

// authorizeGoalWithdrawal decides who may withdraw a completion stamp.
//
// The operator may always; a commander session may only withdraw a stamp a
// commander run made. A stamp with an empty MetByRun is the operator's manual
// pin — or a goal stamped before that field existed — and a session erasing it
// would silently delete the operator's judgement and its one-line reason, with
// no round log to point at. The session path still requires a live commander
// round, the same identity gate authorizeGoalDefinition uses, so a stale token
// cannot erase a commander's own stamp either.
func (s *Server) authorizeGoalWithdrawal(w http.ResponseWriter, r *http.Request, g model.Goal) bool {
	if !harnessSession(r) {
		return true
	}
	if strings.TrimSpace(g.MetByRun) == "" {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "这一版目标由操作员手工盖章：撤销必须由操作员执行",
			"code":  "goal_operator_only",
		})
		return false
	}
	c := s.caller(r)
	run, live := s.Store.GetRun(c.runID)
	if !c.agent || c.participant != collab.CommanderID || !live || run.Purpose != "commander" || run.Status != model.RunRunning {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "撤销盖章只能由活着的指挥官轮次执行",
			"code":  "goal_operator_only",
		})
		return false
	}
	return true
}

// updateGoal edits a goal definition. It requires the revision the caller read:
// the goal statement is the goal document, and two editors (this dialog and the
// documents page) must not overwrite each other silently. The revision check and
// the edit happen in one store transaction. coverage_manifest carries the
// three-state field semantics: an omitted key keeps the saved manifest, an
// explicit null clears it, an object replaces it after normalization — and a
// manifest change moves the goal revision exactly like a statement edit.
func (s *Server) updateGoal(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Statement         string          `json:"statement"`
		Start             string          `json:"start"`
		CoverageManifest  json.RawMessage `json:"coverage_manifest"`
		OperatorMessageID string          `json:"operator_message_id"`
		Revision          *uint64         `json:"revision"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	ref, run, ok := s.authorizeGoalDefinition(w, r, req.OperatorMessageID)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if req.Revision == nil {
		current := s.documentsView()[store.DocumentGoal]
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "目标编辑必须带修订号：刷新看当前版再改",
			"code":    "document_conflict",
			"current": map[string]any{"revision": current.Revision, "updated_at": current.UpdatedAt},
		})
		return
	}
	manifest, manifestSet, err := decodeCoverageManifest(req.CoverageManifest)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	doc, err := s.Store.SaveGoalDocumentWithManifest(*req.Revision, id, req.Statement, req.Start, ref, run, documentAuthor(r), manifest, manifestSet)
	if err != nil {
		if errors.Is(err, store.ErrDocumentConflict) {
			current := s.documentsView()[store.DocumentGoal]
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":   "目标已被改过：刷新看当前版再改",
				"code":    "document_conflict",
				"current": map[string]any{"revision": current.Revision, "updated_at": current.UpdatedAt},
			})
			return
		}
		writeErr(w, 409, err.Error())
		return
	}
	// A save that did not move the revision changed nothing: it must not buy
	// a round any more than a duplicate append does. A manifest change moves
	// the revision, so it wakes the commander through this same check.
	if doc.Revision != *req.Revision {
		s.wakeAfterOperatorWrite(r, "goal")
	}
	s.recordAction("goal_update", id, req.Statement)
	writeJSON(w, 200, s.goalByID(id))
}

// decodeCoverageManifest decodes the editor's three-state coverage_manifest
// field: an absent key (len 0) keeps the saved manifest, the literal null
// clears it, and anything else must decode to a valid manifest (normalized
// here so a bad list is a 400 before the store transaction runs). The store
// validates again under the lock — the handler check is for the status code,
// the store check is the invariant.
func decodeCoverageManifest(raw json.RawMessage) (*model.CoverageManifest, bool, error) {
	if len(raw) == 0 {
		return nil, false, nil
	}
	if strings.TrimSpace(string(raw)) == "null" {
		return nil, true, nil
	}
	var m model.CoverageManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, false, fmt.Errorf("coverage_manifest 解析失败：%v", err)
	}
	clean, err := store.NormalizeCoverageManifest(&m)
	if err != nil {
		return nil, false, err
	}
	return clean, true, nil
}

// goalRevisions serves GET /api/goals/{id}/revisions: the goal row's own
// version journal with each revision's statement, manifest and stamped
// receipt, newest first. Every row replays what was saved at that revision —
// an old receipt is never recomputed against the current manifest or the
// current facts. updated_by names the author of that revision: on a stamped
// revision that is the stamping run (the operator's manual pin reads
// "operator"), everywhere else it is whoever wrote the definition text.
func (s *Server) goalRevisions(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	known := false
	for _, g := range s.Store.Goals() {
		if g.ID == id {
			known = true
			break
		}
	}
	if !known {
		writeErr(w, http.StatusNotFound, "goal not found")
		return
	}
	rows := []goalRevisionRow{}
	for _, c := range s.Store.History("goal", id) {
		var g model.Goal
		if err := json.Unmarshal(c.Value, &g); err != nil {
			continue
		}
		author := g.UpdatedBy
		if g.Met {
			// The stamp is this revision's event: name the round that made it
			// (a manual pin has no run, and reads as the operator's).
			author = g.MetByRun
			if author == "" {
				author = "operator"
			}
		}
		rows = append(rows, goalRevisionRow{
			Revision:         c.Version,
			Statement:        g.Statement,
			UpdatedAt:        c.At,
			UpdatedBy:        author,
			CoverageManifest: g.CoverageManifest,
			CoverageReceipt:  g.Coverage,
		})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Revision > rows[j].Revision })
	writeJSON(w, http.StatusOK, map[string]any{"revisions": rows})
}

// goalRevisionRow is one entry of the goal's revision journal.
type goalRevisionRow struct {
	Revision         uint64                  `json:"revision"`
	Statement        string                  `json:"statement"`
	UpdatedAt        time.Time               `json:"updated_at"`
	UpdatedBy        string                  `json:"updated_by,omitempty"`
	CoverageManifest *model.CoverageManifest `json:"coverage_manifest,omitempty"`
	CoverageReceipt  *model.CoverageReceipt  `json:"coverage_receipt,omitempty"`
}

func (s *Server) closeGoal(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Reason            string `json:"reason"`
		OperatorMessageID string `json:"operator_message_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	ref, run, ok := s.authorizeGoalDefinition(w, r, req.OperatorMessageID)
	if !ok {
		return
	}
	g, err := s.Store.CloseGoal(r.PathValue("id"), req.Reason, ref, run)
	if err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	s.recordAction("goal_close", g.ID, g.ClosedReason)
	s.wakeAfterOperatorWrite(r, "goal")
	writeJSON(w, 200, g)
}
