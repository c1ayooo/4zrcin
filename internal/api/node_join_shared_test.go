package api

import (
	"bytes"
	"encoding/json"
	"testing"
)

// The join answer is the operator's setup copy: a node that will be declared
// without a shared case directory must get --evidence (without it, nothing the
// executor writes would ever reach the control plane), and the shared answer
// must not carry the flag.
func TestNodeJoinSeparateCaseCarriesEvidenceFlag(t *testing.T) {
	s, _ := newBindingServer(t)
	join := func(url string) []string {
		rec := call(t, s, "GET", url, nil)
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", url, rec.Code, rec.Body.String())
		}
		var body struct {
			Args []string `json:"args"`
			Note string   `json:"note"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%s: %v", url, err)
		}
		return append([]string(nil), body.Args...)
	}
	shared := join("/api/nodes/join")
	for _, arg := range shared {
		if arg == "--evidence" {
			t.Fatalf("the shared-case join carries --evidence: %v", shared)
		}
	}
	separate := join("/api/nodes/join?shared=false")
	hasEvidence := false
	for _, arg := range separate {
		if arg == "--evidence" {
			hasEvidence = true
		}
	}
	if !hasEvidence {
		t.Fatalf("the separate-case join is missing --evidence: %v", separate)
	}
	var note struct {
		Note string `json:"note"`
	}
	rec := call(t, s, "GET", "/api/nodes/join?shared=false", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &note); err != nil {
		t.Fatalf("join note: %v", err)
	}
	// The note states the operator-visible truth: evidence return covers shell
	// writes today (the upstream write/edit relay defect), and the node id must
	// be hex.
	for _, fact := range []string{"--evidence", "shell", "write/edit", "十六进制"} {
		if !bytes.Contains([]byte(note.Note), []byte(fact)) {
			t.Fatalf("the separate-case note must mention %q: %q", fact, note.Note)
		}
	}
}
