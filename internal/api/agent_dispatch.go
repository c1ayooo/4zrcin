package api

import (
	"errors"
	"net/http"

	"github.com/c1ayooo/4zrcin/internal/board"
	"github.com/c1ayooo/4zrcin/internal/lifecycle"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// agentRunIntent is the participant face's dispatch entry: an executor may
// start a queued direction it judges worth starting now, instead of finishing
// its turn and waiting for the commander's next round. It is the same admission
// path the operator and commander use (pause/close/deleting gates, project and
// instance capacity, CAS claim), plus a scope restriction that only the
// participant face needs:
//
//   - only a pending direction with no stop fields — a parked or finished
//     direction is reopened by the commander or operator, not by an executor;
//   - only an independent one: no missing/withdrawn mounted fact, and no
//     mounted fact still being produced by a running direction. Starting beside
//     live work is legal but can build on a premise that is still growing, so
//     an executor does not get that call; the commander does.
//
// Registration and dispatch stay separate: creating an intent starts nothing,
// and this route starts exactly the one named. The run row records the
// dispatching participant.
func (s *Server) agentRunIntent(w http.ResponseWriter, r *http.Request) {
	identity, ok := identityOf(r)
	if !ok || identity.IntentID == "" {
		writeErr(w, http.StatusUnauthorized, "缺少本轮协作身份")
		return
	}
	id := r.PathValue("id")
	in, ok := s.Store.GetIntent(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "没有这个意图："+id)
		return
	}
	if in.Status != model.StatusPending {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "执行者只能派发待派发（pending）的意图；" + id + " 当前是 " + in.Status + "，重开或续跑交给指挥官或操作员",
			"code":  "executor_dispatch_scope",
		})
		return
	}
	if in.StoppedBy == model.StopActorOperator {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "意图由操作员停止：派发请让操作员处理",
			"code":  "stopped_by_operator",
		})
		return
	}
	if in.StoppedBy != "" || in.StoppedReason != "" {
		reason := "上一轮运行失败"
		if in.StoppedBy != "" {
			reason = "被 " + in.StoppedBy + " 停下"
		}
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "意图带有停止字段（" + reason + "）：先由指挥官或操作员决定重试",
			"code":  "intent_stopped",
		})
		return
	}
	if !board.IndependentFor(s.Store.Snapshot(), in) {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "这条意图不是独立可派：挂载事实缺失或已撤回，或有挂载事实仍由运行中的意图产出；交给指挥官判断",
			"code":  "intent_not_independent",
		})
		return
	}
	runID, err := s.StartRun(id)
	if err != nil {
		writeDispatchRefusal(w, err)
		return
	}
	s.stampDispatchedBy(runID, identity.ParticipantID)
	writeJSON(w, http.StatusAccepted, map[string]any{
		"run_id": runID, "intent_id": id, "dispatched_by": identity.ParticipantID,
	})
}

// agentNextIntent is the pull side of the participant face: an executor with a
// free slot asks for the hottest direction it can start, instead of waiting for
// the commander's next round. It is not a scheduler — nothing here wakes on its
// own, and an empty slot stays empty until an executor calls this route
// (docs/07 §4.1).
//
// The candidate list is a read model (board.Next). Admission is still StartRun's
// per-candidate CAS, so two executors racing here do not both win: the loser's
// StartRun fails with the intent no longer pending, and the loop moves on. A
// capacity refusal ends the loop because waiting will not free a slot mid-call;
// any other refusal (paused, deleting, placement) is returned as-is.
func (s *Server) agentNextIntent(w http.ResponseWriter, r *http.Request) {
	identity, ok := identityOf(r)
	if !ok || identity.IntentID == "" {
		writeErr(w, http.StatusUnauthorized, "缺少本轮协作身份")
		return
	}
	var req struct {
		Skills  []string `json:"skills"`
		Node    string   `json:"node"`
		Exclude []string `json:"exclude"`
	}
	if !decodeOptionalJSON(w, r.Body, &req) {
		return
	}
	candidates := board.Next(s.Store.Snapshot(), board.NextFilter{
		Skills: req.Skills, Node: req.Node, Exclude: req.Exclude,
	})
	if len(candidates) == 0 {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "没有可领的待派发方向：没有独立可派的 pending 意图（或都被过滤/被并发领走）",
			"code":  "no_work",
		})
		return
	}
	for _, cand := range candidates {
		runID, err := s.StartRun(cand.ID)
		if err == nil {
			s.stampDispatchedBy(runID, identity.ParticipantID)
			writeJSON(w, http.StatusAccepted, map[string]any{
				"run_id": runID, "intent_id": cand.ID,
				"heat": cand.Heat, "dispatched_by": identity.ParticipantID,
			})
			return
		}
		var capacity *lifecycle.CapacityError
		if errors.As(err, &capacity) {
			writeDispatchRefusal(w, err)
			return
		}
		// The candidate left the pending set between the read and the CAS:
		// another worker claimed it or a human parked/stopped it. Try the next.
		if in, ok := s.Store.GetIntent(cand.ID); !ok || in.Status != model.StatusPending {
			continue
		}
		writeDispatchRefusal(w, err)
		return
	}
	writeJSON(w, http.StatusConflict, map[string]any{
		"error": "候选方向在认领时都被并发抢占，本轮没有领到；下一轮再试",
		"code":  "no_work",
	})
}
