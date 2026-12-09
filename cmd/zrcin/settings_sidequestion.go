package main

// 旁路提问次数（每个执行 run 一个预算）的实例设置面：GET/PUT /api/settings/side-question，
// 背后是 settings.json 的 side_question 段（internal/settings/sidequestion.go）。
// 写法照 serveRedlines：操作员数据原样存取，非法值整笔拒绝并带原因。

import (
	"encoding/json"
	"io"
	"net/http"
)

type sideQuestionSettingsView struct {
	Quota int `json:"per_session_quota"`
}

func sideQuestionSettingsViewOf(h *hub) sideQuestionSettingsView {
	if h.settings == nil {
		return sideQuestionSettingsView{Quota: defaultSideQuestionQuotaFallback}
	}
	return sideQuestionSettingsView{Quota: h.settings.SideQuestionQuota()}
}

// defaultSideQuestionQuotaFallback mirrors internal/settings's factory default
// for the uninitialized-store view; the store itself never returns a negative.
const defaultSideQuestionQuotaFallback = 10

func (h *hub) serveSideQuestionSettings(w http.ResponseWriter, r *http.Request) {
	if h.settings == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "实例设置不可用：设置存储未初始化"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, sideQuestionSettingsViewOf(h))
	case http.MethodPut:
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体读取失败"})
			return
		}
		var in sideQuestionSettingsView
		if err := json.Unmarshal(body, &in); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是合法 JSON：" + err.Error()})
			return
		}
		if err := h.settings.SetSideQuestionQuota(in.Quota); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, sideQuestionSettingsViewOf(h))
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET / PUT"})
	}
}
