package api

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/planner"
	"github.com/c1ayooo/4zrcin/internal/store"
	"github.com/c1ayooo/4zrcin/internal/testutil"
)

func plannerTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

// A plan is registered with the planner as its writer, and registration alone
// starts nothing: the dispatch decision stays explicit.
func TestRunPlannerRegistersPlanWithoutDispatch(t *testing.T) {
	st := plannerTestStore(t)
	s := &Server{Store: st}
	s.Planner = &planner.Planner{
		Store:    st,
		Capacity: func() (int, int) { return 0, 2 },
		Complete: func(ctx context.Context, system, user string) (string, string, int, error) {
			return `{"reason":"一个独立结果","proposals":[{"title":"解 a-05","description":"拿到 flag 并 submit 验证"}]}`, "deepseek-flash", 10, nil
		},
	}
	res, err := s.runPlanner(context.Background(), false, "operator")
	if err != nil {
		t.Fatalf("runPlanner: %v", err)
	}
	if len(res.Intents) != 1 {
		t.Fatalf("intents = %+v, want one", res.Intents)
	}
	if res.Intents[0].CreatedBy != "planner" {
		t.Fatalf("created_by = %q, want planner", res.Intents[0].CreatedBy)
	}
	if res.Intents[0].Status != model.StatusPending {
		t.Fatalf("status = %q, want pending", res.Intents[0].Status)
	}
	if _, ok := st.GetRun(res.Intents[0].RunID); ok || res.Intents[0].RunID != "" {
		t.Fatalf("registration started a run: %+v", res.Intents[0])
	}
}

// The automatic trigger must not fire while a registered direction is still
// waiting for its dispatch decision.
func TestHasQueuedIntentSeesUnstoppedPending(t *testing.T) {
	st := plannerTestStore(t)
	s := &Server{Store: st}
	if s.hasQueuedIntent() {
		t.Fatal("empty ledger reported a queued intent")
	}
	if _, err := st.CreateIntent(model.Intent{Title: "待派发", Description: "x"}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	if !s.hasQueuedIntent() {
		t.Fatal("pending intent not seen by the planner trigger")
	}
}

// A dispatch round with no free slot must refuse before it registers anything:
// a pending proposal would block every later automatic round (hasQueuedIntent)
// while no executor could pick it up.
func TestPlannerDispatchRefusesWithoutCapacity(t *testing.T) {
	st := plannerTestStore(t)
	s := &Server{Store: st}
	s.Planner = &planner.Planner{
		Store:    st,
		Capacity: func() (int, int) { return 1, 1 },
		Complete: func(ctx context.Context, system, user string) (string, string, int, error) {
			return `{"reason":"x","proposals":[{"title":"解 c-09","description":"拿到 flag"}]}`, "m", 1, nil
		},
	}
	if _, err := s.runPlanner(context.Background(), true, "operator"); err != errPlannerNoCapacity {
		t.Fatalf("err = %v, want errPlannerNoCapacity", err)
	}
	if got := st.ListIntents(); len(got) != 0 {
		t.Fatalf("no-capacity round registered %d intents, want none", len(got))
	}
}

// The board carries the latest round so the console card can show the reason,
// the proposals and the drops without reading the control-plane log.
func TestBoardPublishesLastPlannerRound(t *testing.T) {
	st := plannerTestStore(t)
	s := New(st, nil, t.TempDir(), t.TempDir())
	s.Planner = &planner.Planner{
		Store:    st,
		Capacity: func() (int, int) { return 0, 2 },
		Complete: func(ctx context.Context, system, user string) (string, string, int, error) {
			return `{"reason":"一个独立结果","proposals":[{"title":"验证 c-09 未授权入口","description":"拿到 flag"}]}`, "deepseek-flash", 42, nil
		},
	}
	if _, err := s.runPlanner(context.Background(), false, "operator"); err != nil {
		t.Fatalf("runPlanner: %v", err)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	srv := testutil.NewServer(t, mux)
	defer srv.Close()

	res, err := http.Get(srv.URL + "/api/board")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var got struct {
		Planner *plannerRound `json:"planner"`
	}
	if err := json.NewDecoder(res.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got.Planner == nil {
		t.Fatal("board has no planner round")
	}
	if got.Planner.Trigger != "operator" || got.Planner.At == "" {
		t.Fatalf("round = %+v, want operator round with time", got.Planner)
	}
	if got.Planner.Reason != "一个独立结果" || got.Planner.Model != "deepseek-flash" || got.Planner.Tokens != 42 {
		t.Fatalf("round = %+v", got.Planner)
	}
	if len(got.Planner.Intents) != 1 || got.Planner.Intents[0].ID == "" {
		t.Fatalf("intents = %+v, want the registered reference", got.Planner.Intents)
	}
}

// 规划轮是项目数据：重启后控制台要能读到上一轮和更早的轮次，否则「为什么这轮
// 没规划」又只能翻日志。落盘是追加 JSONL，加载时保留最近 plannerHistoryLimit 条。
func TestPlannerRoundsSurviveRestart(t *testing.T) {
	st := plannerTestStore(t)
	dir := t.TempDir()
	var nth int
	pl := &planner.Planner{
		Store:    st,
		Capacity: func() (int, int) { return 0, 2 },
		Complete: func(ctx context.Context, system, user string) (string, string, int, error) {
			nth++
			if nth == 1 {
				return `{"reason":"第一轮","proposals":[]}`, "m1", 10, nil
			}
			return `{"reason":"第二轮","proposals":[]}`, "m2", 20, nil
		},
	}

	s := New(st, nil, dir, t.TempDir())
	s.Planner = pl
	if _, err := s.runPlanner(context.Background(), false, "operator"); err != nil {
		t.Fatalf("first round: %v", err)
	}
	if _, err := s.runPlanner(context.Background(), false, "auto"); err != nil {
		t.Fatalf("second round: %v", err)
	}

	// 新进程：同一项目目录，内存是空的。
	restarted := New(st, nil, dir, t.TempDir())
	restarted.Planner = pl
	latest := restarted.plannerStatus()
	if latest == nil || latest.At == "" || latest.Reason != "第二轮" || latest.Trigger != "auto" {
		t.Fatalf("latest after restart = %+v, want the second round", latest)
	}
	history := restarted.plannerHistoryStatus()
	if len(history) != 2 {
		t.Fatalf("history = %d rounds, want 2", len(history))
	}
	if history[0].Reason != "第二轮" || history[1].Reason != "第一轮" {
		t.Fatalf("history order = %q, %q; want newest first", history[0].Reason, history[1].Reason)
	}
}
