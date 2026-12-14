package main

// The remote knowledge source's operator surface (docs/kb.md): its settings
// and the actions, mounted at /api/kb/source in hub.ServeHTTP. The sync itself
// lives in internal/kbsource; this file only decodes, orders the calls and
// reports. The check and the sync enter the same manager pass, so a concurrent
// trigger is answered with the live status instead of a second pass.

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/c1ayooo/4zrcin/internal/kbsource"
	"github.com/c1ayooo/4zrcin/internal/settings"
)

func (h *hub) requireKBSource(w http.ResponseWriter) *kbsource.Manager {
	if h.kbSource == nil || h.settings == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "知识源未配置：知识库或实例设置不可用"})
		return nil
	}
	return h.kbSource
}

// serveKBSource reads and saves the source settings. The token is write-only:
// the view says whether one is set and never echoes it.
func (h *hub) serveKBSource(w http.ResponseWriter, r *http.Request) {
	m := h.requireKBSource(w)
	if m == nil {
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, h.kbSourceView(m))
	case http.MethodPut:
		var in settings.KBSourceInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是 JSON：" + err.Error()})
			return
		}
		if err := h.settings.SetKBSource(in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, h.kbSourceView(m))
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET / PUT"})
	}
}

func (h *hub) kbSourceView(m *kbsource.Manager) map[string]any {
	return map[string]any{"settings": h.settings.KBSourceView(), "status": m.Status()}
}

// syncKBSource starts one pass for the configured ref's newest commit.
func (h *hub) syncKBSource(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "同步是一次操作员动作：用 POST 调用"})
		return
	}
	m := h.requireKBSource(w)
	if m == nil {
		return
	}
	h.startKBSourcePass(w, func() (map[string]any, error) {
		return nil, m.Sync(h.kbSourceConfig(), "")
	})
}

// cancelKBSource stops the running pass. Nothing is retried on its behalf.
func (h *hub) cancelKBSource(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "取消是一次操作员动作：用 POST 调用"})
		return
	}
	m := h.requireKBSource(w)
	if m == nil {
		return
	}
	if !m.Cancel() {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "当前没有在跑的同步", "status": m.Status()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"canceled": true, "status": m.Status()})
}

// rollbackKBSource applies the previous successful commit through the same
// validation and batch write. The two commit fields swap, so the rollback
// itself can be rolled back.
func (h *hub) rollbackKBSource(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "回退是一次操作员动作：用 POST 调用"})
		return
	}
	m := h.requireKBSource(w)
	if m == nil {
		return
	}
	h.startKBSourcePass(w, func() (map[string]any, error) {
		previous, err := m.Rollback(h.kbSourceConfig())
		if err != nil {
			return nil, err
		}
		return map[string]any{"rollback": previous}, nil
	})
}

// startKBSourcePass runs one manager start and answers it: an in-flight pass
// and a missing rollback target are operator-visible 409s, a start failure is a
// 500. A started pass answers 202 with the live status.
func (h *hub) startKBSourcePass(w http.ResponseWriter, start func() (map[string]any, error)) {
	extra, err := start()
	if err != nil {
		switch {
		case errors.Is(err, kbsource.ErrRunning):
			writeJSON(w, http.StatusConflict, map[string]any{"error": "正在同步", "status": h.kbSource.Status()})
		case errors.Is(err, kbsource.ErrNoRollback):
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "status": h.kbSource.Status()})
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		}
		return
	}
	response := map[string]any{"started": true, "status": h.kbSource.Status()}
	for key, value := range extra {
		response[key] = value
	}
	writeJSON(w, http.StatusAccepted, response)
}

func (h *hub) kbSourceConfig() kbsource.Config {
	ks := h.settings.KBSource()
	return kbsource.Config{
		Repo:     ks.Repo,
		Ref:      ks.Ref,
		Token:    ks.Token,
		Proxy:    ks.Proxy,
		Interval: h.settings.KBSourceInterval(),
	}
}
