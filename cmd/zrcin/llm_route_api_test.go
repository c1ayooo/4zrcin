package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/host"
	"github.com/c1ayooo/4zrcin/internal/llmroute"
	"github.com/c1ayooo/4zrcin/internal/settings"
)

func llmrouteFailureForTest(name string) llmroute.Failure {
	switch name {
	case "auth":
		return llmroute.FailureAuth
	case "quota":
		return llmroute.FailureQuota
	case "rate":
		return llmroute.FailureRate
	}
	return llmroute.FailureConnection
}

// 工单 05 的接缝：路由接口的读、写、reset，以及 /api/settings 的托管契约。
// 管理器的行为在 llm_route_test.go；这里证明 HTTP 面的形状与拒绝语义。

func routeAPIHub(t *testing.T, r *settings.Route, withManager bool) (*hub, *settings.Store) {
	t.Helper()
	dir := t.TempDir()
	harness := filepath.Join(dir, "cyber.yaml")
	// A route-managed deployment has its running connection on the chain head:
	// the mirror the switch manager writes after every confirmed switch.
	head := "sk-aaaa-1111"
	if r != nil && len(r.Keys) > 0 && r.Keys[0].APIKey != "" {
		head = r.Keys[0].APIKey
	}
	body := "llm:\n    active_profile: main\n    providers:\n        - id: main\n          provider: openai\n          base_url: https://a.example.com/v1\n          api_key: " + head + "\n          model: model-a\n"
	if err := os.WriteFile(harness, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := settings.LoadAt(filepath.Join(dir, "settings.json"), harness)
	if err != nil {
		t.Fatal(err)
	}
	if r != nil {
		if err := st.SetRoute(*r); err != nil {
			t.Fatal(err)
		}
	}
	h := &hub{settings: st}
	if withManager && r != nil {
		h.route = newRouteManager(context.Background(), st, hubConfig{LocalHost: &host.Host{}, DataDir: dir}, &fakeRoutePusher{}, nil, nil, nil, nil)
		<-h.route.waitIdle()
	}
	return h, st
}

func routeGET(t *testing.T, h *hub) routeView {
	t.Helper()
	rec := httptest.NewRecorder()
	h.serveRoute(rec, httptest.NewRequest(http.MethodGet, "/api/llm-route", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body.String())
	}
	var v routeView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func routePUT(t *testing.T, h *hub, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.serveRoute(rec, httptest.NewRequest(http.MethodPut, "/api/llm-route", strings.NewReader(body)))
	return rec
}

func twoKeyRoute() settings.Route {
	return settings.Route{
		Connections: []settings.Connection{
			{ID: "conn-a", Label: "A 家", BaseURL: "https://a.example.com/v1", Provider: "openai", Model: "model-a"},
			{ID: "conn-b", Label: "B 家", BaseURL: "https://b.example.com/v1", Model: "model-b"},
		},
		Keys: []settings.Key{
			{ID: "a1", ConnectionID: "conn-a", Label: "A1", APIKey: "sk-aaaa-1111"},
			{ID: "b1", ConnectionID: "conn-b", Label: "B1", APIKey: "sk-bbbb-3333"},
		},
	}
}

func TestRouteGetWithoutRouteIsExplicit(t *testing.T) {
	h, _ := routeAPIHub(t, nil, false)
	v := routeGET(t, h)
	if v.Managed {
		t.Fatal("no route must not claim management")
	}
	if len(v.Keys) != 0 || len(v.Connections) != 0 {
		t.Fatalf("no-route view carries chain data: %+v", v)
	}
}

func TestRouteGetMasksSecrets(t *testing.T) {
	h, _ := routeAPIHub(t, ptrRoute(twoKeyRoute()), false)
	v := routeGET(t, h)
	if !v.Managed {
		t.Fatal("two usable keys must claim management")
	}
	if len(v.Keys) != 2 || v.Keys[0].Hint != "····1111" {
		t.Fatalf("keys = %+v", v.Keys)
	}
	rec := httptest.NewRecorder()
	h.serveRoute(rec, httptest.NewRequest(http.MethodGet, "/api/llm-route", nil))
	if strings.Contains(rec.Body.String(), "sk-aaaa-1111") || strings.Contains(rec.Body.String(), "sk-bbbb-3333") {
		t.Fatal("GET leaked a secret")
	}
}

// 写入：已知号空 Key 保留已存值，新号必须带 Key；整包校验失败给具体原因。
func TestRoutePutMergesSecretsAndRejectsInvalid(t *testing.T) {
	h, st := routeAPIHub(t, ptrRoute(twoKeyRoute()), false)
	// 改名 + 空 Key（保留）+ 新号带 Key。
	body := `{"connections":[
		{"id":"conn-a","label":"A 家","base_url":"https://a.example.com/v1","provider":"openai","model":"model-a"},
		{"id":"conn-b","label":"B 家","base_url":"https://b.example.com/v1","model":"model-b"}],
		"keys":[
		{"id":"a1","connection_id":"conn-a","label":"A1 主号"},
		{"id":"b1","connection_id":"conn-b","label":"B1"},
		{"id":"b2","connection_id":"conn-b","label":"B2","api_key":"sk-bbbb-4444"}],
		"pinned":"b2"}`
	rec := routePUT(t, h, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT = %d %s", rec.Code, rec.Body.String())
	}
	saved, ok := st.Route()
	if !ok || saved.Keys[0].APIKey != "sk-aaaa-1111" {
		t.Fatalf("kept secret lost: %+v", saved.Keys)
	}
	if saved.Pinned != "b2" || saved.Keys[2].APIKey != "sk-bbbb-4444" {
		t.Fatalf("saved = %+v", saved)
	}
	// 两个新号带同一个 Key：写入前整包拒绝（空 Key 会被合并，所以重复必须是
	// 实际带来的值才构造得出来）。
	bad := `{"connections":[
		{"id":"conn-a","label":"A 家","base_url":"https://a.example.com/v1","provider":"openai","model":"model-a"},
		{"id":"conn-b","label":"B 家","base_url":"https://b.example.com/v1","model":"model-b"}],
		"keys":[
		{"id":"a1","connection_id":"conn-a","label":"A1 主号"},
		{"id":"b1","connection_id":"conn-b","label":"B1"},
		{"id":"b2","connection_id":"conn-b","label":"B2","api_key":"sk-bbbb-4444"},
		{"id":"b3","connection_id":"conn-b","label":"B3","api_key":"sk-bbbb-4444"}]}`
	if rec = routePUT(t, h, bad); rec.Code != http.StatusBadRequest {
		t.Fatalf("duplicate secret = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "相同") {
		t.Fatalf("rejection = %s", rec.Body.String())
	}
}

func TestRouteResetNeedsManager(t *testing.T) {
	h, _ := routeAPIHub(t, ptrRoute(twoKeyRoute()), false)
	rec := httptest.NewRecorder()
	h.serveRoute(rec, httptest.NewRequest(http.MethodPost, "/api/llm-route/reset", strings.NewReader(`{}`)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("reset without manager = %d", rec.Code)
	}
}

// dormantRouteHub builds the boot shape the console sees after an out-of-band
// model edit: the harness connection is not on the chain, so the manager goes
// dormant and pushes nothing.
func dormantRouteHub(t *testing.T, preconditioned bool) (*hub, *fakeRoutePusher) {
	t.Helper()
	dir := t.TempDir()
	harness := filepath.Join(dir, "cyber.yaml")
	body := `llm:
    active_profile: main
    providers:
        - id: main
          provider: openai
          base_url: https://a.example.com/v1
          api_key: sk-external
          model: model-a
`
	if err := os.WriteFile(harness, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := settings.LoadAt(filepath.Join(dir, "settings.json"), harness)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetRoute(twoKeyRoute()); err != nil {
		t.Fatal(err)
	}
	fake := &fakeRoutePusher{}
	h := &hub{settings: st}
	cfg := hubConfig{LocalHost: &host.Host{}, DataDir: dir}
	if preconditioned {
		cfg = hubConfig{}
	}
	h.route = newRouteManager(context.Background(), st, cfg, fake, nil, nil, nil, nil)
	<-h.route.waitIdle()
	return h, fake
}

// 休眠的路由只有操作员的显式确认才能接管：POST /readopt 清掉休眠，下一次
// 巡检把链上选中的号推给宿主。没有这个入口，界面上的「重新采用」只是文案，
// 整条链在休眠期间不可切换。
func TestRouteReadoptWakesDormantChain(t *testing.T) {
	h, fake := dormantRouteHub(t, false)
	if status := h.route.Status(); status.Dormant == "" {
		t.Fatal("setup: route should be dormant")
	}
	rec := httptest.NewRecorder()
	h.serveRoute(rec, httptest.NewRequest(http.MethodPost, "/api/llm-route/readopt", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("readopt = %d %s", rec.Code, rec.Body.String())
	}
	<-h.route.waitIdle()
	if status := h.route.Status(); status.Dormant != "" {
		t.Fatalf("still dormant after readopt: %q", status.Dormant)
	}
	if got := h.route.CurrentKey(); got != "a1" {
		t.Fatalf("applied = %q, want a1", got)
	}
	pushes := fake.recorded()
	if len(pushes) != 1 || pushes[0].Model.APIKey != "sk-aaaa-1111" {
		t.Fatalf("readopt pushes = %+v", pushes)
	}
}

func TestRouteReadoptNeedsManager(t *testing.T) {
	h, _ := routeAPIHub(t, ptrRoute(twoKeyRoute()), false)
	rec := httptest.NewRecorder()
	h.serveRoute(rec, httptest.NewRequest(http.MethodPost, "/api/llm-route/readopt", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("readopt without manager = %d", rec.Code)
	}
}

// 前提不满足（--no-local-node）时没有可接管的目标：409 带原因，不能
// 回一个「已请求」让操作员以为切换在排队。
func TestRouteReadoptRejectedWhenOnlineSwitchingUnavailable(t *testing.T) {
	h, _ := dormantRouteHub(t, true)
	rec := httptest.NewRecorder()
	h.serveRoute(rec, httptest.NewRequest(http.MethodPost, "/api/llm-route/readopt", nil))
	if rec.Code != http.StatusConflict {
		t.Fatalf("readopt with precondition = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "在线切换不可用") {
		t.Fatalf("rejection = %s", rec.Body.String())
	}
}

func TestRouteResetClearsCooldown(t *testing.T) {
	h, _ := routeAPIHub(t, ptrRoute(twoKeyRoute()), true)
	if !h.route.HandleFailure("a1", llmrouteFailureForTest("auth"), "401") {
		t.Fatal("failure not owned")
	}
	if !h.route.tracker.Open("a1") {
		t.Fatal("cooldown not recorded")
	}
	rec := httptest.NewRecorder()
	h.serveRoute(rec, httptest.NewRequest(http.MethodPost, "/api/llm-route/reset", strings.NewReader(`{"key_id":"a1"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("reset = %d %s", rec.Code, rec.Body.String())
	}
	if h.route.tracker.Open("a1") {
		t.Fatal("reset did not clear the cooldown")
	}
}

// /api/settings 托管契约：多号拒改模型字段并指路；产品段照旧；单号照旧。
func TestSettingsPutRejectedWhenRouteManaged(t *testing.T) {
	h, _ := routeAPIHub(t, ptrRoute(twoKeyRoute()), false)
	rec := settingsPUT(t, h, `{"model":"another-model"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("managed model save = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "账号链") {
		t.Fatalf("rejection = %s", rec.Body.String())
	}
	// 产品段照旧可改。
	rec = settingsPUT(t, h, `{"search_tavily_key":"tv-one"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("product save = %d %s", rec.Code, rec.Body.String())
	}
}

func TestSettingsPutWorksForSingleKeyRoute(t *testing.T) {
	one := twoKeyRoute()
	one.Keys = one.Keys[:1]
	h, st := routeAPIHub(t, ptrRoute(one), false)
	rec := settingsPUT(t, h, `{"model":"model-a-2"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("single-key save = %d %s", rec.Code, rec.Body.String())
	}
	if got := st.Effective().Model; got != "model-a-2" {
		t.Fatalf("model = %q", got)
	}
}

func ptrRoute(r settings.Route) *settings.Route { return &r }
