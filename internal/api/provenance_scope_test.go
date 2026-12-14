package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/board"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// A tactic learned on another target is still useful, but it is experience, not
// a fact premise. The playbook row says 打法参考 and the row note keeps the
// distinction the reader needs when deciding whether to try it here.
func TestPlaybookFromAnotherTargetIsLabeledTacticReference(t *testing.T) {
	db := store.DB{
		Intents: []model.Intent{{
			ID: "in_own", Title: "web 入口", Status: model.StatusPending,
			InterestEntityRefs: []string{"host:own"},
		}},
		Facts: []model.Fact{
			{ID: "f_own", Kind: "vuln", Title: "本目标来源", EntityRef: "host:own", ClaimVersion: 1, EvidenceIDs: []string{"ev_own"}},
			{ID: "f_other", Kind: "vuln", Title: "异目标来源", EntityRef: "host:other", ClaimVersion: 1, EvidenceIDs: []string{"ev_other"}},
		},
		Playbooks: []model.Playbook{
			{ID: "pb_own", Title: "本目标打法", When: "web 入口", Status: model.PlaybookConfirmed,
				FromFactIDs: []string{"f_own"}, FromFactClaims: map[string]uint64{"f_own": 1}},
			{ID: "pb_other", Title: "异目标打法", When: "web 入口", Status: model.PlaybookConfirmed,
				FromFactIDs: []string{"f_other"}, FromFactClaims: map[string]uint64{"f_other": 1}},
		},
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	if !strings.Contains(p, "[确认·打法参考] 异目标打法") {
		t.Fatalf("cross-target playbook is not labelled 打法参考:\n%s", p)
	}
	if strings.Contains(p, "[确认·打法参考] 本目标打法") {
		t.Fatalf("same-target playbook was labelled 打法参考:\n%s", p)
	}
	if !strings.Contains(p, "只作打法参考，不是本目标的事实前提") {
		t.Fatalf("playbook section lost the tactic-reference wording:\n%s", p)
	}
}

// A fact's recorded entity is part of what a reader needs to decide whether the
// observation is about this direction at all. The task book renders it with the
// target-relative class: a mounted fact says premise_out_of_scope, a reference
// says analogy-only, and the same-target row keeps the plain classification.
func TestPromptClassifiesFactsByIntentTargetEntity(t *testing.T) {
	db := store.DB{
		Intents: []model.Intent{{
			ID:                 "in_own",
			Title:              "本目标",
			Status:             model.StatusPending,
			InterestEntityRefs: []string{"host:own"},
			FromFactIDs:        []string{"f_own_premise"},
			ContextFactIDs:     []string{"f_own_ctx", "f_other_ctx", "f_unknown_ctx"},
		}},
		Facts: []model.Fact{
			{ID: "f_own_premise", Kind: "host", Title: "本目标前提", EntityRef: "host:own"},
			{ID: "f_own_ctx", Kind: "service", Title: "本目标参考", EntityRef: "host:own"},
			{ID: "f_other_ctx", Kind: "service", Title: "异目标参考", EntityRef: "host:other", Summary: "OTHER-SUMMARY"},
			{ID: "f_unknown_ctx", Kind: "note", Title: "无实体参考"},
		},
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)

	if !strings.Contains(p, "实体：host:own · 本目标") {
		t.Fatalf("own-target fact is not classified as 本目标:\n%s", p)
	}
	if !strings.Contains(p, "实体：host:other · 其他目标（类比参考）") {
		t.Fatalf("cross-target fact is not classified as 其他目标（类比参考）:\n%s", p)
	}
	if !strings.Contains(p, "实体：未记录 · 未知目标") {
		t.Fatalf("fact without an entity is not classified as 未知目标:\n%s", p)
	}
	if !strings.Contains(p, "仅作类比，不构成本目标证据。") {
		t.Fatalf("cross-target reference is missing the analogy line:\n%s", p)
	}
	// The same-target context fact must not carry the cross-target caveat: the
	// label has to distinguish rows, not mark every reference.
	own := sectionBetween(p, "### f_own_ctx", "### f_other_ctx")
	if strings.Contains(own, "其他目标") || strings.Contains(own, "仅作类比") {
		t.Fatalf("own-target context fact carries the cross-target wording:\n%s", own)
	}
}

// A mounted premise from another target is a hint, not a block: the task book
// still renders it with the full premise row, and names premise_out_of_scope so
// the executor knows to treat it as an analogy until it checks the scene.
func TestPromptMarksCrossTargetPremiseOutOfScope(t *testing.T) {
	db := store.DB{
		Intents: []model.Intent{{
			ID:                 "in_own",
			Title:              "本目标",
			Status:             model.StatusPending,
			InterestEntityRefs: []string{"host:own"},
			FromFactIDs:        []string{"f_other_premise"},
		}},
		Facts: []model.Fact{{
			ID: "f_other_premise", Kind: "vuln", Title: "异目标前提", Summary: "CROSS-PREMISE", EntityRef: "host:other",
		}},
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	for _, want := range []string{
		"## 派生自这些事实",
		"### f_other_premise · vuln · 异目标前提",
		"实体：host:other · 其他目标（类比参考）",
		"premise_out_of_scope",
		"仅作类比，不构成本目标证据。",
		"CROSS-PREMISE",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("brief missing %q:\n%s", want, p)
		}
	}
}

// sectionBetween returns the slice from start up to end. The helper keeps the
// row-level assertion readable without naming byte offsets in the test.
func sectionBetween(s, start, end string) string {
	i := strings.Index(s, start)
	if i < 0 {
		return ""
	}
	j := strings.Index(s[i:], end)
	if j < 0 {
		return s[i:]
	}
	return s[i : i+j]
}

// Readiness reports the same scope for mounted facts. OutOfScope is a label on
// a recorded premise; it does not change its state or make the direction
// unready.
func TestReadinessReportsPremiseOutOfScope(t *testing.T) {
	s, p := newBindingServer(t)
	own, err := p.Store.AddFact(model.Fact{Kind: "host", Title: "本目标前提", EntityRef: "host:own"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := p.Store.AddFact(model.Fact{Kind: "host", Title: "异目标前提", EntityRef: "host:other"})
	if err != nil {
		t.Fatal(err)
	}
	in, err := p.Store.CreateIntent(model.Intent{
		Title: "本目标", Status: model.StatusPending,
		InterestEntityRefs: []string{"host:own"},
		FromFactIDs:        []string{own.ID, other.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	out := s.readiness(p.Store.Snapshot(), in, false)
	if len(out.Premises) != 2 {
		t.Fatalf("premises = %d, want 2", len(out.Premises))
	}
	byID := map[string]premiseReadiness{}
	for _, row := range out.Premises {
		byID[row.ID] = row
	}
	if row := byID[own.ID]; row.Scope != board.EntityScopeOwn || row.OutOfScope {
		t.Fatalf("own-target premise = %+v", row)
	}
	if row := byID[other.ID]; row.Scope != board.EntityScopeOther || !row.OutOfScope || row.Status != premiseRecorded {
		t.Fatalf("cross-target premise = %+v, want recorded + scope other + out_of_scope", row)
	}
	if len(out.TargetEntityRefs) != 1 || out.TargetEntityRefs[0] != "host:own" {
		t.Fatalf("target entity refs = %v", out.TargetEntityRefs)
	}
}

// A say that cites facts renders them with entity and target-relative scope in
// the text the executor receives. The live IOA path only carries text, so a
// citation that stayed in a side field would never reach the running turn.
func TestSayRendersCitedFactEntityAndScope(t *testing.T) {
	s, _, in := newSteerServer(t)
	writeSayMarker(t, filepath.Join(s.CaseRoot, in.ID))
	posts := installPostRecorder(s)
	if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.InterestEntityRefs = []string{"host:own"}
	}); err != nil {
		t.Fatal(err)
	}
	own, err := s.Store.AddFact(model.Fact{Kind: "host", Title: "同目标事实", EntityRef: "host:own"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.Store.AddFact(model.Fact{Kind: "service", Title: "异目标事实", EntityRef: "host:other", Summary: "OTHER-DETAIL"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.SayIntentWithRefs(context.Background(), in.ID, "按这两条判断", []string{own.ID, other.ID}, false); err != nil {
		t.Fatal(err)
	}
	post := posts.last()
	for _, want := range []string{
		"按这两条判断",
		"### " + own.ID + " · host · 同目标事实",
		"实体：host:own · 本目标",
		"### " + other.ID + " · service · 异目标事实",
		"实体：host:other · 其他目标（类比参考）",
		"仅作类比，不构成本目标证据。",
		"OTHER-DETAIL",
	} {
		if !strings.Contains(post.Text, want) {
			t.Fatalf("say text missing %q:\n%s", want, post.Text)
		}
	}
	if strings.Contains(post.Text, "未附本目标证据") {
		t.Fatalf("a cited say was marked as missing evidence:\n%s", post.Text)
	}
	if len(post.FactRefs) != 2 || post.FactRefs[0] != own.ID || post.FactRefs[1] != other.ID {
		t.Fatalf("say fact refs = %v", post.FactRefs)
	}

	// A judgment with no citation says so; the marker is the reader's reminder
	// that the message did not carry this target's evidence.
	if _, err := s.SayIntent(context.Background(), in.ID, "直接下判断", "", false); err != nil {
		t.Fatal(err)
	}
	if got := posts.last().Text; !strings.Contains(got, "未附本目标证据") {
		t.Fatalf("uncited say was not marked: %s", got)
	}
}

// An unknown citation is a request error before anything is written: a message
// that quotes a nonexistent row would arrive looking like evidence.
func TestSayUnknownRefFactReturns400(t *testing.T) {
	s, _, in := newSteerServer(t)
	writeSayMarker(t, filepath.Join(s.CaseRoot, in.ID))
	posts := installPostRecorder(s)
	req := httptest.NewRequest(http.MethodPost, "/api/intents/"+in.ID+"/say",
		strings.NewReader(`{"text":"看这条","ref_fact_ids":["f_missing"]}`))
	rec := serveMux(t, s, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown ref say = %d %s, want 400", rec.Code, rec.Body.String())
	}
	if got := posts.all(); len(got) != 0 {
		t.Fatalf("a rejected say still wrote %d message(s)", len(got))
	}
}

// Steer validates citations before cancelling the turn; an unknown id is a
// request error, not a continuation that starts and then loses its premise.
func TestSteerUnknownRefFactReturns400(t *testing.T) {
	s, _, in := newSteerServer(t)
	req := httptest.NewRequest(http.MethodPost, "/api/intents/"+in.ID+"/steer",
		strings.NewReader(`{"note":"继续","ref_fact_ids":["f_missing"]}`))
	rec := serveMux(t, s, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown ref steer = %d %s, want 400", rec.Code, rec.Body.String())
	}
	if got, _ := s.Store.GetIntent(in.ID); got.Status != model.StatusRunning {
		t.Fatalf("rejected steer changed the intent to %s", got.Status)
	}
}
