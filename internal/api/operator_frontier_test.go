package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/board"
	"github.com/c1ayooo/4zrcin/internal/model"
)

func TestOperatorBoardExplainsBlockersWithoutChangingSessionFrontier(t *testing.T) {
	s, project, awaitingReview, _ := proofPolicyFixture(t)
	noEvidence, err := project.Store.AddFact(model.Fact{Kind: "artifact", Title: "sample metadata"})
	if err != nil {
		t.Fatal(err)
	}
	create := func(in model.Intent) string {
		t.Helper()
		created, err := project.Store.CreateIntent(in)
		if err != nil {
			t.Fatal(err)
		}
		return created.ID
	}
	stopped := create(model.Intent{Title: "stopped direction", FromFactIDs: []string{noEvidence.ID}, StoppedBy: model.StopActorOperator, StoppedReason: "fixture stop"})
	review := create(model.Intent{Title: "pending direction", FromFactIDs: []string{awaitingReview.ID}})
	withdrawn, err := project.Store.AddFact(model.Fact{Kind: "vuln", Title: "已撤回的结论"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := project.Store.WithdrawFact(withdrawn.ID, "operator", "", "判断不成立"); err != nil {
		t.Fatal(err)
	}
	standing := create(model.Intent{Title: "挂着已撤回事实的方向", FromFactIDs: []string{withdrawn.ID}})

	readOperator := func() map[string]operatorFrontierItem {
		t.Helper()
		rec := serveMux(t, s, httptest.NewRequest(http.MethodGet, "/api/board", nil))
		var body struct {
			Items []operatorFrontierItem `json:"operator_frontier"`
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("operator board: %d %s", rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		rows := make(map[string]operatorFrontierItem, len(body.Items))
		for _, row := range body.Items {
			rows[row.ID] = row
		}
		return rows
	}
	// Missing evidence is an advisory annotation, never a blocker: the stopped
	// row names its unevidenced premise, the unverified one stays ready, and
	// the stopped row is the only one that is not ready (Ready says the
	// direction itself can start, nothing about its facts).
	assertNoEvidence := func(row operatorFrontierItem) {
		t.Helper()
		if len(row.NoEvidenceFacts) != 1 || row.NoEvidenceFacts[0] != noEvidence.ID {
			t.Fatalf("no-evidence annotation: %+v", row)
		}
	}
	rows := readOperator()
	assertNoEvidence(rows[stopped])
	if row := rows[stopped]; len(row.PremiseIssues) != 0 {
		t.Fatalf("stopped row still blocked by a premise: %+v", row)
	}
	if row := rows[review]; !row.Ready || len(row.PremiseIssues) != 0 {
		t.Fatalf("unverified premise row should be ready: %+v", row)
	}
	if row := rows[stopped]; row.Ready || row.StoppedBy != model.StopActorOperator || len(row.PremiseIssues) != 0 {
		t.Fatalf("stopped row: %+v", row)
	}
	// A mounted fact that no longer stands is listed with its state, and it does
	// not clear Ready: the frontier flag only says the direction itself can
	// start. Dispatch is not refused on it either.
	if row := rows[standing]; !row.Ready || len(row.PremiseIssues) != 1 ||
		row.PremiseIssues[0].FactID != withdrawn.ID || row.PremiseIssues[0].Reason != "事实已撤回" {
		t.Fatalf("withdrawn premise row = %+v, want ready with one state-named issue", row)
	}

	for _, req := range []*http.Request{
		agentRequest(s, http.MethodGet, "/api/board"),
		harnessRequest(http.MethodGet, "/api/board"),
	} {
		rec := serveMux(t, s, req)
		var body struct {
			Frontier         []board.FrontierItem `json:"frontier"`
			OperatorFrontier json.RawMessage      `json:"operator_frontier"`
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("session board: %d %s", rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if len(body.OperatorFrontier) != 0 {
			t.Fatal("operator blocker details leaked to a session")
		}
		found := false
		for _, row := range body.Frontier {
			if row.ID == stopped {
				found = true
			}
		}
		if !found {
			t.Fatal("a stopped pending direction lost its frontier row")
		}
	}
}
