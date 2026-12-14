package api

// Setting a goal's declared acceptance surface.
//
// The operator (or a commander acting on an explicit operator instruction)
// names the hosts/path prefixes/conditions the goal is expected to cover. The
// scope is an input to the work, never a verdict: it feeds the coverage
// projection, the stamp receipt and the universal stop line. It does not
// dispatch anything and does not gate a run.
//
// This endpoint is separate from the goal statement edit because the statement
// carries a document revision while the scope is a plain recorded selection.
// The store still writes it under the ledger lock and validates prefixes.

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

func (s *Server) setGoalCoverage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		model.GoalCoverage
		// CoverageManifest is read only to refuse it: the manifest belongs to
		// the goal definition (POST /api/goals/{id}/update), and silently
		// dropping it here would make an editor believe a list was saved.
		CoverageManifest  json.RawMessage `json:"coverage_manifest"`
		OperatorMessageID string          `json:"operator_message_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if _, _, ok := s.authorizeGoalDefinition(w, r, req.OperatorMessageID); !ok {
		return
	}
	if len(req.CoverageManifest) > 0 {
		writeErr(w, http.StatusBadRequest, "coverage_manifest 不在这里写：清单随目标定义保存，用 POST /api/goals/{id}/update 提交")
		return
	}
	scope, err := store.NormalizeGoalCoverage(&req.GoalCoverage)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	g, err := s.Store.SetGoalCoverageScope(r.PathValue("id"), scope)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAction("goal_coverage", g.ID, coverageActionText(g.CoverageScope))
	writeJSON(w, http.StatusOK, g)
}

// coverageActionText is the one-line decision-log receipt. It names counts,
// never the whole scope text: the goal row is the record.
func coverageActionText(scope *model.GoalCoverage) string {
	if scope == nil {
		return "清除覆盖范围"
	}
	return "覆盖范围：主机 " + strconv.Itoa(len(scope.Hosts)) +
		"，前缀 " + strconv.Itoa(len(scope.PathPrefixes)) +
		"，条件 " + strconv.Itoa(len(scope.Conditions)) +
		"，豁免 " + strconv.Itoa(len(scope.Waivers))
}
