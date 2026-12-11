package board

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// The frontier carries the DAG hygiene signals the commander needs: zero-premise
// directions, premises whose assertion changed since creation, and how much open
// work hangs below a direction. None of these change readiness; they are
// judgement inputs.
func TestFrontierMarksPremiseStateWithoutChangingReadiness(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	producer, _ := st.CreateIntent(model.Intent{Title: "producer"})
	premise, err := st.AddFact(model.Fact{IntentID: producer.ID, Kind: "vuln", Title: "premise", Summary: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	consumer, err := st.CreateIntent(model.Intent{Title: "consumer", FromFactIDs: []string{premise.ID}})
	if err != nil {
		t.Fatal(err)
	}
	bootstrap, err := st.CreateIntent(model.Intent{Title: "bootstrap"})
	if err != nil {
		t.Fatal(err)
	}
	byID := func() map[string]FrontierItem {
		out := map[string]FrontierItem{}
		for _, fi := range Build(st, 20).Frontier {
			out[fi.ID] = fi
		}
		return out
	}
	frontier := byID()
	item := frontier[consumer.ID]
	if item.Prerequisites != 1 || item.NoPremise || len(item.PremiseChanged) != 0 || !item.Ready {
		t.Fatalf("consumer frontier = %+v", item)
	}
	if boot := frontier[bootstrap.ID]; !boot.NoPremise || boot.Prerequisites != 0 {
		t.Fatalf("bootstrap frontier = %+v", boot)
	}

	// A claim revision makes the premise "changed"; it does not block dispatch
	// by itself (the record still exists and is not rejected).
	if _, err := st.UpdateFact(premise.ID, func(f *model.Fact) { f.Summary = "v2" }); err != nil {
		t.Fatal(err)
	}
	item = byID()[consumer.ID]
	if len(item.PremiseChanged) != 1 || item.PremiseChanged[0] != premise.ID || !item.Ready {
		t.Fatalf("changed premise marker = %+v", item)
	}

}

// The frontier also carries the last evaluator verdict, so the commander sees
// the acceptance gap the evaluator recorded without a second run-API call.
// EvalPass stays nil when there was no verdict, the prompt copy clips the
// reason while the API view keeps it whole, and the value never enters Digest.
func TestFrontierCarriesLastVerdict(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	in, err := st.CreateIntent(model.Intent{Title: "evaluated"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	pass := false
	long := strings.Repeat("缺", PromptSummaryRunes+40)
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		r.EvalPass = &pass
		r.EvalReason = long
		r.EvalRounds = 3
		r.EvalMaxRounds = 20
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) { i.RunID = run.ID }); err != nil {
		t.Fatal(err)
	}

	// A second pending direction whose run never reported a verdict: its fields
	// must read as absent, not as "failed".
	noVerdict, err := st.CreateIntent(model.Intent{Title: "unevaluated"})
	if err != nil {
		t.Fatal(err)
	}
	run2, err := st.AddRun(model.Run{IntentID: noVerdict.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(noVerdict.ID, func(i *model.Intent) { i.RunID = run2.ID }); err != nil {
		t.Fatal(err)
	}

	v := Build(st, 20)
	fi := frontierByID(v.Frontier)
	got := fi[in.ID]
	if got.EvalPass == nil || *got.EvalPass {
		t.Fatalf("eval_pass = %v, want false", got.EvalPass)
	}
	if got.EvalReason != long || got.EvalRounds != 3 || got.EvalMaxRounds != 20 {
		t.Fatalf("verdict fields = %+v", got)
	}
	if other := fi[noVerdict.ID]; other.EvalPass != nil || other.EvalReason != "" {
		t.Fatalf("a run without a verdict must stay nil: %+v", other)
	}

	// The prompt copy clips the reason; the view keeps the full text and the
	// source is not mutated.
	pv := ForPrompt(v)
	pfi := frontierByID(pv.Frontier)[in.ID]
	if pfi.EvalReason != promptClip(long, PromptSummaryRunes) || len([]rune(pfi.EvalReason)) != PromptSummaryRunes+1 {
		t.Fatalf("prompt verdict reason = %q", pfi.EvalReason)
	}
	if fi[in.ID].EvalReason != long {
		t.Fatal("ForPrompt mutated the source view")
	}

	// The verdict is judgement material, not part of the wake-up digest.
	probe := v
	probe.Frontier = append([]FrontierItem(nil), v.Frontier...)
	probe.Frontier[0].EvalPass = &pass
	if Digest(v) != Digest(probe) {
		t.Fatal("frontier verdict fields must not change the digest")
	}
}

func frontierByID(items []FrontierItem) map[string]FrontierItem {
	out := make(map[string]FrontierItem, len(items))
	for _, fi := range items {
		out[fi.ID] = fi
	}
	return out
}
