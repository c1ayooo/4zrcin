package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// 工单 02（前提可靠性与翻转清单）：操作员的 /api/board 带前提标注与翻转清单，
// 执行者会话的 board 不带——排过序的清单对执行者会读成任务队列（热事实清单的
// 同一条边界）。复现的真实失败：一条旧否定事实被当成确定前提（见
// docs/ctf-swarm-observations.md），读面上没有任何可靠性信号可看。
func TestOperatorBoardCarriesPremiseProjection(t *testing.T) {
	s, _ := newBindingServer(t)
	seen := time.Now().Add(-2 * time.Hour)
	ev, err := s.Store.AddEvidence(model.Evidence{
		Name: "capture", URI: "evidence/capture.bin",
		Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous},
	})
	if err != nil {
		t.Fatal(err)
	}
	f1, err := s.Store.AddFact(model.Fact{
		Kind: "note", EntityRef: "host:10.0.0.5",
		AppliesTo:   &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
		Tags:        []string{model.TagAttempt, model.ResultDenied},
		EvidenceIDs: []string{ev.ID}, ObservedAt: &seen, SourceRunID: "r1",
	})
	if err != nil {
		t.Fatal(err)
	}
	f2, err := s.Store.AddFact(model.Fact{
		Kind: "note", EntityRef: "host:10.0.0.5",
		AppliesTo:   &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
		Tags:        []string{model.TagAttempt, model.ResultPrefix + "success"},
		EvidenceIDs: []string{ev.ID}, SourceRunID: "r1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.CreateIntent(model.Intent{
		Title: "consumer", Status: model.StatusPending, FromFactIDs: []string{f1.ID, f2.ID},
	}); err != nil {
		t.Fatal(err)
	}

	operator := serveMux(t, s, httptest.NewRequest(http.MethodGet, "/api/board", nil))
	if operator.Code != http.StatusOK {
		t.Fatalf("operator board: %d %s", operator.Code, operator.Body.String())
	}
	var view struct {
		Flips []struct {
			Key     string `json:"key"`
			Results []struct {
				Result       string `json:"result"`
				Fact         string `json:"fact"`
				ClaimVersion uint64 `json:"claim_version"`
			} `json:"results"`
		} `json:"premise_flips"`
		Frontier []struct {
			ID    string `json:"id"`
			Notes []struct {
				Fact         string `json:"fact"`
				Observations int    `json:"observations"`
				Negative     bool   `json:"negative"`
			} `json:"premise_reliability"`
		} `json:"frontier"`
	}
	if err := json.Unmarshal(operator.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if len(view.Flips) != 1 || len(view.Flips[0].Results) != 2 {
		t.Fatalf("operator board flips = %+v, want one cell with two sides", view.Flips)
	}
	if view.Flips[0].Results[0].Fact != f1.ID || view.Flips[0].Results[0].ClaimVersion != 1 ||
		view.Flips[0].Results[1].Fact != f2.ID || view.Flips[0].Results[1].ClaimVersion != 1 {
		t.Fatalf("flip results = %+v, want %s then %s with versions", view.Flips[0].Results, f1.ID, f2.ID)
	}
	var row *struct {
		ID    string `json:"id"`
		Notes []struct {
			Fact         string `json:"fact"`
			Observations int    `json:"observations"`
			Negative     bool   `json:"negative"`
		} `json:"premise_reliability"`
	}
	for i := range view.Frontier {
		if view.Frontier[i].ID != "" && len(view.Frontier[i].Notes) > 0 {
			row = &view.Frontier[i]
		}
	}
	if row == nil {
		t.Fatalf("operator board frontier carries no premise notes: %s", operator.Body.String())
	}

	session := serveMux(t, s, harnessRequest(http.MethodGet, "/api/board"))
	if session.Code != http.StatusOK {
		t.Fatalf("session board: %d %s", session.Code, session.Body.String())
	}
	if strings.Contains(session.Body.String(), `"premise_flips"`) ||
		strings.Contains(session.Body.String(), `"premise_reliability"`) {
		t.Fatalf("session board carries the premise projection: %s", session.Body.String())
	}
}
