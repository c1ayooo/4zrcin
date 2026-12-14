package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	assetstore "github.com/c1ayooo/4zassets/store"
	"github.com/c1ayooo/4zfence/globalfence"
	"github.com/c1ayooo/4zfence/scoperules"
	"github.com/c1ayooo/4zrcin/internal/assetsmirror"
	shellmodel "github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/project"
)

var retracted = time.Time{}

func assetFixture(t *testing.T) (*Server, *project.Project, *assetsmirror.Service) {
	t.Helper()
	s, p := newBindingServer(t)
	lib, err := assetstore.Open(filepath.Join(t.TempDir(), "assets.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lib.Close() })
	svc := &assetsmirror.Service{Store: lib}
	s.ProductState().AssetLibrary = svc
	return s, p, svc
}

func assetReq(t *testing.T, s *Server, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	s.Register(mux)
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func mirrorFact(t *testing.T, svc *assetsmirror.Service, projectID, kind, title string, version uint64) {
	t.Helper()
	svc.MirrorFact(projectID, shellmodel.Fact{ID: "f-" + title, Kind: kind, Title: title, ClaimVersion: version}, nil)
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response %s is not JSON: %v", rec.Body.String(), err)
	}
	return out
}

// The project face groups membership under root assets and carries the
// three-state coverage counts; withdrawn facts leave the membership (their
// source is withdrawn), which is the old host-list semantics.
func TestProjectMembersGroupsAndCoverage(t *testing.T) {
	s, p, svc := assetFixture(t)
	mirrorFact(t, svc, p.ID, "host", "10.0.0.5", 1)
	mirrorFact(t, svc, p.ID, "service", "10.0.0.5:8080", 1)
	mirrorFact(t, svc, p.ID, "host", "app.example.com", 1)

	rec := assetReq(t, s, http.MethodGet, "/api/assets/members", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("members = %d %s", rec.Code, rec.Body.String())
	}
	out := decodeBody(t, rec)
	groups := out["groups"].([]any)
	if len(groups) != 2 {
		t.Fatalf("groups = %d, want one per root asset (IP + subdomain)", len(groups))
	}
	cov := out["coverage"].(map[string]any)
	if cov["tested"].(float64) != 3 || cov["outside"].(float64) != 0 {
		t.Fatalf("coverage = %v, want 3 tested members and nothing outside", cov)
	}
	// 镜像计数与成员视图同源：页头「未镜像 / 镜像失败」从这条响应读数。
	if meta, ok := out["meta"].(map[string]any); !ok || meta["mirrored"] == nil {
		t.Fatalf("members response lost the mirror meta: %s", rec.Body.String())
	}
}

// A withdrawal removes the source, so the member's tested state follows the
// ledger's truth without touching the asset itself.
func TestWithdrawnFactLeavesCoverage(t *testing.T) {
	s, p, svc := assetFixture(t)
	mirrorFact(t, svc, p.ID, "host", "10.0.0.6", 1)
	// The ledger withdrawal reaches the library through the same hook: the
	// fact arrives with its retraction fields set.
	svc.MirrorFact(p.ID, shellmodel.Fact{ID: "f-10.0.0.6", Kind: "host", Title: "10.0.0.6", ClaimVersion: 1, RetractedAt: &retracted}, nil)
	rec := assetReq(t, s, http.MethodGet, "/api/assets/members", "")
	out := decodeBody(t, rec)
	cov := out["coverage"].(map[string]any)
	if cov["tested"].(float64) != 0 {
		t.Fatalf("coverage after withdrawal = %v, want the member untested", cov)
	}
}

// The candidate lifecycle over the API: add lands pending, evaluation moves
// it, registration passes the (unconfigured) review, a re-registration and a
// re-evaluation answer 409.
func TestCandidateLifecycleThroughAPI(t *testing.T) {
	s, p, svc := assetFixture(t)
	id, err := svc.Store.AddCandidate(p.ID, "probe", `{"raw":"cand.example.com"}`)
	if err != nil {
		t.Fatal(err)
	}

	rec := assetReq(t, s, http.MethodGet, "/api/assets/candidates", "")
	out := decodeBody(t, rec)
	row := out["candidates"].([]any)[0].(map[string]any)
	if row["status"] != "pending" {
		t.Fatalf("first candidate status = %v, want pending", row["status"])
	}

	rec = assetReq(t, s, http.MethodPost, "/api/assets/candidates/"+strconv.FormatInt(id, 10)+"/evaluate", `{"priority":2,"reason":"值得看","enqueued":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("evaluate = %d %s", rec.Code, rec.Body.String())
	}
	rec = assetReq(t, s, http.MethodPost, "/api/assets/candidates/"+strconv.FormatInt(id, 10)+"/register", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("register = %d %s", rec.Code, rec.Body.String())
	}
	out = decodeBody(t, rec)
	if out["status"] != "registered" {
		t.Fatalf("register status = %v", out["status"])
	}
	if checked := out["checked"].([]any); len(checked) != 0 {
		t.Fatalf("checked = %v, want empty: this project has no rules configured", checked)
	}
	rec = assetReq(t, s, http.MethodPost, "/api/assets/candidates/"+strconv.FormatInt(id, 10)+"/register", "")
	// 已登记的候选再登记是状态冲突（ErrCandidateSettled 哨兵），409 而不是
	// 曾经的 400——文本匹配判不出哨兵时的旧答案。
	if rec.Code != http.StatusConflict {
		t.Fatalf("register again = %d, want 409 (settled)", rec.Code)
	}
	rec = assetReq(t, s, http.MethodPost, "/api/assets/candidates/"+strconv.FormatInt(id, 10)+"/evaluate", `{"priority":1}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("re-evaluate registered = %d, want 409", rec.Code)
	}
}

// A review-scoped rule turns the registration into a structured 待确认: the
// 202 carries the hits, the candidate list shows them, confirmation
// registers, and dropping clears the hits.
func TestCandidateReviewNeedsOperatorConfirmation(t *testing.T) {
	s, p, svc := assetFixture(t)
	if _, err := p.Store.SaveScopeRules(0, scoperules.Set{
		Enabled: true, DefaultAction: scoperules.ActionRecord,
		Rules: []scoperules.Rule{{ID: "R1", Action: scoperules.ActionReview, Method: "*", Host: "*.example.com", PathPrefix: "/"}},
	}, "operator"); err != nil {
		t.Fatal(err)
	}
	id, _ := svc.Store.AddCandidate(p.ID, "probe", `{"raw":"tenant.example.com"}`)
	_ = svc.Store.RecordEvaluation(p.ID, id, 1, "", false, "worker")

	rec := assetReq(t, s, http.MethodPost, "/api/assets/candidates/"+strconv.FormatInt(id, 10)+"/register", "")
	if rec.Code != http.StatusAccepted {
		t.Fatalf("register under review rule = %d %s, want 202", rec.Code, rec.Body.String())
	}
	out := decodeBody(t, rec)
	if out["code"] != nil {
		t.Fatalf("202 body carries an error code: %v", out)
	}

	rec = assetReq(t, s, http.MethodGet, "/api/assets/candidates", "")
	row := decodeBody(t, rec)["candidates"].([]any)[0].(map[string]any)
	hits := row["review_hits"].([]any)
	if len(hits) != 1 || hits[0].(map[string]any)["rule"] != "R1" {
		t.Fatalf("candidate list review_hits = %v, want the structured R1 hit", hits)
	}

	// Confirmation endorses the review row and registers.
	rec = assetReq(t, s, http.MethodPost, "/api/assets/candidates/"+strconv.FormatInt(id, 10)+"/register?confirm=1", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("confirmed register = %d %s", rec.Code, rec.Body.String())
	}
	rec = assetReq(t, s, http.MethodGet, "/api/assets/candidates", "")
	row = decodeBody(t, rec)["candidates"].([]any)[0].(map[string]any)
	if len(row["review_hits"].([]any)) != 0 {
		t.Fatalf("review hits survived registration: %v", row["review_hits"])
	}
}

// A block-scoped rule rejects the whole chain: nothing lands, the candidate
// stays evaluated, and the answer names the rule.
func TestCandidateBlockRejectsWholeChain(t *testing.T) {
	s, p, svc := assetFixture(t)
	if _, err := p.Store.SaveScopeRules(0, scoperules.Set{
		Enabled: true, DefaultAction: scoperules.ActionRecord,
		Rules: []scoperules.Rule{{ID: "R2", Action: scoperules.ActionBlock, Method: "*", Host: "offlimits.example.com", PathPrefix: "/"}},
	}, "operator"); err != nil {
		t.Fatal(err)
	}
	id, _ := svc.Store.AddCandidate(p.ID, "probe", `{"raw":"offlimits.example.com"}`)
	_ = svc.Store.RecordEvaluation(p.ID, id, 1, "", false, "worker")

	rec := assetReq(t, s, http.MethodPost, "/api/assets/candidates/"+strconv.FormatInt(id, 10)+"/register?confirm=1", "")
	// Even the operator's confirmation cannot override a block: the red line
	// the operator wrote is the operator's own decision.
	if rec.Code != http.StatusForbidden {
		t.Fatalf("blocked register = %d %s, want 403", rec.Code, rec.Body.String())
	}
	out := decodeBody(t, rec)
	rejected := out["rejected"].([]any)
	if len(rejected) == 0 || rejected[0].(map[string]any)["rule"] != "R2" {
		t.Fatalf("rejected = %v, want the R2 row", rejected)
	}
}

// A drop clears the pending hits and ends the lifecycle.
func TestCandidateDropClearsPendingHits(t *testing.T) {
	s, p, svc := assetFixture(t)
	if _, err := p.Store.SaveScopeRules(0, scoperules.Set{
		Enabled: true, DefaultAction: scoperules.ActionRecord,
		Rules: []scoperules.Rule{{ID: "R3", Action: scoperules.ActionReview, Method: "*", Host: "*.example.com", PathPrefix: "/"}},
	}, "operator"); err != nil {
		t.Fatal(err)
	}
	id, _ := svc.Store.AddCandidate(p.ID, "probe", `{"raw":"maybe.example.com"}`)
	_ = svc.Store.RecordEvaluation(p.ID, id, 1, "", false, "worker")
	_ = assetReq(t, s, http.MethodPost, "/api/assets/candidates/"+strconv.FormatInt(id, 10)+"/register", "")

	rec := assetReq(t, s, http.MethodPost, "/api/assets/candidates/"+strconv.FormatInt(id, 10)+"/drop", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("drop = %d %s", rec.Code, rec.Body.String())
	}
	rec = assetReq(t, s, http.MethodGet, "/api/assets/candidates", "")
	row := decodeBody(t, rec)["candidates"].([]any)[0].(map[string]any)
	if row["status"] != "dropped" || len(row["review_hits"].([]any)) != 0 {
		t.Fatalf("dropped candidate = %v", row)
	}
}

// The instance red line rejects independently of the project rules: a
// DomainHit on the fence Set is an absolute no, even with a confirmation.
func TestFenceRedLineBlocksRegistration(t *testing.T) {
	s, p, svc := assetFixture(t)
	s.ProductState().FenceSet = func() *globalfence.Set {
		return &globalfence.Set{EnabledDomains: true, Domains: []globalfence.DomainRule{{ID: "red1", Host: "forbidden.example.com"}}}
	}
	id, _ := svc.Store.AddCandidate(p.ID, "probe", `{"raw":"forbidden.example.com"}`)
	_ = svc.Store.RecordEvaluation(p.ID, id, 1, "", false, "worker")

	rec := assetReq(t, s, http.MethodPost, "/api/assets/candidates/"+strconv.FormatInt(id, 10)+"/register?confirm=1", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("fence-blocked register = %d %s, want 403", rec.Code, rec.Body.String())
	}
	checked := decodeBody(t, rec)["checked"].([]any)
	found := false
	for _, c := range checked {
		if c == "fence" {
			found = true
		}
	}
	if !found {
		t.Fatalf("checked = %v, want the fence surface listed", checked)
	}
	// assets-s4 条 3：可读摘要里的每个判定都带规则 id——scope 的判定原文
	// 自带 id，fence 红线过去只写「实例红线」，操作员不知道撞了哪条红线。
	errText, _ := decodeBody(t, rec)["error"].(string)
	if errText == "" {
		t.Fatalf("403 body has no error field: %s", rec.Body.String())
	}
	if !strings.Contains(errText, "red1") || !strings.Contains(errText, "forbidden.example.com") {
		t.Fatalf("error = %q, want the fence rule id and the host verbatim", errText)
	}
	if strings.Count(errText, "red1") != 1 {
		t.Fatalf("error = %q, the rule id must appear exactly once", errText)
	}
}

// assetLibraryForTest opens a throwaway library and arms it on the server,
// the way the hub would — api-package tests have no hub around them, so the
// OnFact mirror does not run on its own.
func assetLibraryForTest(t *testing.T) *assetsmirror.Service {
	t.Helper()
	lib, err := assetstore.Open(filepath.Join(t.TempDir(), "assets.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lib.Close() })
	return &assetsmirror.Service{Store: lib}
}

// 参与者面搜索（searchAssets 是参与者面的 GET /api/assets）错误分型与实
// 例面同规则：查询写错（模块哨兵 ErrInvalidQuery）400 带原因，库内部失败
// 500。丙 5 的复现：关库注入内部失败，曾经也答 400。
func TestSearchAssetsInternalErrorIs500(t *testing.T) {
	s, p, svc := assetFixture(t)
	mirrorFact(t, svc, p.ID, "host", "projioerr.example.com", 1)
	if err := svc.Store.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/assets/search", nil)
	rec := httptest.NewRecorder()
	s.searchAssets(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("search with a closed store = %d %s, want 500", rec.Code, rec.Body.String())
	}
}

// 存储内部失败（assets-s4 条 1）：关库后 evaluate/register 碰到的都是
// ErrStorage——答 500，不落进业务分型（曾经 evaluate 答 404「候选不存在」、
// register 答 400），故障不能被读成操作员能行动的业务结果。
func TestCandidateStorageFailureIs500(t *testing.T) {
	s, p, svc := assetFixture(t)
	id, err := svc.Store.AddCandidate(p.ID, "probe", `{"raw":"storage.example.com"}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Store.Close(); err != nil {
		t.Fatal(err)
	}

	eval := assetReq(t, s, http.MethodPost, "/api/assets/candidates/"+strconv.FormatInt(id, 10)+"/evaluate", `{"priority":1}`)
	if eval.Code != http.StatusInternalServerError {
		t.Fatalf("evaluate on a closed store = %d %s, want 500", eval.Code, eval.Body.String())
	}
	reg := assetReq(t, s, http.MethodPost, "/api/assets/candidates/"+strconv.FormatInt(id, 10)+"/register", "")
	if reg.Code != http.StatusInternalServerError {
		t.Fatalf("register on a closed store = %d %s, want 500", reg.Code, reg.Body.String())
	}
}
