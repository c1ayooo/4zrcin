package main

// The route API: GET/PUT /api/llm-route (+ /reset) is the instance-level
// account-chain face, mounted like /api/settings in hub.ServeHTTP. Secrets
// never cross it — only the last-4 hint. Writes validate the whole document
// and hand the switch to the manager (async, serial); the response says what
// was queued, not what the node accepted.

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/settings"
)

// routeKeyView is one account as the console sees it.
type routeKeyView struct {
	ID           string `json:"id"`
	ConnectionID string `json:"connection_id"`
	Label        string `json:"label"`
	Hint         string `json:"hint"` // "····" + last 4; empty = no key stored
	Disabled     bool   `json:"disabled,omitempty"`
}

// routeConnectionView is one vendor.
type routeConnectionView struct {
	ID            string `json:"id"`
	Label         string `json:"label"`
	BaseURL       string `json:"base_url"`
	Provider      string `json:"provider,omitempty"`
	Model         string `json:"model"`
	ContextWindow int    `json:"context_window,omitempty"`
	MaxTokens     int    `json:"max_tokens,omitempty"`
	Disabled      bool   `json:"disabled,omitempty"`
}

// routeView is the GET /api/llm-route document: the operator's chain plus the
// manager's read state.
type routeView struct {
	Connections []routeConnectionView `json:"connections"`
	Keys        []routeKeyView        `json:"keys"`
	Pinned      string                `json:"pinned,omitempty"`
	StrictPin   bool                  `json:"strict_pin,omitempty"`
	Run         RouteRunState         `json:"run"`
	Managed     bool                  `json:"managed"` // ≥2 usable keys: the settings model half is the route's
	Current     currentView           `json:"current"`
}

type currentView struct {
	KeyID      string `json:"key_id,omitempty"`
	Label      string `json:"label,omitempty"`
	BaseURL    string `json:"base_url,omitempty"`
	Model      string `json:"model,omitempty"`
	Provider   string `json:"provider,omitempty"`
	KeyHint    string `json:"key_hint,omitempty"` // "····" + last 4; empty = no key
	Configured bool   `json:"configured"`
}

// routeWriteBody is the PUT body: the full document, secrets write-only.
// An empty api_key on a known key keeps the stored secret (the console cannot
// echo it); a brand-new key must carry one, except the very first save, whose
// chain head may adopt the effective key.
type routeWriteBody struct {
	Connections []routeConnectionView `json:"connections"`
	Keys        []struct {
		ID           string `json:"id"`
		ConnectionID string `json:"connection_id"`
		Label        string `json:"label"`
		APIKey       string `json:"api_key,omitempty"`
		Disabled     bool   `json:"disabled,omitempty"`
	} `json:"keys"`
	Pinned    string `json:"pinned,omitempty"`
	StrictPin bool   `json:"strict_pin,omitempty"`
}

func (h *hub) serveRoute(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/llm-route")
	switch {
	case r.Method == http.MethodGet && rest == "":
		h.serveRouteGet(w, r)
	case r.Method == http.MethodPut && rest == "":
		h.serveRoutePut(w, r)
	case r.Method == http.MethodPost && rest == "/reset":
		h.serveRouteReset(w, r)
	case r.Method == http.MethodPost && rest == "/readopt":
		h.serveRouteReadopt(w, r)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "GET/PUT /api/llm-route，POST /api/llm-route/reset|readopt"})
	}
}

func (h *hub) routeManaged() bool {
	return h.settings != nil && h.settings.RouteManaged()
}

func (h *hub) serveRouteGet(w http.ResponseWriter, _ *http.Request) {
	if h.settings == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "设置存储未初始化"})
		return
	}
	route, ok := h.settings.Route()
	if !ok {
		// No chain yet: the current line still names the effective connection,
		// the same sentence the managed view carries.
		writeJSON(w, http.StatusOK, routeView{Managed: false, Run: RouteRunState{}, Current: h.currentConnectionView()})
		return
	}
	v := routeView{
		Managed:   h.routeManaged(),
		Pinned:    route.Pinned,
		StrictPin: route.StrictPin,
		Run:       RouteRunState{},
		Current:   h.currentConnectionView(),
	}
	if h.route != nil {
		v.Run = h.route.Status()
	}
	for _, c := range route.Connections {
		v.Connections = append(v.Connections, routeConnectionView{
			ID: c.ID, Label: c.Label, BaseURL: c.BaseURL, Provider: c.Provider,
			Model: c.Model, ContextWindow: c.ContextWindow, MaxTokens: c.MaxTokens,
			Disabled: c.Disabled,
		})
	}
	for _, k := range route.Keys {
		v.Keys = append(v.Keys, routeKeyView{
			ID: k.ID, ConnectionID: k.ConnectionID, Label: k.Label,
			Hint: settings.KeyHint(k.APIKey), Disabled: k.Disabled,
		})
	}
	writeJSON(w, http.StatusOK, v)
}

func (h *hub) currentConnectionView() currentView {
	if h.settings == nil {
		return currentView{}
	}
	m := h.settings.Effective()
	cur := currentView{
		BaseURL: m.BaseURL, Model: m.Model, Provider: m.Provider,
		KeyHint:    settings.KeyHint(m.APIKey),
		Configured: m.Configured(),
	}
	if h.route != nil {
		cur.KeyID = h.route.CurrentKey()
		if r, ok := h.settings.Route(); ok {
			if k, found := r.Key(cur.KeyID); found {
				cur.Label = k.Label
			}
		}
	}
	return cur
}

func (h *hub) serveRoutePut(w http.ResponseWriter, r *http.Request) {
	if h.settings == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "设置存储未初始化"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体读取失败"})
		return
	}
	var in routeWriteBody
	if err := json.Unmarshal(body, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是 JSON"})
		return
	}
	route := settings.Route{Pinned: strings.TrimSpace(in.Pinned), StrictPin: in.StrictPin}
	for _, c := range in.Connections {
		route.Connections = append(route.Connections, settings.Connection{
			ID: strings.TrimSpace(c.ID), Label: strings.TrimSpace(c.Label),
			BaseURL: strings.TrimSpace(c.BaseURL), Provider: strings.TrimSpace(c.Provider),
			Model:         strings.TrimSpace(c.Model),
			ContextWindow: c.ContextWindow, MaxTokens: c.MaxTokens,
			Disabled: c.Disabled,
		})
	}
	for _, k := range in.Keys {
		route.Keys = append(route.Keys, settings.Key{
			ID: strings.TrimSpace(k.ID), ConnectionID: strings.TrimSpace(k.ConnectionID),
			Label: strings.TrimSpace(k.Label), APIKey: strings.TrimSpace(k.APIKey), Disabled: k.Disabled,
		})
	}
	before, had := h.settings.Route()
	if err := h.settings.SetRoute(route); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	saved, _ := h.settings.Route()
	view := routeView{Managed: h.routeManaged(), Pinned: saved.Pinned, Run: RouteRunState{}, Current: h.currentConnectionView()}
	if h.route != nil {
		view.Run = h.route.Status()
	}
	// The manager reconciles asynchronously: the response says the document is
	// saved and a switch is queued, never that the node accepted it. A change
	// that leaves the usable set and pin untouched (an address edit on the
	// applied connection) reports "saved" and takes the connection-edit road,
	// same as base_url edits: the manager's next reconcile finds the effective
	// connection off-chain and goes dormant until the operator re-adopts,
	// which is when the push (online apply) carries the new value.
	// applied 命名三态里的两态：saved（没有需要下发的变化）与 pending（已入队
	// 下发，节点接受与否由巡检确认）。第三态 rejected 不是保存的应答——保存
	// 总是成功，节点拒绝发生在之后，经 GET 的 run.last_error 与状态可见。
	response := map[string]any{"saved": true, "managed": view.Managed, "run": view.Run, "current": view.Current}
	applied := "saved"
	if !had {
		// First adoption: the manager must take over even when its boot-time
		// dormancy said the connection was off-chain — the operator just put
		// it on the chain explicitly.
		if h.route != nil {
			h.route.Readopt()
			applied = "pending"
		}
	} else if targetChanged(before, saved) && h.route != nil {
		h.route.RouteUpdated()
		applied = "pending"
	} else if h.route != nil && before.Pinned != saved.Pinned {
		h.route.RouteUpdated()
	}
	response["applied"] = applied
	writeJSON(w, http.StatusOK, response)
}

// targetChanged reports whether the key the manager should run may have
// changed: pin, order, or the usable set.
func targetChanged(before, after settings.Route) bool {
	if before.Pinned != after.Pinned {
		return true
	}
	return routeShapeChanged(before, after)
}

// routeShapeChanged reports whether keys, their order or their usability
// changed (a label-only edit does not need a switch).
func routeShapeChanged(before, after settings.Route) bool {
	a, b := before.UsableKeyIDs(), after.UsableKeyIDs()
	if len(a) != len(b) {
		return true
	}
	for i := range a {
		if a[i] != b[i] {
			return true
		}
	}
	return false
}

// serveRouteReadopt is POST /api/llm-route/readopt: the operator's explicit
// confirmation that a dormant chain may take over the running connection.
// It queues the same reconcile a switch uses; the response says the takeover
// was requested, never that the node accepted it (the next GET reports the
// applied key, the pending switch, or the error). Without a manager or while
// online switching is unavailable there is nothing to take over: 503/409.
func (h *hub) serveRouteReadopt(w http.ResponseWriter, _ *http.Request) {
	if h.route == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "路由未启用"})
		return
	}
	status := h.route.Status()
	if status.Precondition != "" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "在线切换不可用：" + status.Precondition})
		return
	}
	h.route.Readopt()
	writeJSON(w, http.StatusOK, map[string]any{"readopt": true, "run": h.route.Status()})
}

func (h *hub) serveRouteReset(w http.ResponseWriter, r *http.Request) {
	if h.route == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "路由未启用"})
		return
	}
	var body struct {
		KeyID        string `json:"key_id"`
		ConnectionID string `json:"connection_id"`
	}
	if r.Body != nil {
		data, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体读取失败"})
			return
		}
		if len(data) > 0 {
			if err := json.Unmarshal(data, &body); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是 JSON"})
				return
			}
		}
	}
	h.route.ResetCooldowns(strings.TrimSpace(body.KeyID), strings.TrimSpace(body.ConnectionID))
	writeJSON(w, http.StatusOK, map[string]any{"reset": true, "run": h.route.Status()})
}
