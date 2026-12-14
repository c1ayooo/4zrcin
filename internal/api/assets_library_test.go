package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	assetmodel "github.com/c1ayooo/4zassets/model"
	assetstore "github.com/c1ayooo/4zassets/store"
	shellmodel "github.com/c1ayooo/4zrcin/internal/model"
)

// 项目面就是库面（docs/assets.md）：查询语言搜索（带镜像计数 meta）、按根
// 资产分组的 tree、详情、单位、导出与重建都只挂在 /p/<id>/api/assets/… 下。
// 这组测试全部走 (*Server).Register 的 mux——面归属断言：路由不在，就是 404。
func TestProjectFaceCarriesTheLibraryRoutes(t *testing.T) {
	s, p, svc := assetFixture(t)
	mirrorFact(t, svc, p.ID, "host", "face.example.com", 1)

	// 搜索带 meta（镜像计数），items 带单位名（unitNames 同源）。
	rec := assetReq(t, s, http.MethodGet, "/api/assets/search?expr="+url.QueryEscape(`type=="subdomain"`), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("search = %d %s", rec.Code, rec.Body.String())
	}
	out := decodeBody(t, rec)
	if _, ok := out["items"].([]any); ok {
		if meta, ok := out["meta"].(map[string]any); !ok || meta["mirrored"] == nil {
			t.Fatalf("search response lost the mirror meta: %s", rec.Body.String())
		}
	} else {
		t.Fatalf("search response lost items: %s", rec.Body.String())
	}

	// 查询写错是 400 带模块校验原文；坏游标同型。
	if rec := assetReq(t, s, http.MethodGet, "/api/assets/search?expr=coverage%3D%3Dbogus", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("broken query = %d %s, want 400", rec.Code, rec.Body.String())
	}
	if rec := assetReq(t, s, http.MethodGet, "/api/assets/search?expr=type%3D%3Dsubdomain&cursor=!!broken!!", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("corrupt cursor = %d %s, want 400", rec.Code, rec.Body.String())
	}

	// tree 分组。
	if rec := assetReq(t, s, http.MethodGet, "/api/assets/tree", ""); rec.Code != http.StatusOK {
		t.Fatalf("tree = %d %s", rec.Code, rec.Body.String())
	}

	// 详情：本项目来源行。
	if rec := assetReq(t, s, http.MethodGet, "/api/assets/1", ""); rec.Code != http.StatusOK {
		t.Fatalf("detail = %d %s", rec.Code, rec.Body.String())
	}
	if rec := assetReq(t, s, http.MethodGet, "/api/assets/424242", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown id = %d, want 404", rec.Code)
	}

	// 方法错配由 mux 回答：详情与搜索只收 GET（HEAD 随 GET 注册，Allow 一并报出）。
	if rec := assetReq(t, s, http.MethodPost, "/api/assets/1", ""); rec.Code != http.StatusMethodNotAllowed || !strings.Contains(rec.Header().Get("Allow"), "GET") {
		t.Fatalf("POST detail = %d Allow=%q, want 405 with GET", rec.Code, rec.Header().Get("Allow"))
	}
	if rec := assetReq(t, s, http.MethodPost, "/api/assets/search", ""); rec.Code != http.StatusMethodNotAllowed || !strings.Contains(rec.Header().Get("Allow"), "GET") {
		t.Fatalf("POST search = %d Allow=%q, want 405 with GET", rec.Code, rec.Header().Get("Allow"))
	}
	if rec := assetReq(t, s, http.MethodHead, "/api/assets/1", ""); rec.Code != http.StatusOK {
		t.Fatalf("HEAD detail = %d, want 200 (mux parity)", rec.Code)
	}
	// rebuild 的路径同时命中 GET /{id} 的读面，Allow 一并报出；POST 必在。
	if rec := assetReq(t, s, http.MethodDelete, "/api/assets/rebuild", ""); rec.Code != http.StatusMethodNotAllowed || !strings.Contains(rec.Header().Get("Allow"), "POST") {
		t.Fatalf("DELETE rebuild = %d Allow=%q, want 405 with POST", rec.Code, rec.Header().Get("Allow"))
	}
}

// 单位四端点搬进项目面后的状态码契约：新建（归一化重名 409）、列表带挂靠
// 计数、在用删除 409、指派/清除与 404 分型。
func TestProjectUnitsAPI(t *testing.T) {
	s, p, svc := assetFixture(t)
	if _, err := svc.Store.Mirror(assetstore.MirrorInput{
		Entity: mustClassifyAsset(t, "10.7.0.1"),
		Source: assetstore.SourceRef{ProjectID: p.ID, FactID: "f1", AssertVer: 1},
	}); err != nil {
		t.Fatal(err)
	}

	call := func(method, path, body string) *httptest.ResponseRecorder {
		return assetReq(t, s, method, path, body)
	}

	rec := call(http.MethodPost, "/api/assets/units", `{"name":"  星澜   科技 "}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"name":"星澜 科技"`) {
		t.Fatalf("create unit = %d %s, want the normalized name", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodPost, "/api/assets/units", `{"name":"星澜 科技"}`); rec.Code != http.StatusConflict {
		t.Errorf("duplicate unit = %d, want 409", rec.Code)
	}
	if rec := call(http.MethodPost, "/api/assets/units", `{"name":"   "}`); rec.Code != http.StatusBadRequest {
		t.Errorf("blank unit = %d, want 400", rec.Code)
	}
	if rec := call(http.MethodPost, "/api/assets/1/unit", `{"unit_id":1}`); rec.Code != http.StatusOK {
		t.Errorf("assign unit = %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodGet, `/api/assets/search?expr=`, ""); !strings.Contains(rec.Body.String(), `"unit":"星澜 科技"`) {
		t.Errorf("search body lost the unit name: %s", rec.Body.String())
	}
	if _, err := svc.Store.Search("", `unit=="星澜 科技"`, assetstore.SearchOptions{}); err != nil {
		t.Errorf("unit query field: %v", err)
	}
	if rec := call(http.MethodDelete, "/api/assets/units/1", ""); rec.Code != http.StatusConflict {
		t.Errorf("delete in-use unit = %d, want 409", rec.Code)
	}
	if rec := call(http.MethodPost, "/api/assets/1/unit", `{"unit_id":0}`); rec.Code != http.StatusOK {
		t.Errorf("clear unit = %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodDelete, "/api/assets/units/1", ""); rec.Code != http.StatusOK {
		t.Errorf("delete unit = %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodDelete, "/api/assets/units/1", ""); rec.Code != http.StatusNotFound {
		t.Errorf("delete missing unit = %d, want 404", rec.Code)
	}
	if rec := call(http.MethodPost, "/api/assets/1/unit", `{"unit_id":9}`); rec.Code != http.StatusNotFound {
		t.Errorf("assign missing unit = %d, want 404", rec.Code)
	}
	if rec := call(http.MethodPost, "/api/assets/999/unit", `{"unit_id":0}`); rec.Code != http.StatusNotFound {
		t.Errorf("assign missing asset = %d, want 404", rec.Code)
	}
	if rec := call(http.MethodGet, "/api/assets/units", ""); rec.Code != http.StatusOK {
		t.Errorf("list units = %d %s", rec.Code, rec.Body.String())
	}
}

// 重建只重建本项目这一份库：确认前后 409/200，重置连外来标记一起清掉、
// 回填标记重写，facts 只算镜像成功的；并发第二次点 409 busy。
func TestProjectRebuildResetsAndRefills(t *testing.T) {
	s, p, svc := assetFixture(t)
	if _, err := p.Store.AddFact(leadedFact("host", "rebuild.example.com")); err != nil {
		t.Fatal(err)
	}
	_ = svc.Store.SetMeta("stale", "value")

	if rec := assetReq(t, s, http.MethodPost, "/api/assets/rebuild", ""); rec.Code != http.StatusConflict {
		t.Fatalf("unconfirmed rebuild = %d %s, want 409 confirm", rec.Code, rec.Body.String())
	}
	rec := assetReq(t, s, http.MethodPost, "/api/assets/rebuild?confirm=assets", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("confirmed rebuild = %d %s", rec.Code, rec.Body.String())
	}
	out := decodeBody(t, rec)
	if out["rebuilt"] != true || out["facts"].(float64) != 1 {
		t.Fatalf("rebuild body = %s, want rebuilt with 1 fact", rec.Body.String())
	}
	if _, ok, _ := svc.Store.GetMeta("stale"); ok {
		t.Fatal("Reset left a stale marker behind")
	}
	if _, ok, _ := svc.Store.GetMeta("backfill_done_v2"); !ok {
		t.Fatal("rebuild finished without its done marker")
	}

	// 并发保护：同库同时只跑一个重建。
	s.ProductState().assetsRebuilding.Store(true)
	defer s.ProductState().assetsRebuilding.Store(false)
	if rec := assetReq(t, s, http.MethodPost, "/api/assets/rebuild?confirm=assets", ""); rec.Code != http.StatusConflict {
		t.Fatalf("concurrent rebuild = %d %s, want 409 busy", rec.Code, rec.Body.String())
	}
}

// 导出走项目面：当前查询的服务行序列化成 gogo 形 JSONL，文件名带 gogo。
func TestProjectExportStreamsGogoJSONL(t *testing.T) {
	s, p, svc := assetFixture(t)
	mirrorFact(t, svc, p.ID, "service", "10.0.0.9:443", 1)
	mirrorFact(t, svc, p.ID, "host", "export.example.com", 1)

	rec := assetReq(t, s, http.MethodGet, "/api/assets/export?expr="+url.QueryEscape(`type=="service"`), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("export = %d %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/jsonl" {
		t.Fatalf("export content type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "assets-gogo.jsonl") {
		t.Fatalf("export disposition = %q", cd)
	}
	// JSONL 逐行一个对象。
	var rows []map[string]string
	for _, line := range strings.Split(strings.TrimSpace(rec.Body.String()), "\n") {
		var row map[string]string
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			t.Fatalf("export line %q is not JSON: %v", line, err)
		}
		rows = append(rows, row)
	}
	if len(rows) != 1 || rows[0]["ip"] != "10.0.0.9" || rows[0]["port"] != "443" {
		t.Fatalf("export rows = %v, want the service row only", rows)
	}
}

// 降级（库没打开）时新增的库面路由同样 503，不假装是空库。
func TestLibraryRoutesAnswer503WithoutLibrary(t *testing.T) {
	s, _ := newBindingServer(t) // 不设 AssetLibrary
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/assets/search"},
		{http.MethodGet, "/api/assets/tree"},
		{http.MethodGet, "/api/assets/units"},
		{http.MethodGet, "/api/assets/export"},
		{http.MethodPost, "/api/assets/rebuild?confirm=assets"},
		{http.MethodPost, "/api/assets/1/unit"},
		{http.MethodPost, "/api/assets/units"},
		{http.MethodDelete, "/api/assets/units/1"},
	} {
		rec := assetReq(t, s, tc.method, tc.path, "{}")
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s %s without library = %d %s, want 503", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

// 翻页游标贯通项目面搜索：库内行数超一页时给 next_cursor，坏游标 400 带原文。
func TestProjectSearchPagination(t *testing.T) {
	s, p, svc := assetFixture(t)
	for i := 0; i < 12; i++ {
		mirrorFact(t, svc, p.ID, "host", fmt.Sprintf("page%02d.example.com", i), 1)
	}
	res, err := svc.Store.Search(p.ID, "type==subdomain", assetstore.SearchOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if res.NextCursor == "" {
		t.Fatal("fixture produced no cursor")
	}
	rec := assetReq(t, s, http.MethodGet, "/api/assets/search?expr="+url.QueryEscape("type==subdomain")+"&limit=10", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("search = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Items      []map[string]any `json:"items"`
		NextCursor string           `json:"next_cursor"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 10 || out.NextCursor == "" {
		t.Fatalf("page one = %d items cursor %q", len(out.Items), out.NextCursor)
	}
}

func leadedFact(kind, title string) shellmodel.Fact {
	return shellmodel.Fact{Kind: kind, Title: title, DeclaredConfidence: "observed"}
}

func mustClassifyAsset(t *testing.T, raw string) assetmodel.Entity {
	t.Helper()
	e, err := assetstore.ClassifyRaw(raw, "")
	if err != nil {
		t.Fatalf("ClassifyRaw(%q): %v", raw, err)
	}
	return e
}
