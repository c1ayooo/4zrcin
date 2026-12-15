package main

// The remote rule source's operator surface (docs/rules.md): its settings and
// the actions, mounted at /api/rules/source in hub.ServeHTTP. The sync itself
// lives in internal/rulesource; this file only decodes, orders the calls and
// reports. The check ("立即检查") and the sync ("立即同步") enter the same
// manager pass, so a concurrent trigger is answered with the live status
// instead of a second pass.

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/c1ayooo/4zrcin/internal/rulesource"
	"github.com/c1ayooo/4zrcin/internal/settings"
)

func (h *hub) requireRuleSource(w http.ResponseWriter) *rulesource.Manager {
	if h.ruleSource == nil || h.settings == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "规则源未配置：规则库或实例设置不可用"})
		return nil
	}
	return h.ruleSource
}

// serveRuleSource reads and saves the source settings. The token is write-only:
// the view says whether one is set and never echoes it.
func (h *hub) serveRuleSource(w http.ResponseWriter, r *http.Request) {
	m := h.requireRuleSource(w)
	if m == nil {
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, h.ruleSourceView(m))
	case http.MethodPut:
		var in settings.RuleSourceInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是 JSON：" + err.Error()})
			return
		}
		if err := h.settings.SetRuleSource(in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, h.ruleSourceView(m))
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET / PUT"})
	}
}

func (h *hub) ruleSourceView(m *rulesource.Manager) map[string]any {
	return map[string]any{"settings": h.settings.RuleSourceView(), "status": m.Status()}
}

// syncRuleSource starts one pass for the configured ref's newest commit.
func (h *hub) syncRuleSource(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "同步是一次操作员动作：用 POST 调用"})
		return
	}
	m := h.requireRuleSource(w)
	if m == nil {
		return
	}
	h.startRuleSourcePass(w, func() (map[string]any, error) {
		return nil, m.Sync(h.ruleSourceConfig(), "")
	})
}

// cancelRuleSource stops the running pass. Nothing is retried on its behalf.
func (h *hub) cancelRuleSource(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "取消是一次操作员动作：用 POST 调用"})
		return
	}
	m := h.requireRuleSource(w)
	if m == nil {
		return
	}
	if !m.Cancel() {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "当前没有在跑的同步", "status": m.Status()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"canceled": true, "status": m.Status()})
}

// rollbackRuleSource applies the previous successful commit through the same
// validation and batch write. The two commit fields swap, so the rollback
// itself can be rolled back.
func (h *hub) rollbackRuleSource(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "回退是一次操作员动作：用 POST 调用"})
		return
	}
	m := h.requireRuleSource(w)
	if m == nil {
		return
	}
	h.startRuleSourcePass(w, func() (map[string]any, error) {
		previous, err := m.Rollback(h.ruleSourceConfig())
		if err != nil {
			return nil, err
		}
		return map[string]any{"rollback": previous}, nil
	})
}

// startRuleSourcePass runs one manager start and answers it: an in-flight pass
// and a missing rollback target are operator-visible 409s, a start failure is a
// 500. A started pass answers 202 with the live status.
func (h *hub) startRuleSourcePass(w http.ResponseWriter, start func() (map[string]any, error)) {
	extra, err := start()
	if err != nil {
		switch {
		case errors.Is(err, rulesource.ErrRunning):
			writeJSON(w, http.StatusConflict, map[string]any{"error": "正在同步", "status": h.ruleSource.Status()})
		case errors.Is(err, rulesource.ErrNoRollback):
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "status": h.ruleSource.Status()})
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		}
		return
	}
	response := map[string]any{"started": true, "status": h.ruleSource.Status()}
	for key, value := range extra {
		response[key] = value
	}
	writeJSON(w, http.StatusAccepted, response)
}

func (h *hub) ruleSourceConfig() rulesource.Config {
	rs := h.settings.RuleSource()
	return rulesource.Config{
		Repo:     rs.Repo,
		Ref:      rs.Ref,
		Token:    rs.Token,
		Proxy:    rs.Proxy,
		Interval: time.Duration(rs.IntervalMinutes) * time.Minute,
	}
}
