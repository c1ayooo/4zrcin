package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 操作员读到的就是宿主自己的 proto JSON 视图；本文件不重新投影字段。
func TestHubConfigRelaysTheHostView(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "GetConfig") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		// GetConfigResponse 的形状：配置视图包在 "config" 里。
		_, _ = w.Write([]byte(`{"config":{"path":"/home/op/.cyber/cyber.yaml","loaded":true,
			"llm":{"activeProfile":"main","active":{"id":"main","provider":"openai","baseUrl":"http://gw.test/v1","apiKeyConfigured":true,"model":"m-1"}}}}`))
	}))
	defer upstream.Close()

	s := &Server{}
	s.ProductState().HubConfigLink = func() (base, token, agent string, ok bool) { return upstream.URL, "tok", "local", true }
	rec := httptest.NewRecorder()
	ServeHubConfig(s.ProductState().HubConfigLink, rec, httptest.NewRequest(http.MethodGet, "/api/hub-config", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/hub-config = %d %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{"apiKeyConfigured", "baseUrl", "activeProfile", `"loaded":true`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("response lost %s: %s", want, rec.Body.String())
		}
	}
}

// 测试连接：转发的检查项带名字、通过与否、延迟与错误详情。
func TestHubConfigTestConnectionRelaysChecks(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "TestConnection") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"checks":[{"name":"llm","ok":true,"latency_ms":312,"detail":"m-1"},{"name":"gateway.office","ok":false,"error":"refused"}]}`))
	}))
	defer upstream.Close()

	s := &Server{}
	s.ProductState().HubConfigLink = func() (string, string, string, bool) { return upstream.URL, "tok", "local", true }
	rec := httptest.NewRecorder()
	ServeHubConfig(s.ProductState().HubConfigLink, rec, httptest.NewRequest(http.MethodPost, "/api/hub-config/test", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/hub-config/test = %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{`"name":"llm"`, `"ok":true`, `"latency_ms":312`, `"error":"refused"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("checks lost %s: %s", want, body)
		}
	}
}

// 没有可拨号的宿主端点：503 host_unavailable，而不是 404 或编一个空视图。
func TestHubConfigWithoutALinkIsUnavailable(t *testing.T) {
	s := &Server{}
	rec := httptest.NewRecorder()
	ServeHubConfig(s.ProductState().HubConfigLink, rec, httptest.NewRequest(http.MethodGet, "/api/hub-config", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "host_unavailable") {
		t.Fatalf("nil link = %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	ServeHubConfig(func() (string, string, string, bool) { return "", "", "", false }, rec, httptest.NewRequest(http.MethodPost, "/api/hub-config/test", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("ok=false = %d %s", rec.Code, rec.Body.String())
	}
}

// 宿主自己的拒绝按 502 原文转发：排查「改了配置但没生效」要看到宿主的话。
func TestHubConfigSurfacesTheHostRefusal(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":"failed_precondition","message":"config store is not configured"}`))
	}))
	defer upstream.Close()

	s := &Server{}
	s.ProductState().HubConfigLink = func() (string, string, string, bool) { return upstream.URL, "tok", "local", true }
	rec := httptest.NewRecorder()
	ServeHubConfig(s.ProductState().HubConfigLink, rec, httptest.NewRequest(http.MethodGet, "/api/hub-config", nil))
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "host_refused") ||
		!strings.Contains(rec.Body.String(), "config store is not configured") {
		t.Fatalf("host refusal = %d %s", rec.Code, rec.Body.String())
	}
}

// 会话身份 403：配置视图与连通性测试都是操作员专属。
func TestHubConfigForbiddenForHarnessSession(t *testing.T) {
	s := &Server{}
	s.ProductState().HubConfigLink = func() (string, string, string, bool) { return "http://unused.test", "tok", "local", true }
	req := httptest.NewRequest(http.MethodGet, "/api/hub-config", nil)
	rec := httptest.NewRecorder()
	ServeHubConfig(s.ProductState().HubConfigLink, rec, req.WithContext(WithAgentSurface(req.Context())))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "operator_only") {
		t.Fatalf("session GET = %d %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodPost, "/api/hub-config/test", nil)
	rec = httptest.NewRecorder()
	ServeHubConfig(s.ProductState().HubConfigLink, rec, req.WithContext(WithAgentSurface(req.Context())))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("session POST = %d %s", rec.Code, rec.Body.String())
	}
}
