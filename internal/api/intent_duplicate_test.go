package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// Parallel executors register their own next steps, so the same direction can
// be queued twice. Registration answers with a visible conflict instead of
// writing a second row; only the commander or operator decides what to merge.
func TestDuplicateDirectionIsRefusedOnRegistration(t *testing.T) {
	s, _ := admissionServer(t)
	producer, err := s.Store.CreateIntent(model.Intent{Title: "producer"})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := s.Store.AddFact(model.Fact{IntentID: producer.ID, Kind: "host", Title: "premise"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.Store.AddFact(model.Fact{IntentID: producer.ID, Kind: "service", Title: "other premise"})
	if err != nil {
		t.Fatal(err)
	}

	first := call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title": "Check Login", "from_fact_ids": []string{fact.ID},
	})
	if first.Code != http.StatusCreated {
		t.Fatalf("first registration = %d %s", first.Code, first.Body.String())
	}
	var created model.Intent
	if err := json.Unmarshal(first.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}

	// Case and spacing are display: the same direction under a different
	// spelling is still the same direction.
	again := call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title": "  check   LOGIN ", "from_fact_ids": []string{fact.ID},
	})
	if again.Code != http.StatusConflict || refusalCode(t, again) != "duplicate_direction" {
		t.Fatalf("duplicate registration = %d %s", again.Code, again.Body.String())
	}
	var refusal struct {
		Existing string `json:"existing"`
	}
	if err := json.Unmarshal(again.Body.Bytes(), &refusal); err != nil {
		t.Fatal(err)
	}
	if refusal.Existing != created.ID {
		t.Fatalf("existing = %q, want %q", refusal.Existing, created.ID)
	}

	// A different premise is a different direction, even with the same title.
	if rec := call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title": "Check Login", "from_fact_ids": []string{other.ID},
	}); rec.Code != http.StatusCreated {
		t.Fatalf("different premise = %d %s", rec.Code, rec.Body.String())
	}

	// Same title and premise but a different declared entity is a different
	// first touch: the interest set is part of the direction's identity.
	if rec := call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title": "Check Login", "from_fact_ids": []string{fact.ID},
		"interest_entity_refs": []string{"host:10.0.0.9"},
	}); rec.Code != http.StatusCreated {
		t.Fatalf("different interest = %d %s", rec.Code, rec.Body.String())
	}

	// A stopped direction is history, not a duplicate: the commander decides
	// whether it is retried by registering it again.
	if _, err := s.Store.UpdateIntent(created.ID, func(i *model.Intent) { i.StoppedReason = "运行失败：fixture" }); err != nil {
		t.Fatal(err)
	}
	if rec := call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title": "Check Login", "from_fact_ids": []string{fact.ID},
	}); rec.Code != http.StatusCreated {
		t.Fatalf("re-register after stop = %d %s", rec.Code, rec.Body.String())
	}
}
