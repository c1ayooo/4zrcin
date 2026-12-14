package main

// 4z fork-owned. The settings page's connectivity probe of a draft connection
// (the account chain's check-then-save flow). A request without a body is the
// kernel's probe of the saved effective connection (model_check.go).

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/settings"
)

// serveModelCheckDraft is POST /api/settings/check. Without a body it is
// the kernel's probe of the saved connection; with a JSON body it probes the
// operator's draft: fields the body leaves empty are filled from the stored
// record named by connection_id (its usable key included, so an edit that
// keeps the key can still be verified). Resolution failures are 4xx answers;
// probe outcomes are always 200 with ModelProbe. It never issues a request
// unless the operator asks for one.
func (h *hub) serveModelCheckDraft(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, 405, map[string]any{"error": "只支持 POST"})
		return
	}
	var body struct {
		BaseURL      string `json:"base_url"`
		APIKey       string `json:"api_key"`
		Model        string `json:"model"`
		Provider     string `json:"provider"`
		ConnectionID string `json:"connection_id"`
	}
	var data []byte
	if r.Body != nil {
		var err error
		data, err = io.ReadAll(io.LimitReader(r.Body, 64<<10))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体读取失败"})
			return
		}
	}
	if len(data) == 0 {
		// No draft at all: the kernel's probe of the saved connection.
		h.serveModelCheck(w, r)
		return
	}
	if err := json.Unmarshal(data, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是 JSON"})
		return
	}
	cand := settings.Candidate{
		BaseURL:  strings.TrimSpace(body.BaseURL),
		APIKey:   body.APIKey,
		Model:    strings.TrimSpace(body.Model),
		Provider: strings.TrimSpace(body.Provider),
	}
	if connID := strings.TrimSpace(body.ConnectionID); connID != "" {
		resolved, err := h.resolveCandidate(connID, cand)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		cand = resolved
	} else {
		if cand.BaseURL == "" && cand.Model == "" && cand.APIKey == "" {
			// Only blank fields: nothing of a draft to probe.
			h.serveModelCheck(w, r)
			return
		}
		// A brand-new record with the key left blank will inherit the effective
		// key on save (the chain-head rule), so the probe must test exactly
		// that: the draft as typed, with the effective key standing in.
		if cand.APIKey == "" && h.settings != nil {
			cand.APIKey = h.settings.Effective().APIKey
		}
	}
	if cand.BaseURL == "" || cand.Model == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "候选连接缺少接口地址或模型名称"})
		return
	}
	writeJSON(w, 200, h.checkCandidate(r.Context(), cand))
}

// resolveCandidate fills the draft's blanks from the stored record: the
// connection's fields and — when the body kept the key empty — its first
// usable key, so editing one field of an existing model record is verifiable
// without re-entering the secret. The stored key material stays inside this
// process: it only feeds the probe, never an API answer.
func (h *hub) resolveCandidate(connID string, cand settings.Candidate) (settings.Candidate, error) {
	if h.settings == nil {
		return cand, errors.New("设置存储未初始化")
	}
	route, ok := h.settings.Route()
	if !ok {
		return cand, errors.New("账号链未启用，无法按已存记录校验")
	}
	var conn *settings.Connection
	for i := range route.Connections {
		if route.Connections[i].ID == connID {
			conn = &route.Connections[i]
			break
		}
	}
	if conn == nil {
		return cand, errors.New("没有这条连接记录：" + connID)
	}
	if cand.BaseURL == "" {
		cand.BaseURL = conn.BaseURL
	}
	if cand.Model == "" {
		cand.Model = conn.Model
	}
	if cand.Provider == "" {
		cand.Provider = conn.Provider
	}
	if cand.APIKey == "" {
		for _, k := range route.Keys {
			if k.ConnectionID == connID && !k.Disabled && k.APIKey != "" {
				cand.APIKey = k.APIKey
				break
			}
		}
	}
	if cand.APIKey == "" {
		return cand, errors.New("这条记录没有已存的 Key，请填写后再校验")
	}
	return cand, nil
}

// checkCandidate probes the draft through the same two paths as the saved
// connection: the live host when it is online, the direct probe otherwise.
// The candidate key (and any stored key that fed the probe) is redacted from
// the returned error by the probe functions themselves.
func (h *hub) checkCandidate(ctx context.Context, cand settings.Candidate) settings.ModelProbe {
	if h.settings == nil {
		return settings.ModelProbe{Error: "设置存储未初始化"}
	}
	probe := aop.LLMProbe{Provider: cand.Provider, BaseURL: cand.BaseURL, APIKey: cand.APIKey, Model: cand.Model}
	if base, token, _, ok := h.settingsOnlineLink(); ok {
		answer, err := h.settings.CheckModelProbeOnline(ctx, base, token, probe)
		if err == nil {
			return answer
		}
		log.Printf("settings: 候选连接的宿主检测失败，回退自探测：%v", err)
	}
	answer := h.settings.CheckModelProbe(ctx, probe)
	answer.Source = "self"
	return answer
}
