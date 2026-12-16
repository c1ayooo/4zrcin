package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	assetquery "github.com/c1ayooo/4zassets/query"
	assetstore "github.com/c1ayooo/4zassets/store"
	"github.com/c1ayooo/4zrcin/internal/assets"
)

// memberLimit caps one members listing: the view groups by root asset, and a
// project's membership beyond this needs the query language, not a longer
// page.
const memberLimit = 500

// assetJSON is the wire shape of one stored entity (store.Asset flattened).
type assetJSON struct {
	ID        int64          `json:"id"`
	Type      string         `json:"type"`
	Key       string         `json:"key"`
	Label     string         `json:"label"`
	ParentID  int64          `json:"parent_id"`
	Attrs     map[string]any `json:"attrs,omitempty"`
	FirstSeen string         `json:"first_seen"`
	LastSeen  string         `json:"last_seen"`
	// Honeypot marks an asset the ledger's derived notes scored as a
	// honeypot hit; carried so the page keeps the old list's badge.
	Honeypot *honeypotView `json:"honeypot,omitempty"`
	// Coverage is the project-scoped three-state; omitted on search rows,
	// where the query language carries the filtering instead.
	Coverage string `json:"coverage,omitempty"`
	// UnitID 与 Unit 是操作员定义的归属；Unit 省略即未归属。
	UnitID int64  `json:"unit_id"`
	Unit   string `json:"unit,omitempty"`
	// GlobalAssetID is this identity's row in the instance-level identity
	// graph (docs/assets.md「全局资产图与项目挂接」): the same IP / domain / …
	// seen in two projects resolves to the same id there. 0（省略）when the
	// graph did not open at boot or the lookup failed — everything else
	// answers as before.
	GlobalAssetID int64 `json:"global_asset_id,omitempty"`
}

// globalIDLookup batch-resolves the rows' identities in the identity graph.
// nil means "omit the field": the graph may be absent (open failure degraded
// the boot) or the lookup failed — both are degraded reads, not errors.
func (s *Server) globalIDLookup(items []assetstore.Asset) map[[2]string]int64 {
	lib := s.ProductState().AssetLibrary
	if lib == nil || lib.Global == nil || len(items) == 0 {
		return nil
	}
	pairs := make([][2]string, 0, len(items))
	for _, a := range items {
		pairs = append(pairs, [2]string{string(a.Type), a.Key})
	}
	ids, err := lib.Global.IDsByTypeKey(pairs)
	if err != nil {
		log.Printf("assets: 全局身份解析失败（本响应省略 global_asset_id）：%v", err)
		return nil
	}
	return ids
}

func toAssetJSON(a assetstore.Asset, coverage assetstore.CoverageState, units map[int64]string, globalIDs map[[2]string]int64) assetJSON {
	out := assetJSON{
		ID: a.ID, Type: string(a.Type), Key: a.Key, Label: a.Label, ParentID: a.ParentID,
		Attrs: a.Attrs, FirstSeen: formatAssetTime(a.FirstSeen), LastSeen: formatAssetTime(a.LastSeen),
		Coverage: string(coverage), UnitID: a.UnitID,
		GlobalAssetID: globalIDs[[2]string{string(a.Type), a.Key}],
	}
	if name, ok := units[a.UnitID]; ok {
		out.Unit = name
	}
	return out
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

func formatAssetTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

// requireLibrary answers 503 when this process opened without a library: a
// degraded start must say so instead of serving empty answers that read as
// "no assets".
func (s *Server) requireLibrary(w http.ResponseWriter) bool {
	if s.ProductState().AssetLibrary == nil || s.ProductState().AssetLibrary.Store == nil {
		writeErr(w, http.StatusServiceUnavailable, "资产库本进程不可用（打开失败已降级）；数据没有丢失，修复磁盘或权限后重启恢复")
		return false
	}
	return true
}

// searchQuery reads the query-language expression with a length cap: the
// executor is parameterized SQL, so the cap bounds the request, not the
// safety.
const maxAssetExprLen = 4096

func assetExpr(w http.ResponseWriter, r *http.Request) (string, bool) {
	expr := strings.TrimSpace(r.URL.Query().Get("expr"))
	if len(expr) > maxAssetExprLen {
		writeErr(w, http.StatusBadRequest, "查询表达式过长（上限 4096 字符）")
		return "", false
	}
	return expr, true
}

func assetPage(r *http.Request) assetstore.SearchOptions {
	opts := assetstore.SearchOptions{Limit: defaultAssetSearchLimit}
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 && v <= 200 {
		opts.Limit = v
	}
	opts.Cursor = r.URL.Query().Get("cursor")
	return opts
}

const defaultAssetSearchLimit = 50

// searchAssets runs one page of the query language over this project's
// library. A syntax or field error surfaces the module's own validation text
// — the operator sees which field the query got wrong, not a stripped
// message. The mirror meta rides along (the merged library page's header
// counts), the same shape the old instance face answered with.
func (s *Server) searchAssets(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	expr, ok := assetExpr(w, r)
	if !ok {
		return
	}
	res, err := s.ProductState().AssetLibrary.Store.Search(s.Project.ID, expr, assetPage(r))
	if err != nil {
		// 查询写错（语法/字段校验哨兵）是 400 带原因；库内部的失败是 500
		// ——操作员能改的和改不了的不能共用一个状态码。
		if errors.Is(err, assetquery.ErrInvalidQuery) {
			writeErr(w, http.StatusBadRequest, err.Error())
		} else {
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	units := unitNames(s.ProductState().AssetLibrary.Store)
	gids := s.globalIDLookup(res.Items)
	items := make([]assetJSON, 0, len(res.Items))
	for _, a := range res.Items {
		items = append(items, toAssetJSON(a, "", units, gids))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": items, "next_cursor": res.NextCursor,
		"meta": map[string]int64{
			"mirrored": s.ProductState().AssetLibrary.Mirrored(), "skipped": s.ProductState().AssetLibrary.Skipped(), "failed": s.ProductState().AssetLibrary.Failed(),
		},
	})
}

// assetDetail lists one asset with its source rows. Sources carry project ids
// in the shared schema, but this store only ever holds this project's rows
// (docs/assets.md)：来源行原样返回，无需再筛。
func (s *Server) assetDetail(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "资产 id 必须是正整数")
		return
	}
	// 链接坏了要如实说 404，不是「无来源资产」。
	if ok, err := s.ProductState().AssetLibrary.Store.Exists(id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	} else if !ok {
		writeErr(w, http.StatusNotFound, "资产不存在")
		return
	}
	sources, err := s.ProductState().AssetLibrary.Store.Sources(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := struct {
		ID      int64             `json:"id"`
		Sources []assetSourceJSON `json:"sources"`
	}{ID: id, Sources: []assetSourceJSON{}}
	for _, src := range sources {
		out.Sources = append(out.Sources, assetSourceJSON{
			ProjectID: src.ProjectID, FactID: src.FactID, AssertVer: src.AssertVer,
			Evidence: src.Evidence, Status: src.Status, ObservedAt: formatAssetTime(src.ObservedAt),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

type assetSourceJSON struct {
	ProjectID  string   `json:"project_id"`
	FactID     string   `json:"fact_id"`
	AssertVer  int64    `json:"assert_ver"`
	Evidence   []string `json:"evidence"`
	Status     string   `json:"status"`
	ObservedAt string   `json:"observed_at"`
}

// assetGroups walks a member set up to its roots and groups children under
// them. Parents of members are members themselves (Mirror writes the whole
// chain into membership), so the walk closes inside the set.
func assetGroups(items []assetstore.Asset, coverage map[int64]assetstore.CoverageState, honeypot map[int64]*honeypotView, units map[int64]string, globalIDs map[[2]string]int64) []map[string]any {
	byID := make(map[int64]assetstore.Asset, len(items))
	children := make(map[int64][]assetstore.Asset, len(items))
	for _, a := range items {
		byID[a.ID] = a
	}
	var roots []assetstore.Asset
	for _, a := range items {
		if a.ParentID == 0 {
			roots = append(roots, a)
			continue
		}
		children[a.ParentID] = append(children[a.ParentID], a)
	}
	out := make([]map[string]any, 0, len(roots))
	for _, root := range roots {
		rootJSON := toAssetJSON(root, coverage[root.ID], units, globalIDs)
		if hp := honeypot[root.ID]; hp != nil {
			rootJSON.Honeypot = hp
		}
		grp := map[string]any{"asset": rootJSON}
		kids := children[root.ID]
		list := make([]assetJSON, 0, len(kids))
		for _, k := range kids {
			kid := toAssetJSON(k, coverage[k.ID], units, globalIDs)
			if hp := honeypot[k.ID]; hp != nil {
				kid.Honeypot = hp
			}
			list = append(list, kid)
		}
		grp["children"] = list
		out = append(out, grp)
	}
	return out
}

// listAssetMembers is the project face: membership grouped by root asset
// with the three-state coverage, plus the counts the header meta renders
// (已测 N / 范围内 M).
func (s *Server) listAssetMembers(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	coverage, err := s.ProductState().AssetLibrary.Store.Coverage(s.Project.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	res, err := s.ProductState().AssetLibrary.Store.Search(s.Project.ID, "", assetstore.SearchOptions{Limit: memberLimit})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	byID := make(map[int64]assetstore.CoverageState, len(coverage.Assets))
	for _, ac := range coverage.Assets {
		byID[ac.AssetID] = ac.State
	}
	items := make([]assetstore.Asset, 0, len(res.Items))
	for _, a := range res.Items {
		items = append(items, a)
	}
	// The honeypot badge rides the same join the old host list used (the
	// ledger's derived notes), shared through pickHoneypotView — one copy of
	// the logic, not two.
	hitByTarget, hitByHost := s.honeypotHits()
	host := func(a assetstore.Asset) string {
		if ip, ok := a.Attrs["ip"].(string); ok && ip != "" {
			return ip
		}
		if domain, ok := a.Attrs["domain"].(string); ok && domain != "" {
			return domain
		}
		return a.Label
	}
	honeypotOf := map[int64]*honeypotView{}
	for _, a := range items {
		if hp := pickHoneypotView(hitByTarget, hitByHost, host(a), ""); hp != nil {
			honeypotOf[a.ID] = hp
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"groups": assetGroups(items, byID, honeypotOf, unitNames(s.ProductState().AssetLibrary.Store), s.globalIDLookup(items)),
		"coverage": map[string]int64{
			"tested": coverage.Tested, "untested": coverage.Untested, "outside": coverage.Outside,
		},
		// 镜像计数与搜索/tree 响应同源（本项目自己的库）：页头「未镜像 /
		// 镜像失败」从成员视图读数，不必再发一次查询。
		"meta": map[string]int64{
			"mirrored": s.ProductState().AssetLibrary.Mirrored(), "skipped": s.ProductState().AssetLibrary.Skipped(), "failed": s.ProductState().AssetLibrary.Failed(),
		},
		// 与 memberLimit 同源：读到的行数顶满上限即视为截断，界面据此提示
		// 「用查询语言看其余」。
		"truncated": len(res.Items) >= memberLimit,
	})
}

// candidateJSON is the wire shape of one candidate row.
type candidateJSON struct {
	ID          int64                  `json:"id"`
	Origin      string                 `json:"origin"`
	Raw         json.RawMessage        `json:"raw"`
	Status      string                 `json:"status"`
	Priority    int64                  `json:"priority"`
	Reason      string                 `json:"reason,omitempty"`
	Enqueued    bool                   `json:"enqueued"`
	Evaluator   string                 `json:"evaluator,omitempty"`
	EvaluatedAt string                 `json:"evaluated_at,omitempty"`
	ReviewHits  []assetstore.ReviewHit `json:"review_hits"`
}

func toCandidateJSON(c assetstore.Candidate) candidateJSON {
	out := candidateJSON{
		ID: c.ID, Origin: c.Origin, Status: string(c.Status), Priority: c.Priority,
		Reason: c.Reason, Enqueued: c.Enqueued, Evaluator: c.Evaluator, ReviewHits: c.ReviewHits,
	}
	if len(c.ReviewHits) == 0 {
		out.ReviewHits = []assetstore.ReviewHit{}
	}
	if !c.EvaluatedAt.IsZero() {
		out.EvaluatedAt = c.EvaluatedAt.UTC().Format(time.RFC3339)
	}
	out.Raw = json.RawMessage(c.Raw)
	return out
}

// listAssetCandidates answers the project face and the participant face;
// a candidate carrying unhandled review hits is the 待确认 state — the list
// shows it directly, no second lookup.
func (s *Server) listAssetCandidates(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	status := assetstore.CandidateStatus(r.URL.Query().Get("status"))
	cands, err := s.ProductState().AssetLibrary.Store.ListCandidates(s.Project.ID, status)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]candidateJSON, 0, len(cands))
	for _, c := range cands {
		out = append(out, toCandidateJSON(c))
	}
	writeJSON(w, http.StatusOK, map[string]any{"candidates": out})
}

// evaluationRequest is the executor's program-consumed verdict for one
// candidate: priority, why, and whether to queue it for work.
type evaluationRequest struct {
	Priority int64  `json:"priority"`
	Reason   string `json:"reason"`
	Enqueued bool   `json:"enqueued"`
}

func (s *Server) evaluateAssetCandidate(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "候选 id 必须是正整数")
		return
	}
	var in evaluationRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON 或超出 16KiB")
		return
	}
	if err := s.ProductState().AssetLibrary.Store.RecordEvaluation(s.Project.ID, id, in.Priority, strings.TrimSpace(in.Reason), in.Enqueued, s.evaluatorOf(r)); err != nil {
		// 存储内部失败（磁盘/数据库）先于业务分型：故障不是「候选不存在」，
		// 答 500 让操作员看到「改不了」而不是去改 id（assets-s4 条 1）。
		if errors.Is(err, assetstore.ErrStorage) {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		// 本项目里存在但状态不允许是 409（操作员能行动）；id 不在本项目
		// （不存在或属于别的项目，两种不可区分）是 404。
		if errors.Is(err, assetstore.ErrCandidateSettled) {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "evaluated"})
}

// evaluatorOf names who judged: the participant identity on the agent face,
// "operator" on the project face.
func (s *Server) evaluatorOf(r *http.Request) string {
	if id, ok := identityOf(r); ok {
		return string(id.ParticipantID)
	}
	return "operator"
}

// registerResponse carries what the review did: checked surfaces, recorded
// rows, the hits that need a human, and the ones a confirmed registration
// endorsed.
type registerResponse struct {
	Status  string   `json:"status"`
	Checked []string `json:"checked"`
	// Error 是前端错误提取位读的那句话（lib/api.ts 只取 body 的 error 字段）：
	// 403 的 rejected 是失败原因的唯一载体，结构化列表之外必须带一句可读的
	// 摘要——实体、判定与规则原文照带，不改写。
	Error      string                 `json:"error,omitempty"`
	Recorded   []scopeDecision        `json:"recorded"`
	Pending    []scopeDecision        `json:"pending,omitempty"`
	Rejected   []scopeDecision        `json:"rejected,omitempty"`
	ReviewHits []assetstore.ReviewHit `json:"review_hits,omitempty"`
}

// registerAssetCandidate runs the store's chain walk through the review. A
// review verdict without the operator's confirmation answers 202 with the
// structured hits (the candidate stays evaluated — that IS the 待确认
// state); a block answers 403; a confirmed re-send endorses the review rows
// and only blocks still reject.
func (s *Server) registerAssetCandidate(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "候选 id 必须是正整数")
		return
	}
	confirm := r.URL.Query().Get("confirm") == "1"
	review := s.newAssetReview()
	reviewHit := func(d scopeDecision) assetstore.ReviewHit {
		return assetstore.ReviewHit{Type: string(d.Type), Key: d.Key, Rule: d.Rule, Verdict: string(d.Action)}
	}
	recorded := []scopeDecision{}
	pending := []scopeDecision{}
	rejected := []scopeDecision{}
	admit := newAssetRegisterAdmit(review, confirm, &recorded, &pending, &rejected)
	if err := s.ProductState().AssetLibrary.Store.Register(s.Project.ID, id, admit); err != nil {
		switch {
		case errors.Is(err, assetstore.ErrStorage):
			// 存储内部失败先于业务分型（同 evaluate）：登记的默认出口是
			// 400「这条请求的问题」，故障不是请求的问题，答 500。
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		case errors.Is(err, errScopeNeedsReview):
			hits := make([]assetstore.ReviewHit, 0, len(pending))
			for _, d := range pending {
				hits = append(hits, reviewHit(d))
			}
			if err := s.ProductState().AssetLibrary.Store.SetReviewHits(id, hits); err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			// 背书前的 202 也带 recorded：链上先命中 record 行再撞 review 行
			// 时，操作员在待确认清单旁能看到哪些行已被规则记下。
			writeJSON(w, http.StatusAccepted, registerResponse{
				Status: "evaluated", Checked: review.checked, Recorded: recorded,
				Pending: pending, ReviewHits: hits,
			})
		case errors.Is(err, errScopeBlock):
			// 403 的一句话摘要：实体、判定与规则原文照带（decision 里已有），
			// 让操作员不用拼结构化列表就知道撞了哪条、该改范围还是放弃。
			parts := make([]string, 0, len(rejected))
			for _, d := range rejected {
				parts = append(parts, fmt.Sprintf("%s %s（%s）", d.Type, d.Key, d.Reason))
			}
			writeJSON(w, http.StatusForbidden, registerResponse{
				Status: "evaluated", Checked: review.checked, Recorded: recorded,
				Rejected: rejected,
				Error:    "登记被范围判定拦截：" + strings.Join(parts, "；"),
			})
		case errors.Is(err, assetstore.ErrCandidateNotEvaluated), errors.Is(err, assetstore.ErrCandidateSettled):
			// 本项目里存在但状态不允许（未评估/已登记/已放弃/并发变化）。
			writeErr(w, http.StatusConflict, err.Error())
		case errors.Is(err, assetstore.ErrCandidateNotFound):
			writeErr(w, http.StatusNotFound, err.Error())
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	// 登记的链不经事实镜像：登记成功后把本项目的成员重新投影进全局身份图
	//（幂等，覆盖刚登记的候选链），失败只记日志，下次挂载补齐。(4z)
	if _, err := s.ProductState().AssetLibrary.LinkGlobal(s.Project.ID); err != nil {
		log.Printf("assets: 项目 %s 登记候选 %d 后链接全局图失败（下次挂载补齐）：%v", s.Project.ID, id, err)
	}
	writeJSON(w, http.StatusOK, registerResponse{Status: "registered", Checked: review.checked, Recorded: recorded})
}

// dropAssetCandidate is the operator's 放弃: a pending or evaluated
// candidate stops here, its unhandled review hits clear with it.
func (s *Server) dropAssetCandidate(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "候选 id 必须是正整数")
		return
	}
	if err := s.ProductState().AssetLibrary.Store.Drop(s.Project.ID, id); err != nil {
		if errors.Is(err, assetstore.ErrCandidateSettled) {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "dropped"})
}

// ---- library face ----
// 查询语言搜索、tree、单位、导出与重建：本项目自己那份库（docs/assets.md）
// 的完整操作面。tree 与重建按库整体走——库里只有本项目的行，无需再筛；
// global_asset_id 从实例级身份图批量解析。

func (s *Server) assetTree(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	roots, err := s.ProductState().AssetLibrary.Store.Roots()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	units := unitNames(s.ProductState().AssetLibrary.Store)
	type treeRoot struct {
		asset    assetstore.Asset
		children []assetstore.Asset
	}
	trees := make([]treeRoot, 0, len(roots))
	all := make([]assetstore.Asset, 0, len(roots)*2)
	for _, root := range roots {
		children, err := s.ProductState().AssetLibrary.Store.Children(root.ID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		trees = append(trees, treeRoot{asset: root, children: children})
		all = append(all, root)
		all = append(all, children...)
	}
	gids := s.globalIDLookup(all)
	out := make([]map[string]any, 0, len(trees))
	for _, t := range trees {
		kids := make([]assetJSON, 0, len(t.children))
		for _, k := range t.children {
			kids = append(kids, toAssetJSON(k, "", units, gids))
		}
		out = append(out, map[string]any{"asset": toAssetJSON(t.asset, "", units, gids), "children": kids})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"roots": out,
		"meta": map[string]int64{
			"mirrored": s.ProductState().AssetLibrary.Mirrored(), "skipped": s.ProductState().AssetLibrary.Skipped(), "failed": s.ProductState().AssetLibrary.Failed(),
		},
	})
}

// unitView is the wire shape of one unit row (store.Unit) with its count.
type unitView struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"created_at"`
	Assets    int    `json:"assets"`
}

func (s *Server) assetUnits(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	units, err := s.ProductState().AssetLibrary.Store.Units()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]unitView, 0, len(units))
	for _, u := range units {
		out = append(out, unitView{ID: u.ID, Name: u.Name, CreatedAt: u.CreatedAt, Assets: u.Assets})
	}
	writeJSON(w, http.StatusOK, map[string]any{"units": out})
}

// assetUnitCreate adds a unit. The module's duplicate sentinel is the 409:
// a second naming is a state the operator can fix, not a server fault.
func (s *Server) assetUnitCreate(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON 或超出 4KiB")
		return
	}
	u, err := s.ProductState().AssetLibrary.Store.CreateUnit(in.Name)
	if err != nil {
		if errors.Is(err, assetstore.ErrUnitExists) {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, unitView{ID: u.ID, Name: u.Name, CreatedAt: u.CreatedAt, Assets: u.Assets})
}

// assetUnitDelete removes an unreferenced unit; a referenced one is 409 —
// detaching assets is the operator's explicit act, never a delete side
// effect.
func (s *Server) assetUnitDelete(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "单位 id 必须是正整数")
		return
	}
	err = s.ProductState().AssetLibrary.Store.DeleteUnit(id)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "deleted": true})
	case errors.Is(err, assetstore.ErrUnitInUse):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, assetstore.ErrUnitNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

// assetUnitAssign assigns an asset to a unit; unit_id 0 clears. Missing
// asset or unit are 404 — a dangling assignment is not a writable state.
func (s *Server) assetUnitAssign(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "资产 id 必须是正整数")
		return
	}
	var in struct {
		UnitID int64 `json:"unit_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON 或超出 4KiB")
		return
	}
	if err := s.ProductState().AssetLibrary.Store.SetAssetUnit(id, in.UnitID); err != nil {
		if errors.Is(err, assetstore.ErrUnitNotFound) || errors.Is(err, assetstore.ErrAssetNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "unit_id": in.UnitID})
}

// assetExport streams the query's service rows as gogo-shaped JSONL — the
// artifact form the Hub asset panel's CSTX import accepts. The filename
// carries "gogo" so the Hub import dialog auto-recognizes the artifact type.
func (s *Server) assetExport(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	expr, ok := assetExpr(w, r)
	if !ok {
		return
	}
	res, err := s.ProductState().AssetLibrary.Store.Search(s.Project.ID, expr, assetstore.SearchOptions{Limit: 5000})
	if err != nil {
		if errors.Is(err, assetquery.ErrInvalidQuery) {
			writeErr(w, http.StatusBadRequest, err.Error())
		} else {
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	out, err := assets.ExportGogoJSONL(res.Items)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/jsonl")
	w.Header().Set("Content-Disposition", `attachment; filename="assets-gogo.jsonl"`)
	_, _ = w.Write(out)
}

// assetRebuild wipes this project's derived library and re-runs the backfill
// synchronously — small libraries finish in milliseconds, and a synchronous
// answer can carry the resulting counts. The ledger is read-only; one rebuild
// at a time, a second click answers 409. The identity graph loses only this
// project's rows: asset rows are identities other projects may share, so
// their ids (and every other project's membership) stay put, and this
// project's identities re-point at the same global rows after the backfill.
func (s *Server) assetRebuild(w http.ResponseWriter, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	if r.URL.Query().Get("confirm") != "assets" {
		writeErr(w, http.StatusConflict, "重建会清空本项目的派生索引并从本项目账本重跑镜像；账本不受影响。带 ?confirm=assets 确认")
		return
	}
	if !s.ProductState().assetsRebuilding.CompareAndSwap(false, true) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "资产库正在重建，稍后重试", "code": "assets_rebuild_busy"})
		return
	}
	defer s.ProductState().assetsRebuilding.Store(false)
	if err := s.ProductState().AssetLibrary.Store.Reset(); err != nil {
		writeErr(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if g := s.ProductState().AssetLibrary.Global; g != nil { // 4z
		if err := g.ResetProject(s.Project.ID); err != nil {
			writeErr(w, http.StatusServiceUnavailable, err.Error())
			return
		}
	}
	facts := s.ProductState().AssetLibrary.Backfill(s.Project.ID, s.Store)
	if _, err := s.ProductState().AssetLibrary.LinkGlobal(s.Project.ID); err != nil { // 4z
		log.Printf("assets: 项目 %s 重建后链接全局图失败（下次挂载补齐）：%v", s.Project.ID, err)
	}
	if facts > 0 {
		// projects 字段沿用旧响应形状：单项目库里就是 0 或 1。
		writeJSON(w, http.StatusOK, map[string]any{"rebuilt": true, "facts": facts, "projects": 1})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rebuilt": true, "facts": 0, "projects": 0})
}
