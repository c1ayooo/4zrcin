package planner

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// A proposal that repeats a live direction or mounts a missing fact is dropped
// by the shell, not silently rewritten: the planner output is a judgement, but
// the ledger is the truth.
func TestPlanKeepsOnlyWhatTheLedgerCanHonour(t *testing.T) {
	st := newStore(t)
	if _, err := st.CreateIntent(model.Intent{Title: "先侦察题目清单", Description: "取回清单并落成事实"}); err != nil {
		t.Fatalf("seed intent: %v", err)
	}
	f, err := st.AddFact(model.Fact{Kind: "note", Title: "题目 a-05 已启动"})
	if err != nil {
		t.Fatalf("seed fact: %v", err)
	}

	p := &Planner{
		Store: st,
		Capacity: func() (int, int) {
			return 1, 3
		},
		Complete: func(ctx context.Context, system, user string) (string, string, int, error) {
			if !strings.Contains(user, "空闲 2") {
				t.Errorf("brief must state the free slots:\n%s", user)
			}
			return `{"reason":"两个独立结果","proposals":[
				{"title":"先侦察题目清单","description":"重复项"},
				{"title":"解 a-05","description":"拿到 flag 并 submit","from_fact_ids":["` + f.ID + `"]},
				{"title":"解 c-06","description":"引用不存在的事实","from_fact_ids":["f_missing"]}
			]}`, "deepseek-flash", 123, nil
		},
	}
	res, err := p.Plan(context.Background(), Docs{Goal: "多拿 flag"})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(res.Proposals) != 1 || res.Proposals[0].Title != "解 a-05" {
		t.Fatalf("kept = %+v, want only 解 a-05", res.Proposals)
	}
	if len(res.Dropped) != 2 {
		t.Fatalf("dropped = %+v, want duplicate and missing-premise", res.Dropped)
	}
	if res.Model != "deepseek-flash" || res.Tokens != 123 {
		t.Fatalf("usage not carried: %+v", res)
	}
}

// With every slot busy there is nothing to plan for: the model must not be
// called at all, so an idle planner costs nothing.
func TestPlanSkipsWithoutFreeSlots(t *testing.T) {
	st := newStore(t)
	called := false
	p := &Planner{
		Store:    st,
		Capacity: func() (int, int) { return 3, 3 },
		Complete: func(ctx context.Context, system, user string) (string, string, int, error) {
			called = true
			return "{}", "", 0, nil
		},
	}
	res, err := p.Plan(context.Background(), Docs{})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if called {
		t.Fatal("model was called with no free slot")
	}
	if len(res.Proposals) != 0 || !strings.Contains(res.Reason, "没有空闲") {
		t.Fatalf("result = %+v, want a reason and no proposals", res)
	}
}

// A withdrawn premise is dead: a plan that mounts it is dropped rather than
// silently dispatched on a retracted observation.
func TestPlanDropsWithdrawnPremise(t *testing.T) {
	st := newStore(t)
	f, err := st.AddFact(model.Fact{Kind: "note", Title: "旧结论"})
	if err != nil {
		t.Fatalf("seed fact: %v", err)
	}
	if _, err := st.WithdrawFact(f.ID, "operator", "", "不成立"); err != nil {
		t.Fatalf("withdraw: %v", err)
	}
	p := &Planner{
		Store:    st,
		Capacity: func() (int, int) { return 0, 3 },
		Complete: func(ctx context.Context, system, user string) (string, string, int, error) {
			return `{"reason":"x","proposals":[{"title":"基于旧结论","description":"做点什么","from_fact_ids":["` + f.ID + `"]}]}`, "", 0, nil
		},
	}
	res, err := p.Plan(context.Background(), Docs{})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(res.Proposals) != 0 || len(res.Dropped) != 1 {
		t.Fatalf("result = %+v, want the proposal dropped", res)
	}
}

// The number of proposals is bounded by the free slots stated in the brief, not
// by a fixed quota; the extra one is refused with the reason kept.
func TestPlanCapsAtFreeSlots(t *testing.T) {
	st := newStore(t)
	p := &Planner{
		Store:    st,
		Capacity: func() (int, int) { return 2, 3 },
		Complete: func(ctx context.Context, system, user string) (string, string, int, error) {
			return `{"reason":"r","proposals":[
				{"title":"一","description":"d1"},{"title":"二","description":"d2"}]}`, "", 0, nil
		},
	}
	res, err := p.Plan(context.Background(), Docs{})
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(res.Proposals) != 1 {
		t.Fatalf("proposals = %d, want 1 (free slot)", len(res.Proposals))
	}
	if len(res.Dropped) != 1 || !strings.Contains(res.Dropped[0].Reason, "空槽") {
		t.Fatalf("dropped = %+v, want capacity refusal", res.Dropped)
	}
}
