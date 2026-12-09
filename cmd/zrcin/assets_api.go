package main

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"

	"time"

	assetquery "github.com/c1ayooo/4zassets/query"
	assetstore "github.com/c1ayooo/4zassets/store"
	"github.com/c1ayooo/4zrcin/internal/assets"
	"github.com/c1ayooo/4zrcin/internal/assetsmirror"
	"github.com/c1ayooo/4zrcin/internal/project"
)

// openAssetLibrary opens the instance asset library at <data>/assets/
// assets.db. A failure degrades to nil — the console pages answer 503, the
// facts stay untouched — never a fatal start.
func openAssetLibrary(dataDir string) (*assetsmirror.Service, bool, error) {
	dir := filepath.Join(dataDir, "assets")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, false, err
	}
	path := filepath.Join(dir, "assets.db")
	_, statErr := os.Stat(path)
	fresh := os.IsNotExist(statErr)
	store, err := assetstore.Open(path)
	if err != nil {
		return nil, false, err
	}
	return &assetsmirror.Service{Store: store}, fresh, nil
}

// assetLibraryNeedsBackfill reports whether a backfill still owes a run:
// the marker is written only after a whole backfill (or rebuild, which
// refills) finished, so "assets present, marker missing" can only be a
// half-written index left by a crashed pass — it must be resumed, and the
// idempotent Mirror upserts make the rerun harmless. Only an explicit
// rebuild's own marker (or any marker at all) stops it.
func assetLibraryNeedsBackfill(svc *assetsmirror.Service) bool {
	if svc == nil || svc.Store == nil {
		return false
	}
	if _, ok, err := svc.Store.GetMeta("backfill_done"); err != nil || ok {
		return false
	}
	return true
}

// backfillAssets reads every project ledger's host and service facts and
// mirrors them into the library. The ledgers are read-only here — the
// library is derived data, so a full re-run loses nothing.
func backfillLibrary(mgr *project.Manager, svc *assetsmirror.Service) (int, int) {
	if svc == nil {
		return 0, 0
	}
	facts, projects := 0, 0
	for _, p := range mgr.All() {
		projectFacts := 0
		for _, f := range p.Store.ListFacts("", 0) {
			if f.Kind != "host" && f.Kind != "service" {
				continue
			}
			uris := make([]string, 0, len(f.EvidenceIDs))
			for _, id := range f.EvidenceIDs {
				if e, ok := p.Store.EvidenceByID(id); ok {
					uris = append(uris, e.URI)
				}
			}
			// 只有真正镜像成功的事实才进计数：不可解析（skip）与镜像失败
			// 都不计——「N 条事实镜像进库」与 rebuild 的 facts 跟页头的
			// 镜像计数是同一个口径。
			if svc.MirrorFact(p.ID, f, uris) {
				projectFacts++
			}
		}
		if projectFacts > 0 {
			projects++
		}
		facts += projectFacts
	}
	// The marker is the crash-safety of the backfill: written only here, a
	// failed write means the next start re-runs the idempotent pass.
	if err := svc.Store.SetMeta("backfill_done", time.Now().UTC().Format(time.RFC3339)); err != nil {
		log.Printf("assets: 回填标记写入失败：%v（下次启动会重跑幂等回填）", err)
	}
	return facts, projects
}

// assetsRebuilding guards the explicit rebuild: one at a time, a second
// click answers 409.
var assetsRebuilding atomic.Bool

// rebuildAssets wipes the derived library and re-runs the backfill
// synchronously — small libraries finish in milliseconds, and a synchronous
// answer can carry the resulting counts. The ledgers are read-only.
func (h *hub) rebuildAssets(svc *assetsmirror.Service) (int, int, error) {
	if svc == nil || svc.Store == nil {
		return 0, 0, errAssetsUnavailable
	}
	if !assetsRebuilding.CompareAndSwap(false, true) {
		return 0, 0, errAssetsBusy
	}
	defer assetsRebuilding.Store(false)
	if err := svc.Store.Reset(); err != nil {
		return 0, 0, err
	}
	facts, projects := backfillLibrary(h.mgr, svc)
	return facts, projects, nil
}

type assetsError string

func (e assetsError) Error() string { return string(e) }

const (
	errAssetsUnavailable = assetsError("资产库本进程不可用")
	errAssetsBusy        = assetsError("资产库正在重建，稍后重试")
)

// serveAssets is the instance face: whole-library search in the query
// language, the grouped tree, one asset's detail with its sources, and the
// explicit rebuild. The literal paths (tree, rebuild) must match before the
// {id} pattern.
func (h *hub) serveAssets(w http.ResponseWriter, r *http.Request) {
	if h.assets == nil || h.assets.Store == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "资产库本进程不可用（打开失败已降级）；数据没有丢失，修复磁盘或权限后重启恢复"})
		return
	}
	path := r.URL.Path
	// 读面与项目面对齐（assets-s4 条 4）：Go 1.22 mux 的 GET 模式自动匹配
	// HEAD，手写 switch 也把 HEAD 视同 GET；方法错配答 405 且带 Allow，让
	// 调用方看到唯一的合法方法。
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	switch {
	case path == "/api/assets" && read:
		h.assetsSearch(w, r)
	case path == "/api/assets/units" && read:
		h.assetsUnits(w, r)
	case path == "/api/assets/units" && r.Method == http.MethodPost:
		h.assetsUnitCreate(w, r)
	case path == "/api/assets/units" && r.Method == http.MethodDelete:
		// A DELETE without an id has no target; say which method the bare
		// path actually takes.
		w.Header().Set("Allow", "GET, POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "不支持的方法"})
	case path == "/api/assets/units/" && r.Method == http.MethodDelete:
		w.Header().Set("Allow", "DELETE /api/assets/units/{id}")
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "单位 id 必须是正整数"})
	case strings.HasPrefix(path, "/api/assets/units/"):
		h.assetsUnitDelete(w, r, strings.TrimPrefix(path, "/api/assets/units/"))
	case path == "/api/assets/export" && read:
		h.assetsExport(w, r)
	case path == "/api/assets/export":
		w.Header().Set("Allow", "GET")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "不支持的方法"})
	case path == "/api/assets/tree" && read:
		h.assetsTree(w, r)
	case path == "/api/assets/rebuild" && r.Method == http.MethodPost:
		h.assetsRebuild(w, r)
	case path == "/api/assets/rebuild":
		// 字面路径先于 {id} 前缀分支：rebuild 的方法错配报它自己的 Allow。
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "不支持的方法"})
	case strings.HasPrefix(path, "/api/assets/"):
		rest := strings.TrimPrefix(path, "/api/assets/")
		if strings.HasSuffix(rest, "/unit") {
			// 归属指派是 POST 写操作：只读方法落回详情分支的 405 前先拦住。
			if r.Method != http.MethodPost {
				w.Header().Set("Allow", "POST")
				writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "不支持的方法"})
				return
			}
			h.assetsUnitAssign(w, r, strings.TrimSuffix(rest, "/unit"))
			return
		}
		// 手写 switch 没有 mux 的方法路由：详情只读，非 GET/HEAD 一律 405。
		if !read {
			w.Header().Set("Allow", "GET")
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "不支持的方法"})
			return
		}
		h.assetsDetail(w, r, rest)
	default:
		// 字面路径的方法错配（/api/assets 与 /tree 的合法方法都是 GET）。
		w.Header().Set("Allow", "GET")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "不支持的方法"})
	}
}

func (h *hub) assetsSearch(w http.ResponseWriter, r *http.Request) {
	expr := strings.TrimSpace(r.URL.Query().Get("expr"))
	if len(expr) > 4096 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "查询表达式过长（上限 4096 字符）"})
		return
	}
	limit := 50
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 && v <= 200 {
		limit = v
	}
	res, err := h.assets.Store.Search("", expr, assetstore.SearchOptions{Limit: limit, Cursor: r.URL.Query().Get("cursor")})
	if err != nil {
		// 查询写错（语法/字段校验哨兵）是 400 带原因；库本身的内部失败是
		// 500——操作员能改的和改不了的不能共用一个状态码。
		if assetquery.IsInvalid(err) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		} else {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		}
		return
	}
	items := make([]map[string]any, 0, len(res.Items))
	units := unitNames(h.assets.Store)
	for _, a := range res.Items {
		items = append(items, assetView(a, units))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items, "next_cursor": res.NextCursor,
		"meta": map[string]int64{
			"mirrored": h.assets.Mirrored(), "skipped": h.assets.Skipped(), "failed": h.assets.Failed(),
		},
	})
}

func (h *hub) assetsTree(w http.ResponseWriter, r *http.Request) {
	roots, err := h.assets.Store.Roots()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	units := unitNames(h.assets.Store)
	out := make([]map[string]any, 0, len(roots))
	for _, root := range roots {
		children, err := h.assets.Store.Children(root.ID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
			return
		}
		out = append(out, map[string]any{"asset": assetView(root, units), "children": assetViews(children, units)})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"roots": out,
		"meta": map[string]int64{
			"mirrored": h.assets.Mirrored(), "skipped": h.assets.Skipped(), "failed": h.assets.Failed(),
		},
	})
}

// unitNames loads the id → name table once per response; units are few and
// the name rides the wire so the pages never need a second lookup.
func unitNames(st *assetstore.Store) map[int64]string {
	units, err := st.Units()
	if err != nil {
		return nil
	}
	out := make(map[int64]string, len(units))
	for _, u := range units {
		out[u.ID] = u.Name
	}
	return out
}

func assetView(a assetstore.Asset, units map[int64]string) map[string]any {
	view := map[string]any{
		"id": a.ID, "type": string(a.Type), "key": a.Key, "label": a.Label,
		"parent_id": a.ParentID, "unit_id": a.UnitID, "attrs": a.Attrs,
		"first_seen": a.FirstSeen.UTC().Format("2006-01-02T15:04:05Z"),
		"last_seen":  a.LastSeen.UTC().Format("2006-01-02T15:04:05Z"),
	}
	if name, ok := units[a.UnitID]; ok {
		view["unit"] = name
	}
	return view
}

func assetViews(list []assetstore.Asset, units map[int64]string) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, a := range list {
		out = append(out, assetView(a, units))
	}
	return out
}

func (h *hub) assetsRebuild(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("confirm") != "assets" {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "重建资产库会清空派生索引并从全部项目账本重跑镜像；账本不受影响。带 ?confirm=assets 确认",
			"code":  "assets_rebuild_confirm",
		})
		return
	}
	facts, projects, err := h.rebuildAssets(h.assets)
	if err != nil {
		if err == errAssetsBusy {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "assets_rebuild_busy"})
			return
		}
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rebuilt": true, "facts": facts, "projects": projects})
}

func (h *hub) assetsDetail(w http.ResponseWriter, r *http.Request, idText string) {
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "资产 id 必须是正整数"})
		return
	}
	// 链接坏了要如实说 404，不是「无来源资产」。
	if ok, err := h.assets.Store.Exists(id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	} else if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "资产不存在"})
		return
	}
	sources, err := h.assets.Store.Sources(id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	rows := make([]map[string]any, 0, len(sources))
	for _, src := range sources {
		rows = append(rows, map[string]any{
			"project_id": src.ProjectID, "fact_id": src.FactID, "assert_ver": src.AssertVer,
			"evidence": src.Evidence, "status": src.Status,
			"observed_at": src.ObservedAt.UTC().Format("2006-01-02T15:04:05Z"),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "sources": rows})
}

// unitView is the wire shape of one unit row (store.Unit) with its count.
type unitView struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"created_at"`
	Assets    int    `json:"assets"`
}

// assetsUnits lists every unit with its direct asset count.
func (h *hub) assetsUnits(w http.ResponseWriter, r *http.Request) {
	units, err := h.assets.Store.Units()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	out := make([]unitView, 0, len(units))
	for _, u := range units {
		out = append(out, unitView{ID: u.ID, Name: u.Name, CreatedAt: u.CreatedAt, Assets: u.Assets})
	}
	writeJSON(w, http.StatusOK, map[string]any{"units": out})
}

// assetsUnitCreate adds a unit. The module's duplicate sentinel is the 409:
// a second naming is a state the operator can fix, not a server fault.
func (h *hub) assetsUnitCreate(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是合法 JSON 或超出 4KiB"})
		return
	}
	u, err := h.assets.Store.CreateUnit(in.Name)
	if err != nil {
		if errors.Is(err, assetstore.ErrUnitExists) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, unitView{ID: u.ID, Name: u.Name, CreatedAt: u.CreatedAt, Assets: u.Assets})
}

// assetsUnitDelete removes an unreferenced unit; a referenced one is 409 —
// detaching assets is the operator's explicit act, never a delete side
// effect.
func (h *hub) assetsUnitDelete(w http.ResponseWriter, r *http.Request, idText string) {
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "单位 id 必须是正整数"})
		return
	}
	err = h.assets.Store.DeleteUnit(id)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
	case errors.Is(err, assetstore.ErrUnitInUse):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
	case errors.Is(err, assetstore.ErrUnitNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
	default:
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
	}
}

// assetsUnitAssign assigns an asset to a unit; unit_id 0 clears. Missing
// asset or unit are 404 — a dangling assignment is not a writable state.
func (h *hub) assetsUnitAssign(w http.ResponseWriter, r *http.Request, idText string) {
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "资产 id 必须是正整数"})
		return
	}
	var in struct {
		UnitID int64 `json:"unit_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是合法 JSON 或超出 4KiB"})
		return
	}
	if err := h.assets.Store.SetAssetUnit(id, in.UnitID); err != nil {
		if errors.Is(err, assetstore.ErrUnitNotFound) || errors.Is(err, assetstore.ErrAssetNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "unit_id": in.UnitID})
}

// assetsExport streams the query's service rows as gogo-shaped JSONL — the
// artifact form the Hub asset panel's CSTX import accepts. The filename
// carries "gogo" so the Hub import dialog auto-recognizes the artifact type.
func (h *hub) assetsExport(w http.ResponseWriter, r *http.Request) {
	expr := strings.TrimSpace(r.URL.Query().Get("expr"))
	if len(expr) > 4096 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "查询表达式过长（上限 4096 字符）"})
		return
	}
	res, err := h.assets.Store.Search("", expr, assetstore.SearchOptions{Limit: 5000})
	if err != nil {
		if assetquery.IsInvalid(err) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		} else {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		}
		return
	}
	out, err := assets.ExportGogoJSONL(res.Items)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/jsonl")
	w.Header().Set("Content-Disposition", `attachment; filename="assets-gogo.jsonl"`)
	_, _ = w.Write(out)
}
