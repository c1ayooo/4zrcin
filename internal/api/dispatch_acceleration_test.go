package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// An executor's registration is the one write nobody else is waiting on: the
// commander used to learn about it only at the next heartbeat (or when some
// other event woke it), so a finished run could leave a registered direction
// queued for tens of seconds. The registration now schedules a normal,
// debounced round. Registration still starts nothing by itself.
func TestExecutorRegistrationWakesTheCommander(t *testing.T) {
	s, _ := newBindingServer(t)
	obs := startWakeObserver(t, s)

	body, _ := json.Marshal(map[string]any{
		"title": "检查 10.0.0.5 的只读接口", "description": "下一步",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/intents", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req = req.WithContext(WithIdentity(req.Context(), collab.Identity{
		ParticipantID: collab.ParticipantID("in_executor"), IntentID: "in_executor",
	}))
	mux := http.NewServeMux()
	s.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("executor registration = %d %s", rec.Code, rec.Body.String())
	}
	var in model.Intent
	if err := json.Unmarshal(rec.Body.Bytes(), &in); err != nil {
		t.Fatal(err)
	}
	if in.Status != model.StatusPending {
		t.Fatalf("registration started the direction: status %s", in.Status)
	}

	select {
	case got := <-obs.rounds:
		if got.wake != "intent_registered" {
			t.Fatalf("wake = %q, want intent_registered", got.wake)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("executor registration scheduled no commander round")
	}

	// The operator's own registration is already followed by the console's
	// explicit dispatch decision: it must not buy a second round.
	call(t, s, http.MethodPost, "/api/intents", map[string]any{"title": "操作员登记"})
	obs.quiet(t)
}

// A full concurrency ceiling is a wait, not a bad direction. The refusal names
// the ceiling it hit so the commander can start other work in the same round
// instead of re-reading prose from an opaque 409.
func TestDispatchCapacityRefusalCarriesACode(t *testing.T) {
	s, _ := admissionServer(t)
	s.MaxRuns = 1
	if _, err := s.Store.AddRun(model.Run{IntentID: "in_busy"}); err != nil {
		t.Fatal(err)
	}
	in, err := s.Store.CreateIntent(model.Intent{Title: "第二条独立工作"})
	if err != nil {
		t.Fatal(err)
	}
	rec := call(t, s, http.MethodPost, "/api/intents/"+in.ID+"/run", nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("dispatch over capacity = %d %s", rec.Code, rec.Body.String())
	}
	var refusal struct {
		Code  string `json:"code"`
		Scope string `json:"scope"`
		Limit int    `json:"limit"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &refusal); err != nil {
		t.Fatalf("refusal is not JSON: %v：%s", err, rec.Body.String())
	}
	if refusal.Code != "capacity" || refusal.Scope != "project" || refusal.Limit != 1 {
		t.Fatalf("capacity refusal = %+v", refusal)
	}
}
