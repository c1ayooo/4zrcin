package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// The write-up profile is part of the claim fingerprint and rides last in the
// hashed record, omitted when nil: a row without one hashes exactly as it did
// before profiles existed, so no stored review is unverified by the upgrade,
// and a row with one hashes differently from the same claim without it.
func TestClaimHashCarriesTheWriteUpProfileLast(t *testing.T) {
	observed := time.Date(2026, 12, 14, 4, 0, 0, 0, time.UTC)
	base := model.Fact{
		Kind: "vuln", EntityRef: "host:x", Summary: "s", Doc: "d", DeclaredConfidence: "observed",
		Proof: "dynamic", Tags: []string{"b", "a"}, EvidenceIDs: []string{"e1"}, ObservedAt: &observed,
	}
	tags, evidence := []string{"a", "b"}, []string{"e1"}
	// The record as it was hashed before the field existed.
	raw, _ := json.Marshal(struct {
		Kind, Entity, Summary, Doc, Confidence, Proof, Context string
		Tags, Evidence                                         []string
		Refs                                                   []model.Ref
		ObservedAt                                             any
		Scope                                                  *model.FactScope `json:"applies_to,omitempty"`
		ClaimForm                                              string           `json:"claim_form,omitempty"`
	}{base.Kind, base.EntityRef, base.Summary, base.Doc, base.DeclaredConfidence, base.Proof, base.ExecutionContextRef, tags, evidence, nil, base.ObservedAt, nil, ""})
	sum := sha256.Sum256(raw)
	if got := claimHash(base); got != hex.EncodeToString(sum[:]) {
		t.Fatalf("a row without a write-up must keep its pre-profile hash: %s != %s", got, hex.EncodeToString(sum[:]))
	}

	with := base
	with.Profile = &model.VulnDetails{VulnType: "越权", Steps: []model.VulnStep{{Title: "一步"}}}
	if claimHash(with) == claimHash(base) {
		t.Fatal("a write-up did not change the claim hash")
	}
	edited := with
	edited.Profile = &model.VulnDetails{VulnType: "越权", Steps: []model.VulnStep{{Title: "一步"}, {Title: "两步"}}}
	if claimHash(edited) == claimHash(with) {
		t.Fatal("a changed step did not change the claim hash")
	}
	note := with
	note.SeverityNote, note.Severity = "一句定级依据", model.SeverityHigh
	if claimHash(note) != claimHash(with) {
		t.Fatal("the grade and its rationale must stay out of the claim hash")
	}
}

// A row updated with a changed write-up starts a new claim version, which is
// what stops an old review from covering content it never judged.
func TestUpdateFactWithAChangedWriteUpStartsANewClaimVersion(t *testing.T) {
	s := open(t)
	f, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "越权", Summary: "s", EvidenceIDs: []string{proof(t, s, "in_1")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", ClaimVersion: f.ClaimVersion, ClaimHash: f.ClaimHash}); err != nil {
		t.Fatal(err)
	}
	updated, err := s.UpdateFact(f.ID, func(x *model.Fact) {
		x.Profile = &model.VulnDetails{Steps: []model.VulnStep{{Title: "一步"}}}
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.ClaimVersion != 2 || updated.ClaimHash == f.ClaimHash {
		t.Fatalf("a changed write-up kept the reviewed claim: v%d %s", updated.ClaimVersion, updated.ClaimHash)
	}
	note, err := s.UpdateFact(f.ID, func(x *model.Fact) { x.SeverityNote = "一句定级依据" })
	if err != nil {
		t.Fatal(err)
	}
	if note.ClaimVersion != 2 || note.ClaimHash != updated.ClaimHash {
		t.Fatalf("the rationale changed the claim: v%d %s", note.ClaimVersion, note.ClaimHash)
	}
}
