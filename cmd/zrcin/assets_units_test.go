package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	assetmodel "github.com/c1ayooo/4zassets/model"
	assetstore "github.com/c1ayooo/4zassets/store"
)

func mustClassifyAsset(t *testing.T, raw string) assetmodel.Entity {
	t.Helper()
	e, err := assetstore.ClassifyRaw(raw, "")
	if err != nil {
		t.Fatalf("ClassifyRaw(%q): %v", raw, err)
	}
	return e
}

// 复现：资产库没有单位入口——操作员无法把资产归属到子公司/部门/业务线，
// 查询语言也没有 unit 字段可筛。这组测试钉住实例面四个单位端点的状态码
// 契约与读面带出的归属字段。
func TestAssetsUnitsAPI(t *testing.T) {
	h, _, svc := assetsHubFixture(t)
	assetID, err := svc.Store.Mirror(assetstore.MirrorInput{
		Entity: mustClassifyAsset(t, "10.7.0.1"),
		Source: assetstore.SourceRef{ProjectID: "p1", FactID: "f1", AssertVer: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = assetID

	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		rec := httptest.NewRecorder()
		h.serveAssets(rec, req)
		return rec
	}

	// create + duplicate
	rec := call(http.MethodPost, "/api/assets/units", `{"name":"  星澜   科技 "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("create unit = %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"name":"星澜 科技"`) {
		t.Errorf("create unit body = %s, want the normalized name", rec.Body.String())
	}
	if rec := call(http.MethodPost, "/api/assets/units", `{"name":"星澜 科技"}`); rec.Code != http.StatusConflict {
		t.Errorf("duplicate unit = %d, want 409", rec.Code)
	}
	if rec := call(http.MethodPost, "/api/assets/units", `{"name":"   "}`); rec.Code != http.StatusBadRequest {
		t.Errorf("blank unit = %d, want 400", rec.Code)
	}

	// assign and read back with the unit attached
	if rec := call(http.MethodPost, "/api/assets/1/unit", `{"unit_id":1}`); rec.Code != http.StatusOK {
		t.Errorf("assign unit = %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(http.MethodGet, `/api/assets?expr=`, ""); !strings.Contains(rec.Body.String(), `"unit":"星澜 科技"`) {
		t.Errorf("search body lost the unit name: %s", rec.Body.String())
	}
	if _, err := svc.Store.Search("", `unit=="星澜 科技"`, assetstore.SearchOptions{}); err != nil {
		t.Errorf("unit query field: %v", err)
	}

	// delete refuses while referenced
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

// CSTX 导出的红测试见 internal/assets/export_test.go（导出属交换层，不进模块）。
