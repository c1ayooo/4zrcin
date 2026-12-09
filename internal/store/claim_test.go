package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// A review proves one assertion version: the record binds to the version the
// reviewer judged. Display-only edits (title) keep it, claim edits
// (summary/doc/evidence) start a new version, and a verdict carrying the old
// version is refused instead of silently blessing the new content. Appending a
// record never rewrites the fact itself — this is the 4.1 contract the old
// status-transition tests asserted differently.
func TestReviewBindsToTheProvenClaimVersion(t *testing.T) {
	s := open(t)
	f, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "越权", Summary: "可读 /admin", EvidenceIDs: []string{proof(t, s, "in_1")}})
	if err != nil {
		t.Fatal(err)
	}
	if f.ClaimVersion != 1 || f.ClaimHash == "" {
		t.Fatalf("new claim identity = v%d %q", f.ClaimVersion, f.ClaimHash)
	}
	pass, err := s.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", ClaimVersion: f.ClaimVersion, ClaimHash: f.ClaimHash})
	if err != nil {
		t.Fatal(err)
	}
	if pass.ClaimVersion != 1 || pass.ClaimHash != f.ClaimHash {
		t.Fatalf("review did not record the proven version: %+v", pass)
	}
	if got, _ := s.FactByID(f.ID); got.ClaimVersion != f.ClaimVersion || got.ClaimHash != f.ClaimHash || got.Withdrawn() {
		t.Fatalf("appending a pass rewrote the fact: %+v", got)
	}

	// The title is a display label: renaming a reviewed claim does not re-open it.
	if _, err := s.UpdateFact(f.ID, func(x *model.Fact) { x.Title = "越权（改名）" }); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.FactByID(f.ID); got.ClaimVersion != 1 {
		t.Fatalf("display edit reopened the claim: v%d", got.ClaimVersion)
	}
	if reviews := s.Reviews(f.ID); len(reviews) != 1 || reviews[0].ClaimVersion != 1 {
		t.Fatalf("display edit touched the record: %+v", reviews)
	}

	// Adding evidence changes what the claim rests on: new version.
	// (Admitted before the update: the store lock is held inside the callback.)
	second := proof(t, s, "in_1")
	changed, err := s.UpdateFact(f.ID, func(x *model.Fact) {
		x.EvidenceIDs = append(x.EvidenceIDs, second)
	})
	if err != nil {
		t.Fatal(err)
	}
	if changed.ClaimVersion != 2 {
		t.Fatalf("claim edit = v%d, want v2", changed.ClaimVersion)
	}
	// The stale verdict (v1) must not be recorded against v2.
	if _, err := s.ReviewFact(pass); !errors.Is(err, ErrReviewConflict) {
		t.Fatalf("stale verdict error = %v, want ErrReviewConflict", err)
	}
	if got, _ := s.FactByID(f.ID); got.ClaimVersion != 2 || len(s.Reviews(f.ID)) != 1 {
		t.Fatalf("stale verdict changed the row or was recorded: v%d reviews=%d", got.ClaimVersion, len(s.Reviews(f.ID)))
	}

	// A verdict for the current version is accepted.
	if _, err := s.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", ClaimVersion: 2}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.FactByID(f.ID); got.ClaimVersion != 2 {
		t.Fatalf("current verdict changed the claim: v%d", got.ClaimVersion)
	}

	// A zero version is the synchronous human verdict: it binds to the row under
	// the store lock, so it can never disagree with today's content.
	human, err := s.ReviewFact(model.Review{FactID: f.ID, Verdict: "reject", Notes: "人工判定"})
	if err != nil {
		t.Fatal(err)
	}
	if human.ClaimVersion != 2 || human.ClaimHash != changed.ClaimHash {
		t.Fatalf("human verdict bound to the wrong version: %+v", human)
	}
	// reject is a record too: the fact keeps its claim and stays active.
	if got, _ := s.FactByID(f.ID); got.ClaimVersion != 2 || got.Withdrawn() {
		t.Fatalf("human verdict rewrote the fact: %+v", got)
	}
}

// The claim fingerprint is the proof subject, not the row. Verdicts do not exist
// as row state any more; withdrawal bookkeeping, origin, provenance and the
// display title are excluded from the hash, while the assertion text, evidence,
// declared base and recorded context are not.
func TestClaimHashCoversTheAssertionNotTheBookkeeping(t *testing.T) {
	base := model.Fact{Kind: "vuln", Title: "t", Summary: "s", Doc: "d", DeclaredConfidence: "observed", EntityRef: "host:10.0.0.5"}
	h := claimHash(base)
	bookkeeping := base
	bookkeeping.Origin, bookkeeping.SourceRunID = model.OriginDeclared, "r_1"
	bookkeeping.DeclarationRef, bookkeeping.DeclarationID, bookkeeping.ID = ".zrcin/facts.jsonl#bytes=1-2", "obs", "f_1"
	bookkeeping.Title = "another display label"
	bookkeeping.Severity = model.SeverityHigh
	at := base.CreatedAt
	bookkeeping.RetractedAt, bookkeeping.RetractedBy = &at, "operator"
	bookkeeping.RetractionReason, bookkeeping.RetractedClaimVersion = "withdrawn later", 1
	if claimHash(bookkeeping) != h {
		t.Fatal("bookkeeping fields changed the claim fingerprint")
	}
	for _, edit := range []func(*model.Fact){
		func(f *model.Fact) { f.Summary = "s2" },
		func(f *model.Fact) { f.Doc = "d2" },
		func(f *model.Fact) { f.Kind = "cred" },
		func(f *model.Fact) { f.EvidenceIDs = []string{"e_1"} },
		func(f *model.Fact) { f.Tags = []string{"t1"} },
		func(f *model.Fact) { f.EntityRef = "host:10.0.0.6" },
		func(f *model.Fact) { f.ExecutionContextRef = "browser:ac_1" },
		func(f *model.Fact) { f.DeclaredConfidence = "inferred" },
	} {
		edited := base
		edit(&edited)
		if claimHash(edited) == h {
			t.Fatalf("assertion edit did not change the claim fingerprint: %+v", edited)
		}
	}
}

// legacyClaimHash is the fingerprint implementation before Fact.Profile existed
// (schema 20 and earlier). It is inlined here, field for field, so the test
// pins the byte contract directly: appending a tail-omitted field to
// claimHash must not move a single hash the ledger has already stored, or
// every existing review would silently stop matching its row.
func legacyClaimHash(f model.Fact) string {
	tags, evidence, refs := slices.Clone(f.Tags), slices.Clone(f.EvidenceIDs), slices.Clone(f.Refs)
	slices.Sort(tags)
	slices.Sort(evidence)
	slices.SortFunc(refs, func(a, b model.Ref) int {
		if a.Scheme != b.Scheme {
			return strings.Compare(a.Scheme, b.Scheme)
		}
		return strings.Compare(a.Locator, b.Locator)
	})
	raw, _ := json.Marshal(struct {
		Kind, Entity, Summary, Doc, Confidence, Proof, Context string
		Tags, Evidence                                         []string
		Refs                                                   []model.Ref
		ObservedAt                                             any
	}{f.Kind, f.EntityRef, f.Summary, f.Doc, f.DeclaredConfidence, f.Proof, f.ExecutionContextRef, tags, evidence, refs, f.ObservedAt})
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}

// A fact built from the old field set must hash identically under the old and
// the new implementation: Profile rides behind an omitempty tail field, so a
// nil profile serializes to exactly the bytes schema 20 wrote.
func TestClaimHashSurvivesProfileTailAppend(t *testing.T) {
	base := model.Fact{
		Kind: "vuln", EntityRef: "host:10.0.0.5", Title: "越权读订单",
		Summary: "普通用户可读全部订单", Doc: "根因：对象级鉴权缺失",
		DeclaredConfidence: "observed", Severity: model.SeverityHigh,
		Tags:        []string{"technique:idor"},
		EvidenceIDs: []string{"ev_2", "ev_1"},
		Refs:        []model.Ref{{Scheme: model.RefURL, Locator: "https://t/api"}},
	}
	if claimHash(base) != legacyClaimHash(base) {
		t.Fatal("a fact without a profile hashes differently under the old and the new implementation")
	}
	// The same holds when the profile is set: the field participates (it is an
	// assertion change), but SeverityNote must not — it rides with Severity.
	withProfile := base
	withProfile.Profile = &model.VulnDetails{
		VulnType: "越权", Assets: []string{"api.example.com"},
		Steps: []model.VulnStep{{Title: "普通用户读他人订单", Evidence: []string{"ev_1"}}},
	}
	if claimHash(withProfile) == claimHash(base) {
		t.Fatal("a profile did not change the claim fingerprint")
	}
	note := base
	note.SeverityNote = "可枚举他人订单，属越权"
	if claimHash(note) != legacyClaimHash(base) {
		t.Fatal("severity_note moved the claim fingerprint")
	}
}

// Prove a declaration id continues one observation even when the later line
// omits the source ref. The old rule only adopted in the other direction, so
// the same observation became a second fact (9006 write-probe audit).
func TestFindDeclarationAdoptsAcrossSourceRefOmission(t *testing.T) {
	s := open(t)
	withRef, err := s.AddFact(model.Fact{
		IntentID: "in_1", Kind: "note", Title: "同一观察",
		DeclarationID: "d_1", SourceRef: "report:r1#f1",
	})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := s.FindDeclaration("in_1", "", "d_1")
	if !ok || got.ID != withRef.ID {
		t.Fatalf("omitted source_ref did not continue %s: %+v ok=%v", withRef.ID, got, ok)
	}

	// A different explicit source is a different observation, even under the
	// same (reused) declaration id.
	if got, ok := s.FindDeclaration("in_1", "report:r1#f2", "d_1"); ok {
		t.Fatalf("different source adopted %s", got.ID)
	}

	// Adoption stays inside the declaring intent.
	if got, ok := s.FindDeclaration("in_2", "", "d_1"); ok {
		t.Fatalf("cross-intent adoption: %s", got.ID)
	}

	// When both rows already exist (the historical duplicate), an exact source
	// match wins, and an ambiguous declaration id prefers the row without one
	// so the stronger provenance is not overwritten.
	withoutRef, err := s.AddFact(model.Fact{
		IntentID: "in_1", Kind: "note", Title: "同一观察（旧重复行）", DeclarationID: "d_1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.FindDeclaration("in_1", "", "d_1"); got.ID != withoutRef.ID {
		t.Fatalf("ambiguous declaration picked %s, want ref-less %s", got.ID, withoutRef.ID)
	}
	if got, _ := s.FindDeclaration("in_1", "report:r1#f1", "d_1"); got.ID != withRef.ID {
		t.Fatalf("exact source match = %s, want %s", got.ID, withRef.ID)
	}
}
