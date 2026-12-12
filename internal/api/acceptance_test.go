package api

import (
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// A manifest is authored data, so it is validated at the boundary: stable ids
// must be unique and non-empty, each criterion must have text, the mode is a
// closed set, and the count/text caps stop a manifest from turning the round
// prompt into a second ledger. These are shape checks, not judgements about the
// target — they never decide how deeply a direction may probe.
func TestNormalizeAcceptance(t *testing.T) {
	a := &model.Acceptance{Mode: "", Criteria: []model.AcceptanceCriterion{
		{ID: " c1 ", Text: "  first  "},
		{ID: "c2", Text: "second"},
	}}
	got, err := normalizeAcceptance(a)
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode != model.AcceptanceAll {
		t.Fatalf("zero mode should default to all, got %q", got.Mode)
	}
	if got.Criteria[0].ID != "c1" || got.Criteria[0].Text != "first" {
		t.Fatalf("criterion not trimmed: %+v", got.Criteria[0])
	}

	cases := []struct {
		name string
		a    *model.Acceptance
	}{
		{"duplicate id", &model.Acceptance{Criteria: []model.AcceptanceCriterion{{ID: "c1", Text: "a"}, {ID: "c1", Text: "b"}}}},
		{"empty id", &model.Acceptance{Criteria: []model.AcceptanceCriterion{{ID: "  ", Text: "a"}}}},
		{"empty text", &model.Acceptance{Criteria: []model.AcceptanceCriterion{{ID: "c1", Text: "  "}}}},
		{"bad mode", &model.Acceptance{Mode: "maybe", Criteria: []model.AcceptanceCriterion{{ID: "c1", Text: "a"}}}},
		{"too many", &model.Acceptance{Criteria: makeCriteria(MaxAcceptanceCriteria + 1)}},
		{"long text", &model.Acceptance{Criteria: []model.AcceptanceCriterion{{ID: "c1", Text: strings.Repeat("x", maxAcceptanceTextRunes+1)}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := normalizeAcceptance(tc.a); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
	if got, err := normalizeAcceptance(nil); err != nil || got != nil {
		t.Fatalf("nil manifest must pass through, got %+v err %v", got, err)
	}
}

func TestRenderAcceptanceEval(t *testing.T) {
	a := &model.Acceptance{Mode: model.AcceptanceAny, Criteria: []model.AcceptanceCriterion{{ID: "c1", Text: "found"}}}
	rendered := renderAcceptanceEval(a)
	if !strings.Contains(rendered, "存在性") || !strings.Contains(rendered, "[c1] found") {
		t.Fatalf("rendered eval missing manifest: %q", rendered)
	}
	if renderAcceptanceEval(nil) != "" || renderAcceptanceEval(&model.Acceptance{}) != "" {
		t.Fatal("empty manifest should render no evaluator criterion")
	}
}

// claim_form is a closed set at write time: an unknown spelling is dropped,
// never coerced into a stronger assertion (a witness must not silently become
// a universal claim). The three valid forms pass through lower-cased.
func TestNormalizeClaimForm(t *testing.T) {
	for in, want := range map[string]string{
		"  Observation ": model.ClaimObservation,
		"generalization": model.ClaimGeneralization,
		"HYPOTHESIS":     model.ClaimHypothesis,
		"guess":          "",
		"":               "",
	} {
		if got := model.NormalizeClaimForm(in); got != want {
			t.Errorf("NormalizeClaimForm(%q) = %q, want %q", in, got, want)
		}
	}
}

func makeCriteria(n int) []model.AcceptanceCriterion {
	out := make([]model.AcceptanceCriterion, n)
	for i := range out {
		out[i] = model.AcceptanceCriterion{ID: "c" + string(rune('a'+i%26)) + string(rune('a'+i/26)), Text: "x"}
	}
	return out
}
