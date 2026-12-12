package main

// IM 双向网关的实例面：配置回显/保存、测试发送与企微回调入口。
// 与 /api/notify/* 同属实例配置，登录后才能读写；企微回调自验签，走公开路径。

import (
	"encoding/json"
	"net/http"
)

func writeIMErr(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"error": message})
}

func (h *hub) serveNotifyIM(w http.ResponseWriter, r *http.Request) {
	if h.im == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "IM 网关不可用（data/notify.json 打开失败，见启动日志）"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, h.im.Payload())
	case http.MethodPut:
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeIMErr(w, http.StatusBadRequest, "请求体不是合法 JSON："+err.Error())
			return
		}
		payload, err := h.im.SetConfig(body)
		if err != nil {
			writeIMErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, payload)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 GET / PUT"})
	}
}

func (h *hub) serveNotifyIMTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 POST"})
		return
	}
	if h.im == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "IM 网关不可用"})
		return
	}
	var body struct {
		Platform string `json:"platform"`
		Chat     string `json:"chat"`
		Text     string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeIMErr(w, http.StatusBadRequest, "请求体不是合法 JSON："+err.Error())
		return
	}
	if body.Platform == "" || body.Chat == "" || body.Text == "" {
		writeIMErr(w, http.StatusBadRequest, "platform、chat、text 都不能为空")
		return
	}
	if err := h.im.Send(body.Platform, body.Chat, body.Text); err != nil {
		writeIMErr(w, http.StatusBadRequest, "测试发送失败："+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *hub) serveIMWecom(w http.ResponseWriter, r *http.Request) {
	if h.im == nil {
		writeIMErr(w, http.StatusNotFound, "企业微信接入未启用")
		return
	}
	h.im.WecomCallback(w, r)
}
