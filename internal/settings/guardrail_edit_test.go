package settings

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestSaveGuardrailCanSwitchFailureHandlingToReview(t *testing.T) {
	// Failure mode: on_error was readable in the settings summary but had no
	// write path, so “转人工复核” looked like a switch that had disappeared.
	// Boundary: this is the judge-failure path, never an intent-admission gate.
	const body = `extensions:
  guardrail:
    provider: llm
    on_error: allow
    llm:
      base_url: http://judge.test/v1
      model: judge
      api_key: judge-key
`
	s := guardrailStore(t, body)
	changed, err := s.SaveGuardrail(GuardrailInput{Provider: "llm", OnError: "review"}, nil)
	if !changed || err != nil {
		t.Fatalf("switch to review: changed=%v err=%v", changed, err)
	}
	saved, err := os.ReadFile(s.harness)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(saved), "on_error: review") || strings.Contains(string(saved), "on_error: allow") {
		t.Fatalf("saved policy did not switch: %s", saved)
	}

	invalid := guardrailStore(t, body)
	before, err := os.ReadFile(invalid.harness)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := invalid.SaveGuardrail(GuardrailInput{Provider: "llm", OnError: "ignore"}, nil); !errors.Is(err, ErrGuardrailConfig) {
		t.Fatalf("invalid on_error = %v, want ErrGuardrailConfig", err)
	}
	after, err := os.ReadFile(invalid.harness)
	if err != nil || string(before) != string(after) {
		t.Fatalf("rejected save changed the file: %v", err)
	}
}

func TestSaveGuardrailValidatesCandidateBeforeWrite(t *testing.T) {
	// A rejected scan candidate used to be discoverable only at startup.
	// The editor must leave the saved file intact on rejection.
	s := guardrailStore(t, "jev:\n  api_key: fixture-jev-secret\n")
	before, err := os.ReadFile(s.harness)
	if err != nil {
		t.Fatal(err)
	}
	called := false
	changed, err := s.SaveGuardrail(GuardrailInput{Provider: "jev"}, func(candidate []byte) error {
		called = true
		if !strings.Contains(string(candidate), "provider: jev") || !strings.Contains(string(candidate), "fixture-jev-secret") {
			t.Fatal("offline validator did not get the candidate and preserved credential")
		}
		return errors.New("fixture rejection")
	})
	if !called || changed || !errors.Is(err, ErrGuardrailConfig) {
		t.Fatalf("save after rejection: changed=%v err=%v", changed, err)
	}
	after, err := os.ReadFile(s.harness)
	if err != nil || string(before) != string(after) {
		t.Fatalf("rejected save changed the file: %v", err)
	}
}
