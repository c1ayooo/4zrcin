package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/planner"
)

// plannerCooldown bounds how often an idle project pays for a planning round.
// It is a cost guard, not a policy: the plan itself is still a judgement.
const plannerCooldown = 3 * time.Minute

// plannerTimeout bounds one planning call; a slow model must not hold the
// project's planning slot open.
const plannerTimeout = 2 * time.Minute

// plannerHistoryLimit bounds the persisted round log: enough to read the last
// hours of refusals, small enough that the board stays one screen of JSON.
// Rounds are appended one line each, so the file grows by roughly one line per
// idle tick; trimming on load and on append keeps both bounded.
const plannerHistoryLimit = 50

const plannerRoundsFile = "planner-rounds.jsonl"

type plannerRequest struct {
	// Dispatch starts the proposals up to the free slots after registering
	// them. Registration alone is a plan, not a dispatch.
	Dispatch bool `json:"dispatch"`
}

type plannerResponse struct {
	Reason    string         `json:"reason"`
	Intents   []model.Intent `json:"intents"`
	Dropped   []planner.Drop `json:"dropped,omitempty"`
	Model     string         `json:"model,omitempty"`
	Tokens    int            `json:"tokens,omitempty"`
	Error     string         `json:"error,omitempty"`
	Skipped   bool           `json:"skipped,omitempty"`
	PlannedAt string         `json:"planned_at,omitempty"`
}

// plannerRound is the latest planning round. The board carries it so the
// operator can read why the planner proposed nothing or what it dropped,
// without opening the control-plane log. Fields mirror plannerResponse; the
// intent rows are references, not copies (the ledger stays the truth).
type plannerRound struct {
	At      string             `json:"at"`
	Trigger string             `json:"trigger,omitempty"`
	Reason  string             `json:"reason,omitempty"`
	Intents []plannerIntentRef `json:"intents,omitempty"`
	Dropped []planner.Drop     `json:"dropped,omitempty"`
	Model   string             `json:"model,omitempty"`
	Tokens  int                `json:"tokens,omitempty"`
	Error   string             `json:"error,omitempty"`
}

type plannerIntentRef struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status,omitempty"`
	RunID  string `json:"run_id,omitempty"`
}

// A dispatch round with no free slot would only park its proposals in the
// pending queue, where hasQueuedIntent stops every later automatic round.
var (
	errPlannerNoCapacity = errors.New("没有空闲执行槽位：先等一条在跑意图收口再规划")
	errPlannerPaused     = errors.New("项目已暂停：继续项目后再规划")
)

// plannerPlan is the operator's explicit planning round. The automatic trigger
// uses the same core so the two cannot drift.
func (s *Server) plannerPlan(w http.ResponseWriter, r *http.Request) {
	if s.Planner == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "规划者未配置", "code": "planner_unavailable"})
		return
	}
	var req plannerRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	ctx, cancel := context.WithTimeout(r.Context(), plannerTimeout)
	defer cancel()
	res, err := s.runPlanner(ctx, req.Dispatch, "operator")
	if err != nil {
		code := http.StatusBadGateway
		label := "planner_failed"
		if errors.Is(err, errPlannerNoCapacity) || errors.Is(err, errPlannerPaused) {
			code, label = http.StatusConflict, "planner_unavailable"
		}
		writeJSON(w, code, map[string]any{"error": err.Error(), "code": label})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// runPlanner calls the planner once, registers what the ledger can honour and,
// when asked, dispatches it up to the free slots. Registration is a plan; the
// dispatch decision is recorded on the run as "planner".
//
// trigger is "auto" or "operator"; it is stored with the round so the console
// can tell the two apart.
func (s *Server) runPlanner(ctx context.Context, dispatch bool, trigger string) (plannerResponse, error) {
	out := plannerResponse{PlannedAt: time.Now().Format(time.RFC3339)}
	if dispatch {
		if s.paused.Load() {
			return out, errPlannerPaused
		}
		if s.Lifecycle == nil || !s.Lifecycle.HasCapacity() {
			return out, errPlannerNoCapacity
		}
	}
	res, err := s.Planner.Plan(ctx, planner.Docs{Scope: s.CommanderDocs()})
	if err != nil {
		s.recordPlannerRound(plannerRound{At: out.PlannedAt, Trigger: trigger, Error: err.Error()})
		return out, err
	}
	out.Reason, out.Model, out.Tokens = res.Reason, res.Model, res.Tokens
	out.Dropped = res.Dropped
	round := plannerRound{
		At: out.PlannedAt, Trigger: trigger, Reason: out.Reason,
		Model: out.Model, Tokens: out.Tokens, Dropped: out.Dropped,
	}
	for _, pr := range res.Proposals {
		in, err := s.Store.CreateIntent(model.Intent{
			Title:       pr.Title,
			Description: pr.Description,
			Eval:        pr.Eval,
			FromFactIDs: pr.FromFactIDs,
			CreatedBy:   "planner",
		})
		if err != nil {
			// One unusable row must not discard the rest of the plan; the
			// operator sees it in the response and the log.
			out.Dropped = append(out.Dropped, planner.Drop{Title: pr.Title, Reason: err.Error()})
			round.Dropped = out.Dropped
			continue
		}
		s.recordAction("intent", in.ID, in.Title)
		out.Intents = append(out.Intents, in)
		ref := plannerIntentRef{ID: in.ID, Title: in.Title, Status: string(in.Status)}
		if !dispatch {
			round.Intents = append(round.Intents, ref)
			continue
		}
		if !s.hasCapacity() {
			// Capacity ran out mid-loop (another run claimed the slot): the
			// row is registered, so the round must report it as pending.
			round.Intents = append(round.Intents, ref)
			break
		}
		runID, err := s.StartRun(in.ID)
		if err != nil {
			log.Printf("planner: 意图 %s 登记成功但派发失败：%v", in.ID, err)
			round.Intents = append(round.Intents, ref)
			continue
		}
		s.stampDispatchedBy(runID, "planner")
		ref.RunID = runID
		round.Intents = append(round.Intents, ref)
	}
	s.recordPlannerRound(round)
	return out, nil
}

// recordPlannerRound keeps the latest round for the board and appends it to the
// project's round log. Slices are replaced whole, never mutated after this
// point, so a copy is safe to read unlocked. The file write stays under the
// same lock: rounds are tiny and a torn line would lose the history.
func (s *Server) recordPlannerRound(round plannerRound) {
	s.plannerMu.Lock()
	s.plannerRound = round
	s.plannerHistory = append(s.plannerHistory, round)
	if len(s.plannerHistory) > plannerHistoryLimit {
		s.plannerHistory = s.plannerHistory[len(s.plannerHistory)-plannerHistoryLimit:]
	}
	s.appendPlannerRoundLocked(round)
	s.plannerMu.Unlock()
}

// appendPlannerRoundLocked appends one JSON line. A bare test server has no
// DataDir; there is nothing to persist there and the round still reaches the
// board from memory.
func (s *Server) appendPlannerRoundLocked(round plannerRound) {
	if s.DataDir == "" {
		return
	}
	line, err := json.Marshal(round)
	if err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(s.DataDir, plannerRoundsFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		log.Printf("planner: 规划轮落盘失败：%v", err)
		return
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		log.Printf("planner: 规划轮落盘失败：%v", err)
	}
}

// loadPlannerRounds restores the round log written by earlier processes, so a
// restart does not turn "why did it propose nothing" back into a log hunt. The
// file is best-effort: missing is a project that never planned, and a corrupt
// line is skipped (and counted) instead of failing the server.
func (s *Server) loadPlannerRounds() {
	if s == nil || s.DataDir == "" {
		return
	}
	f, err := os.Open(filepath.Join(s.DataDir, plannerRoundsFile))
	if err != nil {
		return
	}
	defer f.Close()
	rounds := make([]plannerRound, 0, plannerHistoryLimit)
	skipped := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var round plannerRound
		if err := json.Unmarshal(line, &round); err != nil || round.At == "" {
			skipped++
			continue
		}
		rounds = append(rounds, round)
	}
	if skipped > 0 {
		log.Printf("planner: %s 有 %d 行无法解析，已跳过", plannerRoundsFile, skipped)
	}
	if len(rounds) > plannerHistoryLimit {
		rounds = rounds[len(rounds)-plannerHistoryLimit:]
	}
	s.plannerMu.Lock()
	s.plannerHistory = rounds
	if len(rounds) > 0 {
		s.plannerRound = rounds[len(rounds)-1]
	}
	s.plannerMu.Unlock()
}

// plannerStatus is the board's view of the latest round. A configured planner
// with no round yet returns an empty round (At == ""), so the console can still
// offer the manual trigger. Harness sessions do not get it: the planner is an
// operator-side role.
func (s *Server) plannerStatus() *plannerRound {
	if s == nil || s.Planner == nil {
		return nil
	}
	s.plannerMu.Lock()
	defer s.plannerMu.Unlock()
	round := s.plannerRound
	return &round
}

// plannerHistoryStatus is the newest-first round log for the console. It is a
// copy: readers never see the slice grow under them.
func (s *Server) plannerHistoryStatus() []plannerRound {
	if s == nil || s.Planner == nil {
		return nil
	}
	s.plannerMu.Lock()
	defer s.plannerMu.Unlock()
	if len(s.plannerHistory) == 0 {
		return nil
	}
	out := make([]plannerRound, 0, len(s.plannerHistory))
	for i := len(s.plannerHistory) - 1; i >= 0; i-- {
		out = append(out, s.plannerHistory[i])
	}
	return out
}

// PlannerTick is the idle-capacity clock the hub drives while the project
// lives; it is the same trigger pump uses after a settlement.
func (s *Server) PlannerTick() { s.maybeAutoPlan() }

// maybeAutoPlan is the idle-capacity trigger: with a free slot, an open goal
// and nothing queued, a project that only runs one direction would leave the
// rest of its capacity unused. Cooldown and single-flight keep the cost bounded.
func (s *Server) maybeAutoPlan() {
	if s.Planner == nil || s.paused.Load() || s.deleting.Load() || s.closing.Load() {
		return
	}
	if s.Lifecycle == nil || !s.Lifecycle.HasCapacity() {
		return
	}
	if s.hasQueuedIntent() || !s.hasOpenGoal() {
		return
	}
	s.plannerMu.Lock()
	if s.plannerBusy || time.Since(s.plannerLast) < plannerCooldown {
		s.plannerMu.Unlock()
		return
	}
	s.plannerBusy = true
	s.plannerLast = time.Now()
	s.plannerMu.Unlock()
	go func() {
		defer func() {
			s.plannerMu.Lock()
			s.plannerBusy = false
			s.plannerMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), plannerTimeout)
		defer cancel()
		res, err := s.runPlanner(ctx, true, "auto")
		if err != nil {
			log.Printf("planner: 自动规划失败（下轮重试）：%v", err)
			return
		}
		log.Printf("planner: 自动规划 %d 条（%s）", len(res.Intents), res.Reason)
	}()
}

// hasQueuedIntent reports a registered direction that is not dispatched yet.
// The planner does not compete with the queue: a direction waiting for an
// explicit dispatch is a decision already waiting, not missing capacity.
func (s *Server) hasQueuedIntent() bool {
	for _, in := range s.Store.ListIntents() {
		if in.Status == model.StatusPending && in.StoppedBy == "" && in.StoppedReason == "" && in.Wait == nil {
			return true
		}
	}
	return false
}

func (s *Server) hasOpenGoal() bool {
	for _, g := range s.Store.Goals() {
		if !g.Closed && !g.Met {
			return true
		}
	}
	return false
}
