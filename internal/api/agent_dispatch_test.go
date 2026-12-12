package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/model"
)

func refusalCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("refusal is not JSON: %v：%s", err, rec.Body.String())
	}
	return body.Code
}

// An executor that finishes its turn with a queued direction no longer has to
// wait for the commander's next round to start it. It shares the ordinary
// admission path, and the run row says who made the dispatch decision.
func TestExecutorDispatchesAnIndependentPendingDirection(t *testing.T) {
	s, ex := admissionServer(t)
	in, err := s.Store.CreateIntent(model.Intent{Title: "检查另一个只读入口"})
	if err != nil {
		t.Fatal(err)
	}
	who := collab.Identity{ParticipantID: collab.ParticipantID("in_self"), IntentID: "in_self"}
	rec := agentCall(t, s, who, http.MethodPost, "/api/intents/"+in.ID+"/run", nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("executor dispatch = %d %s", rec.Code, rec.Body.String())
	}
	var started struct {
		RunID        string `json:"run_id"`
		DispatchedBy string `json:"dispatched_by"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &started); err != nil {
		t.Fatal(err)
	}
	if started.RunID == "" || started.DispatchedBy != who.ParticipantID {
		t.Fatalf("dispatch receipt = %+v", started)
	}
	run, ok := s.Store.GetRun(started.RunID)
	if !ok {
		t.Fatal("accepted dispatch left no run row")
	}
	if run.DispatchedBy != who.ParticipantID || run.Status != model.RunRunning {
		t.Fatalf("run provenance = %+v", run)
	}
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 1 })
}

// The participant face is not a second admission path with fewer checks: it
// refuses work the commander/operator must judge (finished, parked, stopped,
// or not independent), and it refuses a full slot with the same capacity code.
func TestExecutorDispatchRefusesWorkOutsideItsScope(t *testing.T) {
	s, _ := admissionServer(t)
	who := collab.Identity{ParticipantID: collab.ParticipantID("in_self"), IntentID: "in_self"}

	parked, err := s.Store.CreateIntent(model.Intent{Title: "已停放的旧方向"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateIntent(parked.ID, func(i *model.Intent) { i.Status = model.StatusParked }); err != nil {
		t.Fatal(err)
	}
	if rec := agentCall(t, s, who, http.MethodPost, "/api/intents/"+parked.ID+"/run", nil); rec.Code != http.StatusConflict || refusalCode(t, rec) != "executor_dispatch_scope" {
		t.Fatalf("parked direction = %d %s", rec.Code, rec.Body.String())
	}

	stopped, err := s.Store.CreateIntent(model.Intent{Title: "上一轮失败的方向"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.UpdateIntent(stopped.ID, func(i *model.Intent) { i.StoppedReason = "运行失败：fixture" }); err != nil {
		t.Fatal(err)
	}
	if rec := agentCall(t, s, who, http.MethodPost, "/api/intents/"+stopped.ID+"/run", nil); rec.Code != http.StatusConflict || refusalCode(t, rec) != "intent_stopped" {
		t.Fatalf("stopped direction = %d %s", rec.Code, rec.Body.String())
	}

	// A premise still being produced by a live direction is legal to mount but
	// not the executor's call to start on.
	live, err := s.Store.CreateIntent(model.Intent{Title: "正在产出的方向"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Store.StartIntentRun(live.ID, "local", "", model.Run{}); err != nil {
		t.Fatal(err)
	}
	premise, err := s.Store.AddFact(model.Fact{IntentID: live.ID, Kind: "host", Title: "还在长的前提"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := s.Store.CreateIntent(model.Intent{Title: "依赖活产出的方向", FromFactIDs: []string{premise.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if rec := agentCall(t, s, who, http.MethodPost, "/api/intents/"+child.ID+"/run", nil); rec.Code != http.StatusConflict || refusalCode(t, rec) != "intent_not_independent" {
		t.Fatalf("dependent direction = %d %s", rec.Code, rec.Body.String())
	}

	s.MaxRuns = 1
	if rec := agentCall(t, s, who, http.MethodPost, "/api/intents/"+child.ID+"/run", nil); rec.Code != http.StatusConflict || refusalCode(t, rec) != "intent_not_independent" {
		t.Fatalf("capacity check ran before the independence check: %d %s", rec.Code, rec.Body.String())
	}
	free, err := s.Store.CreateIntent(model.Intent{Title: "独立方向"})
	if err != nil {
		t.Fatal(err)
	}
	rec := agentCall(t, s, who, http.MethodPost, "/api/intents/"+free.ID+"/run", nil)
	if rec.Code != http.StatusConflict || refusalCode(t, rec) != "capacity" {
		t.Fatalf("full slot = %d %s", rec.Code, rec.Body.String())
	}
}

// The project face records the same provenance for the two existing callers.
func TestExplicitDispatchRecordsOperatorAndCommander(t *testing.T) {
	s, _ := admissionServer(t)
	operatorIntent, err := s.Store.CreateIntent(model.Intent{Title: "操作员派发"})
	if err != nil {
		t.Fatal(err)
	}
	rec := call(t, s, http.MethodPost, "/api/intents/"+operatorIntent.ID+"/run", nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("operator dispatch = %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if run, _ := s.Store.GetRun(body.RunID); run.DispatchedBy != collab.OperatorID {
		t.Fatalf("operator run provenance = %q", run.DispatchedBy)
	}

	// A commander round reaches the same route with the session marker only.
	s.CancelAll()
	waitFor(t, 5*time.Second, func() bool { return s.RunningIntentCount() == 0 })
	commanderIntent, err := s.Store.CreateIntent(model.Intent{Title: "指挥官派发"})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	req := httptest.NewRequest(http.MethodPost, "/api/intents/"+commanderIntent.ID+"/run", nil)
	req = req.WithContext(WithAgentSurface(req.Context()))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("commander dispatch = %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if run, _ := s.Store.GetRun(body.RunID); run.DispatchedBy != collab.CommanderID {
		t.Fatalf("commander run provenance = %q", run.DispatchedBy)
	}
}
