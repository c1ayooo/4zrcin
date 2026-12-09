package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	assetquery "github.com/c1ayooo/4zassets/query"
	assetstore "github.com/c1ayooo/4zassets/store"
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
	// Coverage is the project-scoped three-state; omitted on the instance
	// face, where assets have no single project.
	Coverage string `json:"coverage,omitempty"`
	// UnitID 与 Unit 是操作员定义的归属；Unit 省略即未归属。
	UnitID int64  `json:"unit_id"`
	Unit   string `json:"unit,omitempty"`
}

func toAssetJSON(a assetstore.Asset, coverage assetstore.CoverageState, units map[int64]string) assetJSON {
	out := assetJSON{
		ID: a.ID, Type: string(a.Type), Key: a.Key, Label: a.Label, ParentID: a.ParentID,
		Attrs: a.Attrs, FirstSeen: formatAssetTime(a.FirstSeen), LastSeen: formatAssetTime(a.LastSeen),
		Coverage: string(coverage), UnitID: a.UnitID,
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
	if s.AssetLibrary == nil || s.AssetLibrary.Store == nil {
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

// searchAssets runs one page of the query language. A syntax or field error
// surfaces the module's own validation text — the operator sees which field
// the query got wrong, not a stripped message.
func (s *Server) searchAssets(w http.ResponseWriter, projectID string, r *http.Request) {
	if !s.requireLibrary(w) {
		return
	}
	expr, ok := assetExpr(w, r)
	if !ok {
		return
	}
	res, err := s.AssetLibrary.Store.Search(projectID, expr, assetPage(r))
	if err != nil {
		// 查询写错（语法/字段校验哨兵）是 400 带原因；库内部的失败是 500
		// ——操作员能改的和改不了的不能共用一个状态码（与实例面同规则）。
		if errors.Is(err, assetquery.ErrInvalidQuery) {
			writeErr(w, http.StatusBadRequest, err.Error())
		} else {
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	items := make([]assetJSON, 0, len(res.Items))
	for _, a := range res.Items {
		items = append(items, toAssetJSON(a, "", nil))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": res.NextCursor})
}

// assetDetail lists one asset with its source rows; a project face narrows
// the sources to its own project.
func (s *Server) assetDetail(w http.ResponseWriter, r *http.Request, projectID string) {
	if !s.requireLibrary(w) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "资产 id 必须是正整数")
		return
	}
	// 链接坏了要如实说 404，不是「无来源资产」。
	if ok, err := s.AssetLibrary.Store.Exists(id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	} else if !ok {
		writeErr(w, http.StatusNotFound, "资产不存在")
		return
	}
	sources, err := s.AssetLibrary.Store.Sources(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := struct {
		ID      int64             `json:"id"`
		Sources []assetSourceJSON `json:"sources"`
	}{ID: id, Sources: []assetSourceJSON{}}
	for _, src := range sources {
		if projectID != "" && src.ProjectID != projectID {
			continue
		}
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
func assetGroups(items []assetstore.Asset, coverage map[int64]assetstore.CoverageState, honeypot map[int64]*honeypotView, units map[int64]string) []map[string]any {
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
		rootJSON := toAssetJSON(root, coverage[root.ID], units)
		if hp := honeypot[root.ID]; hp != nil {
			rootJSON.Honeypot = hp
		}
		grp := map[string]any{"asset": rootJSON}
		kids := children[root.ID]
		list := make([]assetJSON, 0, len(kids))
		for _, k := range kids {
			kid := toAssetJSON(k, coverage[k.ID], units)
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
	coverage, err := s.AssetLibrary.Store.Coverage(s.Project.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	res, err := s.AssetLibrary.Store.Search(s.Project.ID, "", assetstore.SearchOptions{Limit: memberLimit})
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
		"groups": assetGroups(items, byID, honeypotOf, unitNames(s.AssetLibrary.Store)),
		"coverage": map[string]int64{
			"tested": coverage.Tested, "untested": coverage.Untested, "outside": coverage.Outside,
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
	cands, err := s.AssetLibrary.Store.ListCandidates(s.Project.ID, status)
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
	if err := s.AssetLibrary.Store.RecordEvaluation(s.Project.ID, id, in.Priority, strings.TrimSpace(in.Reason), in.Enqueued, s.evaluatorOf(r)); err != nil {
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
	if err := s.AssetLibrary.Store.Register(s.Project.ID, id, admit); err != nil {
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
			if err := s.AssetLibrary.Store.SetReviewHits(id, hits); err != nil {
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
	if err := s.AssetLibrary.Store.Drop(s.Project.ID, id); err != nil {
		if errors.Is(err, assetstore.ErrCandidateSettled) {
			writeErr(w, http.StatusConflict, err.Error())
			return
		}
		writeErr(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "dropped"})
}
