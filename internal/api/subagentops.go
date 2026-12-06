package api

// The subagent-ops face: what a run's harness session spawned, and stopping
// one of those children.
//
// Listing follows the run-scoped native-session reads (session_rpc.go): the
// run locates the parent session and its node, and a participant may read its
// own run's record. Stopping is different in kind — it reaches into a live
// turn and cancels work — so it is operator-only, answered 403 to a harness
// session like the other supervision surfaces. Stopping the parent run still
// cancels its subagents; that is the host's own behavior and needs no extra
// handling here.

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/model"
)

type subagentView struct {
	SessionID string `json:"session_id"`
	Label     string `json:"label,omitempty"`
	Type      string `json:"type,omitempty"`
	Mode      string `json:"mode,omitempty"`
	StartedAt string `json:"started_at,omitempty"`
	Status    string `json:"status,omitempty"`
}

// runSubagents is GET /api/runs/{id}/subagents: the live native subagents of
// the run's harness session. The node's own answer (an empty list) is the
// truth; a failed host read says so instead of reading as "no subagents".
func (s *Server) runSubagents(w http.ResponseWriter, r *http.Request) {
	run, ok := s.runNativeSession(w, r)
	if !ok {
		return
	}
	parent := run.SessionID
	instances, err := s.stopSubagentOnHost(r.Context(), run, parent, "", false)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error": "读取子会话失败：" + s.redactSecrets(err.Error()),
			"code":  "subagent_read_failed",
		})
		return
	}
	views := make([]subagentView, 0, len(instances))
	for _, instance := range instances {
		view := subagentView{
			SessionID: instance.SessionID, Label: instance.Label, Type: instance.Type,
			Mode: instance.Mode, Status: instance.Status,
		}
		if !instance.StartedAt.IsZero() {
			view.StartedAt = instance.StartedAt.UTC().Format(time.RFC3339)
		}
		views = append(views, view)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"run_id":     run.ID,
		"session_id": parent,
		"instances":  views,
		"source":     "aop.4zsubagentops.List",
	})
}

// runSubagentStop is POST /api/runs/{id}/subagents/{sid}/stop. The target is
// named by its own session id in the path; the parent session comes from the
// run row, so a caller cannot scope a kill at somebody else's session.
func (s *Server) runSubagentStop(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "停止子会话属于操作员的监督动作：会话不能停掉自己派出的子会话。",
			"code":  "operator_only",
		})
		return
	}
	target := strings.TrimSpace(r.PathValue("sid"))
	if target == "" {
		writeErr(w, http.StatusBadRequest, "缺少子会话 id")
		return
	}
	run, ok := s.runNativeSession(w, r)
	if !ok {
		return
	}
	if _, err := s.stopSubagentOnHost(r.Context(), run, run.SessionID, target, true); err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "节点拒绝停止该子会话：" + s.redactSecrets(err.Error()),
			"code":  "subagent_stop_refused",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"stopped":             true,
		"run_id":              run.ID,
		"parent_session_id":   run.SessionID,
		"subagent_session_id": target,
		"source":              "aop.4zsubagentops.Kill",
	})
}

// stopSubagentOnHost is the single host path for both endpoints. With stop
// set it performs the Kill; otherwise it only lists. The run row decides the
// node: a vanished node must fail with a reason, never run elsewhere.
func (s *Server) stopSubagentOnHost(ctx context.Context, run model.Run, parent, target string, stop bool) ([]aop.SubagentInstance, error) {
	base, token, _, ok := s.hostForNode(run.Node)
	if !ok {
		return nil, errNoHostLink
	}
	ctx, cancel := context.WithTimeout(ctx, hostReadTimeout)
	defer cancel()
	conn, err := aop.New(base, token).Dial(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if stop {
		if err := conn.StopSubagent(ctx, parent, target); err != nil {
			return nil, err
		}
		return nil, nil
	}
	return conn.Subagents(ctx, parent)
}
