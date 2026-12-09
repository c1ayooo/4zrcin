package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	assetstore "github.com/c1ayooo/4zassets/store"
	"github.com/c1ayooo/4zrcin/internal/assetsmirror"
	shellmodel "github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/project"
)

type modelFact = shellmodel.Fact

func assetsHubFixture(t *testing.T) (*hub, *project.Project, *assetsmirror.Service) {
	t.Helper()
	m, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("Acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	lib, err := assetstore.Open(filepath.Join(t.TempDir(), "assets.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lib.Close() })
	h := &hub{mgr: m, kits: map[string]*kit{}, assets: &assetsmirror.Service{Store: lib}}
	return h, p, h.assets
}

// The first backfill reads every project ledger's host and service facts,
// writes the done marker only after the whole pass, and a second run adds
// nothing (idempotent upserts).
func TestBackfillMirrorsFactsAndMarksDone(t *testing.T) {
	h, p, svc := assetsHubFixture(t)
	if _, err := p.Store.AddFact(model2Fact("host", "10.0.0.5")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.AddFact(model2Fact("service", "10.0.0.5:8080")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.AddFact(model2Fact("vuln", "自由的漏洞标题，不是资产")); err != nil {
		t.Fatal(err)
	}
	if assetLibraryNeedsBackfill(svc) != true {
		t.Fatal("a fresh library must owe its first backfill")
	}
	facts, projects := backfillLibrary(h.mgr, svc)
	if facts != 2 || projects != 1 {
		t.Fatalf("backfill = %d facts in %d projects, want 2/1 (the vuln title is not an asset)", facts, projects)
	}
	if _, ok, _ := svc.Store.GetMeta("backfill_done"); !ok {
		t.Fatal("backfill finished without writing its done marker")
	}
	if assetLibraryNeedsBackfill(svc) {
		t.Fatal("a marked library still owes a backfill")
	}
	facts2, _ := backfillLibrary(h.mgr, svc)
	if facts2 != 2 {
		t.Fatalf("second backfill = %d, want the same facts (idempotent)", facts2)
	}
	roots, _ := svc.Store.Roots()
	if len(roots) != 1 {
		t.Fatalf("roots after two backfills = %d, want 1 (same IP, one asset)", len(roots))
	}
}

// The explicit rebuild wipes the derived library and re-runs the mirror;
// the ledgers only ever get read. A second concurrent rebuild answers busy.
func TestRebuildResetsAndRefills(t *testing.T) {
	h, p, svc := assetsHubFixture(t)
	if _, err := p.Store.AddFact(model2Fact("host", "rebuild.example.com")); err != nil {
		t.Fatal(err)
	}
	backfillLibrary(h.mgr, svc)
	_ = svc.Store.SetMeta("stale", "value")

	facts, projects, err := h.rebuildAssets(svc)
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if facts != 1 || projects != 1 {
		t.Fatalf("rebuild = %d/%d, want 1/1", facts, projects)
	}
	// The reset wiped everything, including foreign markers; the refill's own
	// marker is back.
	if _, ok, _ := svc.Store.GetMeta("stale"); ok {
		t.Fatal("Reset left a stale marker behind")
	}
	if _, ok, _ := svc.Store.GetMeta("backfill_done"); !ok {
		t.Fatal("rebuild finished without its done marker")
	}

	assetsRebuilding.Store(true)
	t.Cleanup(func() { assetsRebuilding.Store(false) })
	if _, _, err := h.rebuildAssets(svc); err == nil || !strings.Contains(err.Error(), "正在重建") {
		t.Fatalf("concurrent rebuild = %v, want the busy error", err)
	}
}

// The instance face: search with the query language (a syntax error is a 400
// with the module's own validation text), tree grouping, detail with source
// rows, and a rebuild that requires the explicit confirmation.
func TestInstanceAssetEndpoints(t *testing.T) {
	h, p, svc := assetsHubFixture(t)
	if _, err := p.Store.AddFact(model2Fact("host", "inst.example.com")); err != nil {
		t.Fatal(err)
	}
	backfillLibrary(h.mgr, svc)

	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.serveAssets(rec, req)
		return rec
	}

	rec := get(`/api/assets?expr=` + "type%3D%3D%22subdomain%22")
	if rec.Code != http.StatusOK {
		t.Fatalf("search = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Items []map[string]any `json:"items"`
		Meta  map[string]int64 `json:"meta"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if len(out.Items) != 1 || out.Meta == nil {
		t.Fatalf("search = %s", rec.Body.String())
	}

	rec = get("/api/assets?expr=coverage%3D%3Dbogus")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("broken query = %d %s, want 400 with the validation text", rec.Code, rec.Body.String())
	}

	rec = get("/api/assets/tree")
	if rec.Code != http.StatusOK {
		t.Fatalf("tree = %d %s", rec.Code, rec.Body.String())
	}

	id := int64(out.Items[0]["id"].(float64))
	rec = get("/api/assets/" + strconvFormatInt(id))
	if rec.Code != http.StatusOK {
		t.Fatalf("detail = %d %s", rec.Code, rec.Body.String())
	}
	var detail struct {
		Sources []map[string]any `json:"sources"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	if len(detail.Sources) != 1 || detail.Sources[0]["project_id"] != p.ID {
		t.Fatalf("detail sources = %+v", detail.Sources)
	}

	post := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, nil)
		rec := httptest.NewRecorder()
		h.serveAssets(rec, req)
		return rec
	}
	rec = post("/api/assets/rebuild")
	if rec.Code != http.StatusConflict {
		t.Fatalf("unconfirmed rebuild = %d %s, want 409 confirm", rec.Code, rec.Body.String())
	}
	rec = post("/api/assets/rebuild?confirm=assets")
	if rec.Code != http.StatusOK {
		t.Fatalf("confirmed rebuild = %d %s", rec.Code, rec.Body.String())
	}
}

func strconvFormatInt(v int64) string {
	return strconv.FormatInt(v, 10)
}

func model2Fact(kind, title string) modelFact {
	return modelFact{Kind: kind, Title: title, DeclaredConfidence: "observed"}
}

// A half-written index (assets present, marker missing — a crashed backfill
// or rebuild) must resume on the next start: the pass reruns, completes and
// writes its marker. Leaving it would keep a partial index until the
// operator manually rebuilt.
func TestBackfillResumesHalfWrittenIndex(t *testing.T) {
	h, p, svc := assetsHubFixture(t)
	if _, err := p.Store.AddFact(model2Fact("host", "half.example.com")); err != nil {
		t.Fatal(err)
	}
	// Simulate the crash: the pass mirrored some facts and died before
	// writing the marker (a direct mirror here, no marker afterwards).
	svc.MirrorFact(p.ID, shellmodel.Fact{ID: "f-half", Kind: "host", Title: "half.example.com", ClaimVersion: 1}, nil)
	if _, ok, _ := svc.Store.GetMeta("backfill_done"); ok {
		t.Fatal("fixture failed to leave the marker unset")
	}
	roots, _ := svc.Store.Roots()
	if len(roots) == 0 {
		t.Fatal("fixture failed to leave assets behind")
	}

	if !assetLibraryNeedsBackfill(svc) {
		t.Fatal("a half-written index (assets, no marker) must resume the backfill")
	}
	// A new project's facts land meanwhile; the resumed pass picks them up.
	p2, err := h.mgr.Create("Beta", "beta.example")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p2.Store.AddFact(model2Fact("host", "late.example.com")); err != nil {
		t.Fatal(err)
	}
	facts, projects := backfillLibrary(h.mgr, svc)
	if facts != 2 || projects != 2 {
		t.Fatalf("resumed backfill = %d facts in %d projects, want 2/2", facts, projects)
	}
	if _, ok, _ := svc.Store.GetMeta("backfill_done"); !ok {
		t.Fatal("resumed backfill finished without its marker")
	}
	if assetLibraryNeedsBackfill(svc) {
		t.Fatal("a completed backfill still reports as owed")
	}
}

// 回填与 rebuild 的 facts 计数只算真正镜像成功的事实——不可解析被跳过的、
// 镜像失败的都不计入，口径与页头的「镜像失败 N / 未镜像 N」一致。丙 4 的
// 复现：一条可解析、一条不可解析，计数必须是 1；库关掉后全部失败，计数
// 必须是 0（曾经两种都按「已镜像」计数，日志与 rebuild 返回值偏大）。
func TestBackfillCountsOnlyMirroredFacts(t *testing.T) {
	h, p, svc := assetsHubFixture(t)
	if _, err := p.Store.AddFact(model2Fact("host", "count.example.com")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.AddFact(model2Fact("host", "不 是 资 产")); err != nil {
		t.Fatal(err)
	}
	facts, projects := backfillLibrary(h.mgr, svc)
	if facts != 1 || projects != 1 {
		t.Fatalf("backfill = %d facts in %d projects, want 1/1 (the unparseable title is skipped, not counted)", facts, projects)
	}

	// 镜像失败注入：关掉库，所有 Mirror 都失败——不计入 facts，项目也不计。
	h2, p2, svc2 := assetsHubFixture(t)
	if _, err := p2.Store.AddFact(model2Fact("host", "broken.example.com")); err != nil {
		t.Fatal(err)
	}
	if err := svc2.Store.Close(); err != nil {
		t.Fatal(err)
	}
	facts2, projects2 := backfillLibrary(h2.mgr, svc2)
	if facts2 != 0 || projects2 != 0 {
		t.Fatalf("all-mirror-failed backfill = %d facts in %d projects, want 0/0", facts2, projects2)
	}
	_ = h
	_ = svc
}

// 搜索错误分型：查询写错（语法/字段校验，模块哨兵 ErrInvalidQuery）是 400
// 带原因，库本身的内部失败（这里用关库注入）是 500——操作员能改的和改不
// 了的不能共用一个状态码。丙 5 的复现：曾经两类都答 400。
func TestInstanceSearchInternalErrorIs500(t *testing.T) {
	h, p, svc := assetsHubFixture(t)
	if _, err := p.Store.AddFact(model2Fact("host", "ioerr.example.com")); err != nil {
		t.Fatal(err)
	}
	_, _ = backfillLibrary(h.mgr, svc)
	if err := svc.Store.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/assets", nil)
	rec := httptest.NewRecorder()
	h.serveAssets(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("search with a closed store = %d %s, want 500 (not a query the operator can fix)", rec.Code, rec.Body.String())
	}
}

// 实例面的 /api/assets/{id} 只接受 GET（HEAD 同 GET）：手写 switch 没有
// mux 的方法路由，曾经 POST /api/assets/5 也回详情。丙 6 的复现；assets-s4
// 条 4 补 405 的 Allow 头与 HEAD 对齐（项目面 mux 的 GET 模式自动匹配 HEAD）。
func TestInstanceDetailRejectsNonGet(t *testing.T) {
	h, p, svc := assetsHubFixture(t)
	if _, err := p.Store.AddFact(model2Fact("host", "method.example.com")); err != nil {
		t.Fatal(err)
	}
	_, _ = backfillLibrary(h.mgr, svc)
	roots, _ := svc.Store.Roots()
	if len(roots) == 0 {
		t.Fatal("fixture produced no asset")
	}
	detail := "/api/assets/" + strconvFormatInt(roots[0].ID)

	rec := httptest.NewRecorder()
	h.serveAssets(rec, httptest.NewRequest(http.MethodPost, detail, nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST detail = %d %s, want 405", rec.Code, rec.Body.String())
	}
	if allow := rec.Header().Get("Allow"); allow != "GET" {
		t.Fatalf("405 Allow = %q, want GET", allow)
	}

	// HEAD 与项目面一致：同 GET 的状态码，不是 405。
	head := httptest.NewRecorder()
	h.serveAssets(head, httptest.NewRequest(http.MethodHead, detail, nil))
	if head.Code != http.StatusOK {
		t.Fatalf("HEAD detail = %d, want 200 (parity with the project face)", head.Code)
	}

	// 字面路径的方法错配同样 405 带 Allow：搜索面只收 GET。
	post := httptest.NewRecorder()
	h.serveAssets(post, httptest.NewRequest(http.MethodPost, "/api/assets", nil))
	if post.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST search = %d %s, want 405", post.Code, post.Body.String())
	}
	if allow := post.Header().Get("Allow"); allow != "GET" {
		t.Fatalf("search 405 Allow = %q, want GET", allow)
	}
	postTree := httptest.NewRecorder()
	h.serveAssets(postTree, httptest.NewRequest(http.MethodPost, "/api/assets/tree", nil))
	if postTree.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST tree = %d, want 405", postTree.Code)
	}
	if allow := postTree.Header().Get("Allow"); allow != "GET" {
		t.Fatalf("tree 405 Allow = %q, want GET", allow)
	}
	del := httptest.NewRecorder()
	h.serveAssets(del, httptest.NewRequest(http.MethodDelete, "/api/assets/rebuild", nil))
	if del.Code != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE rebuild = %d, want 405", del.Code)
	}
	if allow := del.Header().Get("Allow"); allow != "POST" {
		t.Fatalf("rebuild 405 Allow = %q, want POST", allow)
	}
}

// 坏游标答 400 带原文（assets-s4 条 2）：游标是操作员可控的翻页输入，与
// 「查询写错了」同类。项目/参与面走同一个 IsInvalid 分支（searchAssets），
// 实例面这里验证同一规则。
func TestInstanceCorruptCursorIs400(t *testing.T) {
	h, p, svc := assetsHubFixture(t)
	for i := 0; i < 12; i++ {
		if _, err := p.Store.AddFact(model2Fact("host", fmt.Sprintf("cursor%02d.example.com", i))); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = backfillLibrary(h.mgr, svc)
	res, err := svc.Store.Search("", "type==subdomain", assetstore.SearchOptions{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if res.NextCursor == "" {
		t.Fatal("fixture produced no cursor to corrupt")
	}
	rec := httptest.NewRecorder()
	h.serveAssets(rec, httptest.NewRequest(http.MethodGet, "/api/assets?expr="+url.QueryEscape("type==subdomain")+"&cursor=!!broken!!", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("corrupt cursor = %d %s, want 400", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "游标无法解析") {
		t.Fatalf("body lost the reason: %s", rec.Body.String())
	}
}
