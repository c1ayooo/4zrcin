package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chainreactors/cyber/aop/payloads"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/project"
)

func honeypotFixture(t *testing.T) (*Server, *project.Project, string, *payloads.HoneypotVerdict) {
	t.Helper()
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "蜜罐测试", Status: model.StatusPending})
	if err != nil {
		t.Fatal(err)
	}
	run, err := p.Store.AddRun(model.Run{IntentID: in.ID, Node: "local", Purpose: ""})
	if err != nil {
		t.Fatal(err)
	}
	verdict := &payloads.HoneypotVerdict{
		Target: "10.0.0.5:2222", Tool: "gogo", Score: 0.95,
		Hits: []payloads.HoneypotHit{{
			ID: "cowrie_default_ssh_banner", Name: "Cowrie", Confidence: 0.95,
			Matches: []payloads.HoneypotMatch{{Field: "port", Pattern: "2222", Value: "2222"}},
		}},
	}
	return s, p, run.ID, verdict
}

// One note per target×signature, refreshed: the same signature scored again by
// another request or another run updates the one note instead of appending a
// row per exchange. No sidecar, no note.
func TestHoneypotHitLandsOneNotePerTargetAndSignature(t *testing.T) {
	s, p, runID, verdict := honeypotFixture(t)

	s.noteHoneypotHit(runID, verdict)
	s.noteHoneypotHit(runID, verdict) // the same signature seen again (another request)
	notes := honeypotNotes(p)
	if len(notes) != 1 {
		t.Fatalf("notes = %d, want exactly one for the single hit", len(notes))
	}
	note := notes[0]
	if note.Title != "蜜罐命中：10.0.0.5:2222（Cowrie）" || note.Kind != "note" || note.EntityRef != "10.0.0.5:2222" {
		t.Fatalf("note = %+v", note)
	}
	if note.Origin != model.OriginDerived || !containsTag(note.Tags, "honeypot") {
		t.Fatalf("note provenance = %+v tags=%v", note.Origin, note.Tags)
	}
	if !containsAll(note.Summary, "Cowrie", "0.95") || !containsAll(note.Doc, "10.0.0.5:2222", "port", "2222") {
		t.Fatalf("note content = %q / %q", note.Summary, note.Doc)
	}

	// A second signature on the same target is its own note: a sidecar only
	// carries the signatures that matched on that exchange.
	second := &payloads.HoneypotVerdict{
		Target: "10.0.0.5:2222", Tool: "http", Score: 0.6,
		Hits: []payloads.HoneypotHit{{ID: "dione_ssh", Name: "Dione", Confidence: 0.6}},
	}
	s.noteHoneypotHit(runID, second)
	notes = honeypotNotes(p)
	if len(notes) != 2 {
		t.Fatalf("notes = %d, want one per signature", len(notes))
	}
	// A different target is a different note.
	other := *second
	other.Target = "10.0.0.9:8080"
	s.noteHoneypotHit(runID, &other)
	if len(honeypotNotes(p)) != 3 {
		t.Fatalf("the other target did not get its own note")
	}
}

// Without a sidecar nothing lands: the miss publishes nothing, on the ledger
// as anywhere else.
func TestHoneypotMissLandsNothing(t *testing.T) {
	s, p, runID, verdict := honeypotFixture(t)
	s.noteHoneypotHit(runID, nil)
	s.noteHoneypotHit("run-that-does-not-exist", verdict)
	if notes := honeypotNotes(p); len(notes) != 0 {
		t.Fatalf("notes = %+v, want none", notes)
	}
}

// The assets endpoint joins the badge on the note's structured fields: a
// service fact on the scored host:port carries the note, a host on another
// address does not.
func TestAssetsCarryTheHoneypotBadge(t *testing.T) {
	s, p, runID, verdict := honeypotFixture(t)
	if _, err := p.Store.AddFact(model.Fact{IntentID: "in_other", Kind: "service", Title: "10.0.0.5:2222", Summary: "ssh"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.AddFact(model.Fact{IntentID: "in_other", Kind: "host", Title: "10.0.0.9"}); err != nil {
		t.Fatal(err)
	}
	s.noteHoneypotHit(runID, verdict)

	w := call(t, s, "GET", "/api/assets", nil)
	var body struct {
		Hosts []struct {
			Host     string `json:"host"`
			Honeypot *struct {
				Target string `json:"target"`
			} `json:"honeypot"`
			Ports []struct {
				Port     string `json:"port"`
				Honeypot *struct {
					Target string `json:"target"`
				} `json:"honeypot"`
			} `json:"ports"`
		} `json:"hosts"`
	}
	dec := json.NewDecoder(w.Body)
	if err := dec.Decode(&body); err != nil {
		t.Fatal(err)
	}
	byHost := map[string]int{}
	for i, h := range body.Hosts {
		byHost[h.Host] = i
	}
	idx, ok := byHost["10.0.0.5"]
	if !ok {
		t.Fatalf("scored host missing from assets: %+v", body.Hosts)
	}
	if body.Hosts[idx].Honeypot == nil || body.Hosts[idx].Honeypot.Target != "10.0.0.5:2222" {
		t.Fatalf("host badge = %+v", body.Hosts[idx].Honeypot)
	}
	var portBadge bool
	for _, port := range body.Hosts[idx].Ports {
		if port.Port == "2222" && port.Honeypot != nil && port.Honeypot.Target == "10.0.0.5:2222" {
			portBadge = true
		}
	}
	if !portBadge {
		t.Fatalf("the scored port carries no badge: %+v", body.Hosts[idx].Ports)
	}
	if idx9, ok := byHost["10.0.0.9"]; ok && body.Hosts[idx9].Honeypot != nil {
		t.Fatalf("an unscored host grew a badge: %+v", body.Hosts[idx9].Honeypot)
	}
}

func honeypotNotes(p *project.Project) []model.Fact {
	var out []model.Fact
	for _, f := range p.Store.ListFacts("", 0) {
		if f.Kind == "note" {
			out = append(out, f)
		}
	}
	return out
}

func containsTag(tags []string, want string) bool {
	for _, tag := range tags {
		if tag == want {
			return true
		}
	}
	return false
}

func containsAll(s string, wants ...string) bool {
	for _, want := range wants {
		if !strings.Contains(s, want) {
			return false
		}
	}
	return true
}
