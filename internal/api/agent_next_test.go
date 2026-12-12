package api

import (
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/model"
)

type nextReceipt struct {
	RunID        string `json:"run_id"`
	IntentID     string `json:"intent_id"`
	DispatchedBy string `json:"dispatched_by"`
}

// An executor with a free slot pulls the next direction instead of waiting for
// the commander. The receipt names the run and records who took it.
func TestExecutorPullsNextDirection(t *testing.T) {
	s, ex := admissionServer(t)
	hot, err := s.Store.CreateIntent(model.Intent{Title: "热方向"})
	if err != nil {
		t.Fatal(err)
	}
	who := collab.Identity{ParticipantID: collab.ParticipantID("in_self"), IntentID: "in_self"}
	rec := agentCall(t, s, who, http.MethodPost, "/api/intents/next", map[string]any{"exclude": []string{"in_unknown"}})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("pull = %d %s", rec.Code, rec.Body.String())
	}
	var got nextReceipt
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.IntentID != hot.ID || got.RunID == "" || got.DispatchedBy != who.ParticipantID {
		t.Fatalf("receipt = %+v", got)
	}
	run, ok := s.Store.GetRun(got.RunID)
	if !ok || run.DispatchedBy != who.ParticipantID {
		t.Fatalf("run provenance = %+v", run)
	}
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 1 })

	// The only direction is now running: nothing left to pull.
	if rec := agentCall(t, s, who, http.MethodPost, "/api/intents/next", nil); rec.Code != http.StatusConflict || refusalCode(t, rec) != "no_work" {
		t.Fatalf("empty queue = %d %s", rec.Code, rec.Body.String())
	}
}

// A full slot is capacity, not "no work": the caller can tell "raise the cap or
// wait" from "the ledger has nothing for me".
func TestExecutorPullReportsCapacity(t *testing.T) {
	s, _ := admissionServer(t)
	busy, err := s.Store.CreateIntent(model.Intent{Title: "占槽的方向"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Store.StartIntentRun(busy.ID, "local", "", model.Run{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Store.CreateIntent(model.Intent{Title: "排队的独立方向"}); err != nil {
		t.Fatal(err)
	}
	s.MaxRuns = 1
	who := collab.Identity{ParticipantID: collab.ParticipantID("in_self"), IntentID: "in_self"}
	rec := agentCall(t, s, who, http.MethodPost, "/api/intents/next", nil)
	if rec.Code != http.StatusConflict || refusalCode(t, rec) != "capacity" {
		t.Fatalf("full slot = %d %s", rec.Code, rec.Body.String())
	}
}

// Two executors pulling at once must not both claim the same direction: the CAS
// in StartRun decides, and the loser gets no_work.
func TestConcurrentPullsClaimOnce(t *testing.T) {
	s, _ := admissionServer(t)
	if _, err := s.Store.CreateIntent(model.Intent{Title: "唯一候选"}); err != nil {
		t.Fatal(err)
	}
	who := collab.Identity{ParticipantID: collab.ParticipantID("in_self"), IntentID: "in_self"}
	codes := make([]int, 2)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i] = agentCall(t, s, who, http.MethodPost, "/api/intents/next", nil).Code
		}(i)
	}
	wg.Wait()
	accepted, conflict := 0, 0
	for _, c := range codes {
		switch c {
		case http.StatusAccepted:
			accepted++
		case http.StatusConflict:
			conflict++
		}
	}
	if accepted != 1 || conflict != 1 {
		t.Fatalf("concurrent pulls = %v, want one 202 and one 409", codes)
	}
}

// The pull route is on the participant face only: without a run identity it
// refuses before touching the ledger.
func TestPullRequiresParticipantIdentity(t *testing.T) {
	s, _ := admissionServer(t)
	rec := agentCall(t, s, collab.Identity{}, http.MethodPost, "/api/intents/next", nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated pull = %d %s", rec.Code, rec.Body.String())
	}
}
