package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/decider"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

func deadlineOf(t *testing.T, rec *httptest.ResponseRecorder) (store.CommanderDeadline, bool) {
	t.Helper()
	var out struct {
		Deadline *store.CommanderDeadline `json:"deadline"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode %s: %v", rec.Body.String(), err)
	}
	if out.Deadline == nil {
		return store.CommanderDeadline{}, false
	}
	return *out.Deadline, true
}

func deadlineCall(t *testing.T, s *Server, method string, body any) *httptest.ResponseRecorder {
	t.Helper()
	rec := call(t, s, method, "/api/commander/deadline", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s deadline = %d %s", method, rec.Code, rec.Body.String())
	}
	return rec
}

// The commander sets its own time box through the control plane, and the round
// loop must hear about it: while the loop is asleep nothing else recomputes its
// timer, so a deadline set from inside a round would otherwise wait for the
// next heartbeat to be noticed. Setting it buys no round by itself; the one
// round it buys is the wake at the deadline, carrying the note.
func TestCommanderDeadlineSetFromARoundReachesTheLoopAndWakesOnce(t *testing.T) {
	s, _, st := newCommanderServer(t)
	prompts := make(chan string, 8)
	var r *decider.Runner
	r = decider.NewRunner(st, nil, "")
	r.ModelName = "fixture"
	r.Debounce = time.Millisecond
	r.Heartbeat = time.Hour
	r.Commander = func(_ context.Context, prompt string, _ bool) (decider.RoundResult, error) {
		prompts <- prompt
		return decider.RoundResult{}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	r.Start(ctx)
	s.Decider = r

	// The wire form is RFC3339 at second precision, like the current time the
	// round prompt shows; the test compares against the same truncation.
	due := time.Now().Add(40 * time.Millisecond).Truncate(time.Second)
	deadlineCall(t, s, http.MethodPut, map[string]any{"due_at": due.Format(time.RFC3339), "note": "18:45 收口"})
	got, ok := deadlineOf(t, deadlineCall(t, s, http.MethodGet, nil))
	if !ok || !got.DueAt.Equal(due) || got.Note != "18:45 收口" || got.SetByRun != "" {
		t.Fatalf("stored deadline = %+v (operator sets it without a run)", got)
	}
	if got := r.Status().Deadline; got == nil || !got.DueAt.Equal(due) {
		t.Fatalf("decider status deadline = %+v", got)
	}

	select {
	case prompt := <-prompts:
		if !strings.Contains(prompt, "备注：18:45 收口") || !strings.Contains(prompt, `"code":"commander_deadline"`) {
			t.Fatalf("deadline round prompt lacks the note:\n%.400s", prompt)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a deadline set while the loop slept never woke the commander")
	}
	select {
	case prompt := <-prompts:
		t.Fatalf("the deadline bought a second round: %.200s", prompt)
	case <-time.After(150 * time.Millisecond):
	}

	// Replacing and clearing are visible at once.
	later := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	deadlineCall(t, s, http.MethodPut, map[string]any{"due_at": later.Format(time.RFC3339)})
	if got, _ = deadlineOf(t, deadlineCall(t, s, http.MethodGet, nil)); !got.DueAt.Equal(later) || got.Note != "" {
		t.Fatalf("replaced deadline = %+v", got)
	}
	deadlineCall(t, s, http.MethodDelete, nil)
	if _, ok := deadlineOf(t, deadlineCall(t, s, http.MethodGet, nil)); ok {
		t.Fatal("a cleared deadline is still reported")
	}
}

// A deadline without an offset would move silently with the server's zone. The
// round prompt shows the current time as RFC3339 with one, so that is the only
// form accepted; a note is one reminder line, not a second note file.
func TestCommanderDeadlineRejectsAmbiguousInput(t *testing.T) {
	s, _, _ := newCommanderServer(t)
	for _, tc := range []struct {
		name, due string
	}{
		{"missing", ""},
		{"no offset", "2026-11-30T18:45:00"},
		{"date only", "2026-11-30"},
	} {
		rec := call(t, s, http.MethodPut, "/api/commander/deadline", map[string]any{"due_at": tc.due})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "RFC3339") {
			t.Fatalf("%s: due_at %q = %d %s, want 400 naming RFC3339", tc.name, tc.due, rec.Code, rec.Body.String())
		}
	}
	rec := call(t, s, http.MethodPut, "/api/commander/deadline", map[string]any{
		"due_at": time.Now().Add(time.Hour).Format(time.RFC3339), "note": strings.Repeat("长", store.CommanderDeadlineNoteLimit+1),
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("an over-long note = %d %s", rec.Code, rec.Body.String())
	}
	if _, ok := s.Store.CommanderDeadline(); ok {
		t.Fatal("a refused request left a deadline behind")
	}
}

// From a session the deadline belongs to the commander round that asks for it:
// an executor has no claim on it, and a commander request without a running
// round has nothing to attribute the write to.
func TestCommanderDeadlineSessionNeedsTheCommanderRound(t *testing.T) {
	s, _, st := newCommanderServer(t)
	due := time.Now().Add(time.Hour).Format(time.RFC3339)

	serve := func(id *collab.Identity) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPut, "/api/commander/deadline", strings.NewReader(`{"due_at":"`+due+`","note":"收口"}`))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(WithAgentSurface(req.Context()))
		if id != nil {
			req = req.WithContext(WithIdentity(req.Context(), *id))
		}
		mux := http.NewServeMux()
		s.Register(mux)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	// A harness session that is not the commander.
	exec := serve(&collab.Identity{ParticipantID: collab.ParticipantID("in_1"), IntentID: "in_1", RunID: "r_exec"})
	if exec.Code != http.StatusForbidden {
		t.Fatalf("an executor set the commander's deadline: %d %s", exec.Code, exec.Body.String())
	}
	// The commander's claim, but no round is running.
	req := httptest.NewRequest(http.MethodPut, "/api/commander/deadline", strings.NewReader(`{"due_at":"`+due+`","note":"收口"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Zrcin-Actor", collab.CommanderID)
	req = req.WithContext(WithAgentSurface(req.Context()))
	mux := http.NewServeMux()
	s.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("a commander without a live round set a deadline: %d %s", rec.Code, rec.Body.String())
	}
	if _, ok := st.CommanderDeadline(); ok {
		t.Fatal("a refused session request left a deadline behind")
	}

	// A live commander round is attributed as the writer.
	run, err := st.AddRun(model.Run{Purpose: "commander"})
	if err != nil {
		t.Fatal(err)
	}
	live := serve(&collab.Identity{ParticipantID: collab.CommanderID, RunID: run.ID})
	if live.Code != http.StatusOK {
		t.Fatalf("live commander round = %d %s", live.Code, live.Body.String())
	}
	got, ok := deadlineOf(t, live)
	if !ok || got.SetByRun != run.ID {
		t.Fatalf("deadline writer = %q, want the round %q", got.SetByRun, run.ID)
	}
}
