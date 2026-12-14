package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// A registered original without a digest is a gap in the record, not an
// admission verdict. The dispatch freeze records it as a gap and still
// dispatches (internal/store/input_digest_test.go), so readiness reports it as
// Integrity=missing with a reason naming the original — a status view, never a
// refusal.
func TestReadinessTreatsRegisteredEvidenceWithoutDigestAsMissing(t *testing.T) {
	s, p, _, _ := proofPolicyFixture(t)
	legacy, err := p.Store.AddEvidence(model.Evidence{URI: "legacy/proof.html"})
	if err != nil {
		t.Fatal(err)
	}
	if legacy.Digest != "" {
		t.Fatalf("fixture: digest = %q, want an empty legacy row", legacy.Digest)
	}
	fact, err := p.Store.AddFact(model.Fact{Kind: "vuln", Title: "越权", EvidenceIDs: []string{legacy.ID}})
	if err != nil {
		t.Fatal(err)
	}
	in, err := p.Store.CreateIntent(model.Intent{Title: "顺着越权打下去", FromFactIDs: []string{fact.ID}})
	if err != nil {
		t.Fatal(err)
	}
	got := s.readiness(p.Store.Snapshot(), in, false)
	if len(got.Premises) != 1 {
		t.Fatalf("premises = %d, want 1", len(got.Premises))
	}
	row := got.Premises[0]
	if row.Integrity != "missing" || !strings.Contains(row.Reason, legacy.ID) {
		t.Fatalf("premise = %+v, want integrity=missing and a reason naming the original", row)
	}
}

// Same rule for the other half of the branch: the id is registered on the fact
// but the evidence row is not in the ledger. The status view shows the gap the
// same way (Integrity=missing), because dispatch only records it
// (internal/store/input.go).
func TestReadinessTreatsEvidenceMissingFromLedgerAsHint(t *testing.T) {
	s, p, _, _ := proofPolicyFixture(t)
	fact, err := p.Store.AddFact(model.Fact{Kind: "vuln", Title: "越权", EvidenceIDs: []string{"e_gone"}})
	if err != nil {
		t.Fatal(err)
	}
	in, err := p.Store.CreateIntent(model.Intent{Title: "顺着越权打下去", FromFactIDs: []string{fact.ID}})
	if err != nil {
		t.Fatal(err)
	}
	got := s.readiness(p.Store.Snapshot(), in, false)
	if len(got.Premises) != 1 {
		t.Fatalf("premises = %d, want 1", len(got.Premises))
	}
	row := got.Premises[0]
	if row.Integrity != "missing" || !strings.Contains(row.Reason, "e_gone") {
		t.Fatalf("premise = %+v, want integrity=missing and a reason naming the original", row)
	}
}

// Readiness is a status view: the JSON carries no usable/ready/policy verdict,
// only each mounted fact's state, assertion version, and integrity. A fact id
// the ledger does not have is reported as status=missing.
func TestReadinessJSONIsAStatusView(t *testing.T) {
	s, p, _, _ := proofPolicyFixture(t)
	fact, err := p.Store.AddFact(model.Fact{Kind: "vuln", Title: "越权"})
	if err != nil {
		t.Fatal(err)
	}
	in, err := p.Store.CreateIntent(model.Intent{Title: "顺着越权打下去", FromFactIDs: []string{fact.ID, "f_absent"}})
	if err != nil {
		t.Fatal(err)
	}
	rec := call(t, s, http.MethodGet, "/api/intents/"+in.ID+"/readiness", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("readiness = %d %s", rec.Code, rec.Body.String())
	}
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, banned := range []string{"usable", "ready", "policy"} {
		if _, ok := raw[banned]; ok {
			t.Fatalf("readiness JSON still carries %q: %v", banned, raw)
		}
	}
	premises, _ := raw["premises"].([]any)
	if len(premises) != 2 {
		t.Fatalf("premises = %v, want one row per mounted fact", raw["premises"])
	}
	for _, item := range premises {
		row, _ := item.(map[string]any)
		for _, key := range []string{"id", "status", "integrity"} {
			if _, ok := row[key]; !ok {
				t.Fatalf("premise row missing %q: %v", key, row)
			}
		}
		if state, _ := row["status"].(string); state != "missing" {
			if _, ok := row["claim_version"]; !ok {
				t.Fatalf("premise row missing claim_version: %v", row)
			}
		}
		if _, ok := row["usable"]; ok {
			t.Fatalf("premise row still carries usable: %v", row)
		}
	}
	states := map[string]string{}
	for _, item := range premises {
		row, _ := item.(map[string]any)
		id, _ := row["id"].(string)
		state, _ := row["status"].(string)
		states[id] = state
	}
	if states[fact.ID] != premiseRecorded {
		t.Fatalf("mounted fact status = %q, want recorded", states[fact.ID])
	}
	if states["f_absent"] != "missing" {
		t.Fatalf("absent fact status = %q, want missing", states["f_absent"])
	}
}
