package api

// The identity graph on the project face (docs/assets.md「全局资产图与项目挂接」):
// search / members / tree carry global_asset_id resolved from the
// instance-level graph; the same identity seen in two projects is one global
// row; sources and evidence never cross the project boundary; a rebuild
// re-points at the same global ids; a degraded boot (no graph) simply omits
// the field, and export/detail answer exactly as before.

import (
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"testing"

	assetstore "github.com/c1ayooo/4zassets/store"
	"github.com/c1ayooo/4zrcin/internal/assetsmirror"
	shellmodel "github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/project"
)

// assetGraphFixture is assetFixture with the instance-level identity graph
// attached, the way the hub wires it (openGlobalAssets → svc.Global).
func assetGraphFixture(t *testing.T) (*Server, *project.Project, *assetsmirror.Service) {
	t.Helper()
	s, p, svc := assetFixture(t)
	graphSvc, err := assetsmirror.OpenGlobal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = graphSvc.Store.Close() })
	svc.Global = graphSvc.Store
	return s, p, svc
}

func searchItems(t *testing.T, s *Server, expr string) []map[string]any {
	t.Helper()
	rec := assetReq(t, s, http.MethodGet, "/api/assets/search?expr="+url.QueryEscape(expr), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("search %q = %d %s", expr, rec.Code, rec.Body.String())
	}
	out := decodeBody(t, rec)
	items, ok := out["items"].([]any)
	if !ok {
		t.Fatalf("search response lost items: %s", rec.Body.String())
	}
	rows := make([]map[string]any, 0, len(items))
	for _, it := range items {
		rows = append(rows, it.(map[string]any))
	}
	return rows
}

func globalIDOf(t *testing.T, row map[string]any) int64 {
	t.Helper()
	v, ok := row["global_asset_id"].(float64)
	if !ok || v == 0 {
		t.Fatalf("row has no global_asset_id: %v", row)
	}
	return int64(v)
}

// 同一实体在两个项目里是同一个全局资产：项目内 id 各自独立，图里一行、两个
// 成员行，接口上的 global_asset_id 就是那一行的 id。
func TestSameIdentityAcrossProjectsSharesOneGlobalAsset(t *testing.T) {
	s, p, svc := assetGraphFixture(t)
	mirrorFact(t, svc, p.ID, "host", "10.0.0.5", 1)
	// A second project's fact on the shared graph (its own project store is
	// elsewhere — only the graph is shared).
	entity, err := assetstore.ClassifyRaw("10.0.0.5", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Global.MirrorIdentity(assetstore.MirrorInput{
		Entity: entity,
		Source: assetstore.SourceRef{ProjectID: "p2", FactID: "p2-fact", AssertVer: 1},
	}); err != nil {
		t.Fatal(err)
	}
	items := searchItems(t, s, "ip==10.0.0.5")
	if len(items) != 1 {
		t.Fatalf("search = %d rows, want the one identity", len(items))
	}
	gid := globalIDOf(t, items[0])
	ids, err := svc.Global.IDsByTypeKey([][2]string{{"ip", "10.0.0.5"}})
	if err != nil || ids[[2]string{"ip", "10.0.0.5"}] != gid {
		t.Fatalf("graph id = %v, %v; want the row the API stamped (%d)", ids, err, gid)
	}
	m1, _ := svc.Global.MemberAssets(p.ID)
	m2, _ := svc.Global.MemberAssets("p2")
	if len(m1) != 1 || len(m2) != 1 || m1[0].ID != m2[0].ID {
		t.Fatalf("graph membership = %+v / %+v, want one shared row", m1, m2)
	}
}

// 项目隔离：图上有两个项目的身份声明，本项目接口的详情只出本项目的来源与
// 证据——p2 的行与它的证据引用不出项目。
func TestProjectFaceNeverCarriesAnotherProjectsObservations(t *testing.T) {
	s, p, svc := assetGraphFixture(t)
	mirrorFact(t, svc, p.ID, "host", "10.0.0.5", 1)
	entity, err := assetstore.ClassifyRaw("10.0.0.5", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Global.MirrorIdentity(assetstore.MirrorInput{
		Entity: entity,
		Source: assetstore.SourceRef{ProjectID: "p2", FactID: "p2-fact", AssertVer: 1},
	}); err != nil {
		t.Fatal(err)
	}
	// The graph holds both projects' claims (p2's with empty evidence)…
	ids, _ := svc.Global.IDsByTypeKey([][2]string{{"ip", "10.0.0.5"}})
	graphSrcs, err := svc.Global.Sources(ids[[2]string{"ip", "10.0.0.5"}])
	if err != nil || len(graphSrcs) != 2 {
		t.Fatalf("graph sources = %+v, %v; want both projects' claims", graphSrcs, err)
	}
	// …while this project's detail lists only this project's source.
	items := searchItems(t, s, "ip==10.0.0.5")
	if len(items) != 1 {
		t.Fatalf("search leaked rows: %v", items)
	}
	rec := assetReq(t, s, http.MethodGet, "/api/assets/"+strconv.FormatInt(int64(items[0]["id"].(float64)), 10), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("detail = %d %s", rec.Code, rec.Body.String())
	}
	out := decodeBody(t, rec)
	srcs := out["sources"].([]any)
	if len(srcs) != 1 {
		t.Fatalf("detail sources = %d, want only this project's row (%s)", len(srcs), rec.Body.String())
	}
	row := srcs[0].(map[string]any)
	if row["project_id"] != p.ID {
		t.Fatalf("detail source project = %v, want %s", row["project_id"], p.ID)
	}
}

// 重建不动全局行：项目库清空重跑后，global_asset_id 指回同一行（项目内 id
// 会换，全局 id 不换）。
func TestRebuildKeepsGlobalIDsStable(t *testing.T) {
	s, p, svc := assetGraphFixture(t)
	if _, err := p.Store.AddFact(shellmodel.Fact{Kind: "host", Title: "rebuild.example.com", DeclaredConfidence: "observed"}); err != nil {
		t.Fatal(err)
	}
	if facts := svc.Backfill(p.ID, p.Store); facts != 1 {
		t.Fatalf("backfill = %d facts, want 1", facts)
	}
	items := searchItems(t, s, "domain==rebuild.example.com")
	if len(items) != 1 {
		t.Fatalf("search after backfill = %v", items)
	}
	before := globalIDOf(t, items[0])
	rec := assetReq(t, s, http.MethodPost, "/api/assets/rebuild?confirm=assets", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("rebuild = %d %s", rec.Code, rec.Body.String())
	}
	items = searchItems(t, s, "domain==rebuild.example.com")
	if len(items) != 1 {
		t.Fatalf("search after rebuild = %v", items)
	}
	if after := globalIDOf(t, items[0]); after != before {
		t.Fatalf("global id moved across rebuild: %d → %d", before, after)
	}
}

// 撤源只撤本项目：撤回 p1 的事实只翻转图里 p1 的来源行，p2 的照旧 active。
func TestWithdrawalStaysProjectScopedOnTheGraph(t *testing.T) {
	_, p, svc := assetGraphFixture(t)
	mirrorFact(t, svc, p.ID, "host", "10.0.0.7", 1)
	entity, err := assetstore.ClassifyRaw("10.0.0.7", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Global.MirrorIdentity(assetstore.MirrorInput{
		Entity: entity,
		Source: assetstore.SourceRef{ProjectID: "p2", FactID: "p2-fact", AssertVer: 1},
	}); err != nil {
		t.Fatal(err)
	}
	svc.MirrorFact(p.ID, shellmodel.Fact{ID: "f-10.0.0.7", Kind: "host", Title: "10.0.0.7", ClaimVersion: 1, RetractedAt: &retracted}, nil)
	ids, _ := svc.Global.IDsByTypeKey([][2]string{{"ip", "10.0.0.7"}})
	graphSrcs, err := svc.Global.Sources(ids[[2]string{"ip", "10.0.0.7"}])
	if err != nil || len(graphSrcs) != 2 {
		t.Fatalf("graph sources after withdrawal = %+v, %v", graphSrcs, err)
	}
	for _, src := range graphSrcs {
		want := "withdrawn"
		if src.ProjectID == "p2" {
			want = "active"
		}
		if src.Status != want {
			t.Fatalf("source %s status = %s, want %s", src.ProjectID, src.Status, want)
		}
	}
}

// 并发两个项目镜像同一实体：图里只落一行，两个成员行都在。
func TestConcurrentMirrorsShareOneGlobalRow(t *testing.T) {
	_, p, svc := assetGraphFixture(t)
	var wg sync.WaitGroup
	for _, pid := range []string{p.ID, "p2", "p3", "p4"} {
		wg.Add(1)
		go func(project string) {
			defer wg.Done()
			mirrorFact(t, svc, project, "host", "10.0.0.10", 1)
		}(pid)
	}
	wg.Wait()
	roots, err := svc.Global.Roots()
	if err != nil || len(roots) != 1 {
		t.Fatalf("graph roots = %+v, %v; want exactly one row", roots, err)
	}
	members, err := svc.Global.MemberAssets(p.ID)
	if err != nil || len(members) != 1 {
		t.Fatalf("p1 members = %+v, %v", members, err)
	}
}

// 全局库不可用（启动降级）时字段省略，其余回答原样。
func TestGlobalFieldOmittedWithoutGraph(t *testing.T) {
	s, p, svc := assetFixture(t) // no Global: the degraded boot shape
	mirrorFact(t, svc, p.ID, "host", "10.0.0.8", 1)
	items := searchItems(t, s, "ip==10.0.0.8")
	if len(items) != 1 {
		t.Fatalf("search = %v", items)
	}
	if _, ok := items[0]["global_asset_id"]; ok {
		t.Fatal("global_asset_id must be omitted without a graph")
	}
}

// 候选登记不经事实镜像：登记成功后的响应行带上 global_asset_id。
func TestRegisteredCandidateCarriesGlobalID(t *testing.T) {
	s, p, svc := assetGraphFixture(t)
	id, err := svc.Store.AddCandidate(p.ID, "probe", `{"raw":"10.0.0.9"}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Store.RecordEvaluation(p.ID, id, 1, "in scope", true, "rev"); err != nil {
		t.Fatal(err)
	}
	rec := assetReq(t, s, http.MethodPost, "/api/assets/candidates/"+strconv.Itoa(int(id))+"/register", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("register = %d %s", rec.Code, rec.Body.String())
	}
	items := searchItems(t, s, "ip==10.0.0.9")
	if len(items) != 1 {
		t.Fatalf("search after register = %v", items)
	}
	globalIDOf(t, items[0])
}

// tree 与 members 的行同样带 global_asset_id。
func TestTreeAndMembersCarryGlobalIDs(t *testing.T) {
	s, p, svc := assetGraphFixture(t)
	mirrorFact(t, svc, p.ID, "service", "10.0.0.5:8080", 1)
	rec := assetReq(t, s, http.MethodGet, "/api/assets/tree", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("tree = %d %s", rec.Code, rec.Body.String())
	}
	out := decodeBody(t, rec)
	rootList := out["roots"].([]any)
	if len(rootList) != 1 {
		t.Fatalf("tree roots = %d", len(rootList))
	}
	root := rootList[0].(map[string]any)["asset"].(map[string]any)
	if _, ok := root["global_asset_id"]; !ok {
		t.Fatalf("tree root without global_asset_id: %v", root)
	}
	kids := rootList[0].(map[string]any)["children"].([]any)
	if len(kids) == 0 {
		t.Fatal("tree lost the service child")
	}
	if _, ok := kids[0].(map[string]any)["global_asset_id"]; !ok {
		t.Fatalf("tree child without global_asset_id: %v", kids[0])
	}
	rec = assetReq(t, s, http.MethodGet, "/api/assets/members", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("members = %d %s", rec.Code, rec.Body.String())
	}
	groups := decodeBody(t, rec)["groups"].([]any)
	grp := groups[0].(map[string]any)["asset"].(map[string]any)
	if _, ok := grp["global_asset_id"]; !ok {
		t.Fatalf("members group without global_asset_id: %v", grp)
	}
}
