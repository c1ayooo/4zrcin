package board

import (
	"path/filepath"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// The target set comes from what the direction recorded: interest entities win,
// then the entities of its mounted facts, and only a direction with no recorded
// premise entity falls back to its references. A reference never widens a set
// that a mounted fact already defines — that is what keeps a cross-target fact
// visible as cross-target.
func TestTargetEntityRefsPrecedence(t *testing.T) {
	facts := map[string]model.Fact{
		"f_mount":   {ID: "f_mount", EntityRef: "host:mount"},
		"f_ctx":     {ID: "f_ctx", EntityRef: "host:ctx"},
		"f_unknown": {ID: "f_unknown"},
	}
	if got := TargetEntityRefs(model.Intent{InterestEntityRefs: []string{"host:explicit"}, FromFactIDs: []string{"f_mount"}}, facts); !got["host:explicit"] || got["host:mount"] {
		t.Fatalf("explicit interest set was not authoritative: %v", got)
	}
	if got := TargetEntityRefs(model.Intent{FromFactIDs: []string{"f_mount"}, ContextFactIDs: []string{"f_ctx"}}, facts); !got["host:mount"] || got["host:ctx"] {
		t.Fatalf("mounted entity did not define the target: %v", got)
	}
	if got := TargetEntityRefs(model.Intent{FromFactIDs: []string{"f_unknown"}, ContextFactIDs: []string{"f_ctx"}}, facts); !got["host:ctx"] || len(got) != 1 {
		t.Fatalf("reference fallback = %v", got)
	}
	if got := FactEntityScope(facts["f_unknown"], map[string]bool{"host:mount": true}); got != EntityScopeUnknown {
		t.Fatalf("empty entity scope = %q", got)
	}
}

// A mounted premise from another target is surfaced on the frontier, but it
// stays Ready with no Blocked entry: out-of-scope is a reading hint, not a
// dispatch refusal.
func TestFrontierMarksOutOfScopePremiseWithoutBlocking(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	own, err := st.AddFact(model.Fact{Kind: "host", Title: "own", EntityRef: "host:own"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.AddFact(model.Fact{Kind: "host", Title: "other", EntityRef: "host:other"})
	if err != nil {
		t.Fatal(err)
	}
	in, err := st.CreateIntent(model.Intent{
		Title: "consumer", InterestEntityRefs: []string{"host:own"},
		FromFactIDs: []string{own.ID, other.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	var item FrontierItem
	for _, row := range Build(st, 20).Frontier {
		if row.ID == in.ID {
			item = row
		}
	}
	if len(item.PremiseOutOfScope) != 1 || item.PremiseOutOfScope[0] != other.ID {
		t.Fatalf("premise_out_of_scope = %v, want [%s]", item.PremiseOutOfScope, other.ID)
	}
	if !item.Ready || len(item.Blocked) != 0 || item.Prerequisites != 2 {
		t.Fatalf("out-of-scope premise changed readiness: %+v", item)
	}
}
