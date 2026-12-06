package api

// Hub 实际生效的配置（docs/upstream-backlog.md 第 5 项的另一半）：宿主眼里
// 的配置视图与外部依赖连通性。排查「我改了配置但节点没生效」时，这一面和
// 文件里的值并排看。操作员专属：配置视图暴露宿主的端点与模型绑定，会话没有
// 资格读（harnessSession 一律 403）。形状在 internal/aop（protojson 原样转发），
// 这里只是接口面：拨号、鉴权、错误分层。

import (
	"errors"
	"net/http"

	"github.com/c1ayooo/4zrcin/internal/aop"
)

// HubConfigLink resolves the local host's management endpoint. ok=false means
// there is nothing to dial (no managed host, or it never came up).
type HubConfigLink func() (base, token, agent string, ok bool)

// ServeHubConfig answers GET /api/hub-config (the host's configuration view,
// relayed as proto JSON) and POST /api/hub-config/test (external-dependency
// checks against the currently effective configuration).
func ServeHubConfig(link HubConfigLink, w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "宿主配置视图属于操作员：会话不能读取宿主实际生效的配置。",
			"code":  "operator_only",
		})
		return
	}
	switch r.URL.Path {
	case "/api/hub-config":
		if r.Method != http.MethodGet {
			writeErr(w, http.StatusMethodNotAllowed, "只支持 GET")
			return
		}
	case "/api/hub-config/test":
		if r.Method != http.MethodPost {
			writeErr(w, http.StatusMethodNotAllowed, "只支持 POST")
			return
		}
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未找到该路径"})
		return
	}
	if link == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "本机没有可拨号的宿主管理端点", "code": "host_unavailable"})
		return
	}
	base, token, _, ok := link()
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "本机没有可拨号的宿主管理端点", "code": "host_unavailable"})
		return
	}
	client := aop.New(base, token)
	switch r.URL.Path {
	case "/api/hub-config":
		view, err := client.GetConfig(r.Context())
		if err != nil {
			writeHubConfigError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"config": view})
	case "/api/hub-config/test":
		checks, err := client.TestConnection(r.Context(), "", nil)
		if err != nil {
			writeHubConfigError(w, err)
			return
		}
		if checks == nil {
			checks = []aop.ConnectionCheck{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"checks": checks})
	}
}

// writeHubConfigError keeps the layers apart: no route to the host is 503, the
// host's own refusal is 502 with its verbatim message (the operator debugging
// "改了配置但没生效" needs the host's answer, not a paraphrase).
func writeHubConfigError(w http.ResponseWriter, err error) {
	var connectErr *aop.ConnectError
	if errors.As(err, &connectErr) {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "host_refused"})
		return
	}
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error(), "code": "host_unavailable"})
}

// hubConfigRoute is the Server method behind the project-mux registration; the
// hub wires HubConfigLink to the same settings-online lookup the hot apply uses.
func (s *Server) hubConfigRoute(w http.ResponseWriter, r *http.Request) {
	ServeHubConfig(s.HubConfigLink, w, r)
}
