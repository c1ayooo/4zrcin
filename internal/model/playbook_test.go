package model

import (
	"strings"
	"testing"
)

// One predicate answers "may this playbook be called confirmed". These tests pin
// the ways its sources can fail and the one way they can pass; every reader
// (prompt, recall, KB list, board, detail endpoint) derives its label from it.
// A source carries no review status since 4.1: existence, the bound claim
// version, kind, evidence and withdrawal are the whole rule.

func confirmedPlaybook(sources ...string) Playbook {
	return Playbook{Title: "tactic", Status: PlaybookConfirmed, FromFactIDs: sources}
}

// boundPlaybook is the new-write shape: the confirmation records the claim
// version it accepted from each cited source.
func boundPlaybook(facts map[string]Fact, sources ...string) Playbook {
	p := confirmedPlaybook(sources...)
	p.FromFactClaims = map[string]uint64{}
	for _, id := range sources {
		if f, ok := facts[id]; ok {
			p.FromFactClaims[id] = f.ClaimVersion
		}
	}
	return p
}

func sourceFact(id string, evidence bool) Fact {
	f := Fact{ID: id, Kind: "vuln", Title: id, ClaimVersion: 1}
	if evidence {
		f.EvidenceIDs = []string{"ev_" + id}
	}
	return f
}

func withdrawnSource(id string, evidence bool) Fact {
	f := sourceFact(id, evidence)
	at := f.CreatedAt
	f.RetractedAt = &at
	f.RetractedBy = "operator"
	f.RetractionReason = "not a real observation"
	return f
}

// A source that is not in the ledger cannot support anything: the row must not
// be labelled confirmed just because the writer cited an id-shaped string.
func TestSourceProblemNamesAMissingSourceFact(t *testing.T) {
	facts := FactIndex([]Fact{sourceFact("f_present", true)})
	p := boundPlaybook(facts, "f_present", "f_gone")
	problem := p.SourceProblem(facts)
	if problem == "" || !strings.Contains(problem, "f_gone") {
		t.Fatalf("missing source not named: %q", problem)
	}
	if p.Confirmed(facts) {
		t.Fatal("a playbook with a missing source was reported confirmed")
	}
}

// A withdrawn source fails; the reason says so. Withdrawal is the only state a
// fact carries, so this is the whole "unusable source" branch.
func TestSourceProblemRejectsWithdrawnSource(t *testing.T) {
	facts := FactIndex([]Fact{withdrawnSource("f_1", true)})
	p := boundPlaybook(facts, "f_1")
	problem := p.SourceProblem(facts)
	if problem == "" || !strings.Contains(problem, "f_1") || !strings.Contains(problem, "撤回") {
		t.Fatalf("withdrawn source passed with evidence: %q", problem)
	}
	if p.Confirmed(facts) {
		t.Fatal("a withdrawn source still confirmed the playbook")
	}
}

// The confirmation binds to the assertion version it accepted. A source that
// was corrected afterwards no longer backs the stored label, and a confirmation
// that recorded no version is unknown, not assumed current.
func TestSourceProblemChecksTheBoundClaimVersion(t *testing.T) {
	moved := sourceFact("f_moved", true)
	moved.ClaimVersion = 2
	facts := FactIndex([]Fact{moved})
	p := Playbook{Title: "tactic", Status: PlaybookConfirmed, FromFactIDs: []string{"f_moved"}, FromFactClaims: map[string]uint64{"f_moved": 1}}
	if problem := p.SourceProblem(facts); problem == "" || !strings.Contains(problem, "v2") {
		t.Fatalf("moved source version not named: %q", problem)
	}
	unbound := confirmedPlaybook("f_moved")
	if problem := unbound.SourceProblem(facts); problem == "" || !strings.Contains(problem, "版本未知") {
		t.Fatalf("missing binding not named: %q", problem)
	}
	if unbound.Confirmed(facts) || p.Confirmed(facts) {
		t.Fatal("an unbound or stale confirmation was reported confirmed")
	}
}

// The confirmation survives a corrected-but-current source: the test above
// would otherwise be satisfied by never confirming anything.
func TestSourceProblemAcceptsTheBoundCurrentVersion(t *testing.T) {
	facts := FactIndex([]Fact{sourceFact("f_1", true)})
	p := boundPlaybook(facts, "f_1")
	if problem := p.SourceProblem(facts); problem != "" {
		t.Fatalf("current bound source rejected: %q", problem)
	}
	if !p.Confirmed(facts) {
		t.Fatal("a qualified source was not confirmed")
	}
}

// T6: A playbook whose source exists, matches its bound claim version, carries
// evidence, and is not withdrawn is confirmed; withdrawing the source
// immediately downgrades Confirmed() to false without rewriting the row.
func TestPlaybookConfirmedAllowsPlainSourceAndDowngradesOnWithdraw(t *testing.T) {
	facts := FactIndex([]Fact{sourceFact("f_1", true)})
	p := boundPlaybook(facts, "f_1")
	if problem := p.SourceProblem(facts); problem != "" {
		t.Fatalf("plain source with evidence rejected: %q", problem)
	}
	if !p.Confirmed(facts) {
		t.Fatal("plain source with evidence was not confirmed")
	}
	withdrawn := FactIndex([]Fact{withdrawnSource("f_1", true)})
	if p.Confirmed(withdrawn) {
		t.Fatal("withdrawn source still confirmed the playbook")
	}
	note := sourceFact("f_note", true)
	note.Kind = "note"
	noteFacts := FactIndex([]Fact{note})
	pNote := boundPlaybook(noteFacts, "f_note")
	if problem := pNote.SourceProblem(noteFacts); problem == "" || !strings.Contains(problem, "线索") {
		t.Fatalf("note source with evidence did not report clue refusal: %q", problem)
	}
	if pNote.Confirmed(noteFacts) {
		t.Fatal("note source with evidence confirmed the playbook")
	}
}

// A claim without bytes is still not proof of the tactic: the writer only
// asserted it.
func TestSourceProblemRequiresEvidence(t *testing.T) {
	facts := FactIndex([]Fact{sourceFact("f_1", false)})
	p := boundPlaybook(facts, "f_1")
	problem := p.SourceProblem(facts)
	if problem == "" || !strings.Contains(problem, "证据") {
		t.Fatalf("evidence-free source passed: %q", problem)
	}
	if p.Confirmed(facts) {
		t.Fatal("a source without evidence confirmed the playbook")
	}
}

// One bad source is enough to downgrade the whole row: confirmation is not
// partial, and the first bad source in the declared order is the reason.
func TestOneBadSourceDowngradesTheWholePlaybook(t *testing.T) {
	facts := FactIndex([]Fact{
		sourceFact("f_good", true),
		withdrawnSource("f_bad", true),
	})
	p := boundPlaybook(facts, "f_good", "f_bad")
	if problem := p.SourceProblem(facts); problem == "" {
		t.Fatal("a partial source set was accepted")
	}
	if p.Confirmed(facts) {
		t.Fatal("partial confirmation was reported as confirmed")
	}
}

func TestConfirmedAcceptsOnlyQualifiedSources(t *testing.T) {
	facts := FactIndex([]Fact{
		sourceFact("f_1", true),
		sourceFact("f_2", true),
	})
	p := boundPlaybook(facts, "f_1", "f_2")
	if problem := p.SourceProblem(facts); problem != "" {
		t.Fatalf("qualified sources were rejected: %q", problem)
	}
	if !p.Confirmed(facts) {
		t.Fatal("a fully qualified playbook was not confirmed")
	}
	// The writer's declared status is part of the answer: a commander nomination
	// never becomes confirmed just because its sources are good.
	candidate := p
	candidate.Status = PlaybookCandidate
	if candidate.Confirmed(facts) {
		t.Fatal("a candidate became confirmed from its sources alone")
	}
}

// WithSourceState annotates a copy: a confirmation that no longer rests on the
// current claims is visible as SourceChanged, while the stored declaration is
// left untouched.
func TestWithSourceStateMarksAStaleConfirmation(t *testing.T) {
	moved := sourceFact("f_1", true)
	moved.ClaimVersion = 2
	p := Playbook{Title: "tactic", Status: PlaybookConfirmed, FromFactIDs: []string{"f_1"}, FromFactClaims: map[string]uint64{"f_1": 1}}
	annotated := p.WithSourceState(FactIndex([]Fact{moved}))
	if !annotated.SourceChanged || annotated.SourceChange == "" {
		t.Fatalf("stale confirmation not marked: %+v", annotated)
	}
	if p.SourceChanged || p.SourceChange != "" {
		t.Fatal("WithSourceState wrote back into the stored row")
	}
	current := p
	current.FromFactClaims = map[string]uint64{"f_1": 2}
	if annotated := current.WithSourceState(FactIndex([]Fact{moved})); annotated.SourceChanged {
		t.Fatalf("current confirmation marked stale: %+v", annotated)
	}
}

// The executor records a tactic it just discovered; without a provenance the
// label must stay a candidate. Zero sources is the same answer: the row is kept
// and recalled, but never labelled confirmed.
func TestZeroSourcePlaybookIsNeverConfirmed(t *testing.T) {
	facts := FactIndex(nil)
	p := confirmedPlaybook()
	if p.Confirmed(facts) {
		t.Fatal("a playbook without any source was confirmed")
	}
	if problem := p.SourceProblem(facts); problem != "" {
		t.Fatalf("no sources is not a per-source problem: %q", problem)
	}
}
