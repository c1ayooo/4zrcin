package main

// The instance red lines face (docs/upstream-backlog.md #12): GET/PUT on
// /api/settings/redlines, backed by the fence section of settings.json.
// The config is plain operator data (command regexes, domain lists) — nothing
// is masked, and every invalid row refuses the whole save with its field
// path named.

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/c1ayooo/4zrcin/internal/settings"
	"github.com/c1ayooo/4zrcin/internal/scope"
)

// redlinesView is the console's read. Fence is nil for the unconfigured
// instance: the state where no GlobalFence extension rides a turn.
type redlinesView struct {
	Configured bool               `json:"configured"`
	Fence      *scope.FenceConfig `json:"fence"`
}

func redlinesViewOf(st *settings.Store) redlinesView {
	fence, ok := st.Fence()
	if !ok {
		return redlinesView{}
	}
	return redlinesView{Configured: true, Fence: &fence}
}

func (h *hub) serveRedlines(w http.ResponseWriter, r *http.Request) {
	if h.settings == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "实例设置不可用：设置存储未初始化"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, redlinesViewOf(h.settings))
	case http.MethodPut:
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体读取失败"})
			return
		}
		var in scope.FenceConfig
		if err := json.Unmarshal(body, &in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是合法 JSON：" + err.Error()})
			return
		}
		if err := h.settings.SetFence(in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, redlinesViewOf(h.settings))
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET / PUT"})
	}
}
