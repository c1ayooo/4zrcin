package api

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/chainreactors/cyber/exts/4zfence/scoperules"
)

// 降级启动（AssetLibrary == nil）时资产路由必须 503，而不是 nil 解引用把
// 整个进程带崩——评审甲 1 的复现测试。
func TestAssetHandlersAnswer503WithoutLibrary(t *testing.T) {
	s, _ := newBindingServer(t) // 不设 AssetLibrary
	detail := httptest.NewRequest(http.MethodGet, "/api/assets/1", nil)
	detail.SetPathValue("id", "1")
	rec := httptest.NewRecorder()
	s.assetDetail(rec, detail, s.Project.ID)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("assetDetail without library = %d, want 503", rec.Code)
	}

	search := httptest.NewRequest(http.MethodGet, "/api/assets", nil)
	rec = httptest.NewRecorder()
	s.searchAssets(rec, s.Project.ID, search)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("searchAssets without library = %d, want 503", rec.Code)
	}
}

// 详情对库里不存在的 id 回 404：链接坏了要如实说，不是「无来源资产」。
func TestAssetDetailAnswers404OnUnknownID(t *testing.T) {
	s, p, _ := assetFixture(t)
	rec := assetReq(t, s, http.MethodGet, "/api/assets/424242", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown id = %d %s, want 404", rec.Code, rec.Body.String())
	}
	_ = p
}

// 候选操作按项目限定：别的项目的候选 id 对本项目 404，且那一行的评估字段
// 分毫未动——执行者不能借接口探测或改写别的项目的候选。
func TestCandidateOpsAreProjectScopedThroughAPI(t *testing.T) {
	s, p, svc := assetFixture(t)
	otherID, err := svc.Store.AddCandidate("p_other", "probe", `{"raw":"other.example.com"}`)
	if err != nil {
		t.Fatal(err)
	}

	if rec := assetReq(t, s, http.MethodPost, "/api/assets/candidates/"+strconv.FormatInt(otherID, 10)+"/evaluate", `{"priority":9}`); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-project evaluate = %d %s, want 404", rec.Code, rec.Body.String())
	}
	if rec := assetReq(t, s, http.MethodPost, "/api/assets/candidates/"+strconv.FormatInt(otherID, 10)+"/register", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-project register = %d %s, want 404", rec.Code, rec.Body.String())
	}
	if rec := assetReq(t, s, http.MethodPost, "/api/assets/candidates/"+strconv.FormatInt(otherID, 10)+"/drop", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-project drop = %d %s, want 404", rec.Code, rec.Body.String())
	}

	rows, err := svc.Store.ListCandidates("p_other", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Status != "pending" || rows[0].Evaluator != "" || rows[0].Priority != 0 {
		t.Fatalf("other project's candidate was touched: %+v", rows[0])
	}
	_ = p
}

// 403 的响应体必须带可读的 `error`：block 是最需要解释的拒绝（撞了哪条
// 规则、哪个实体），而前端错误提取只认 {"error": …}——没有这个字段操作员
// 只看到「HTTP 403」。乙 1 的复现：走真实路由登记一个被 R2 拦的候选，
// 断言 body 的 error 点名规则与实体。
func TestBlockedRegisterCarriesReadableReason(t *testing.T) {
	s, p, svc := assetFixture(t)
	if _, err := p.Store.SaveScopeRules(0, scoperules.Set{
		Enabled: true, DefaultAction: scoperules.ActionRecord,
		Rules: []scoperules.Rule{{ID: "R2", Action: scoperules.ActionBlock, Method: "*", Host: "offlimits.example.com", PathPrefix: "/"}},
	}, "operator"); err != nil {
		t.Fatal(err)
	}
	id, _ := svc.Store.AddCandidate(p.ID, "probe", `{"raw":"offlimits.example.com"}`)
	_ = svc.Store.RecordEvaluation(p.ID, id, 1, "", false, "worker")

	rec := assetReq(t, s, http.MethodPost, "/api/assets/candidates/"+strconv.FormatInt(id, 10)+"/register", "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("blocked register = %d %s, want 403", rec.Code, rec.Body.String())
	}
	out := decodeBody(t, rec)
	errText, _ := out["error"].(string)
	if errText == "" {
		t.Fatalf("403 body has no error field: %s", rec.Body.String())
	}
	if !strings.Contains(errText, "R2") || !strings.Contains(errText, "offlimits.example.com") {
		t.Fatalf("error = %q, want the rule id and the entity key verbatim", errText)
	}
}

// 登记状态冲突的答案从 400（裸错误文本）变为 409（哨兵），同一错误一个出口。
func TestRegisterStateConflictIs409(t *testing.T) {
	s, p, svc := assetFixture(t)
	id, err := svc.Store.AddCandidate(p.ID, "probe", `{"raw":"conflict.example.com"}`)
	if err != nil {
		t.Fatal(err)
	}
	if rec := assetReq(t, s, http.MethodPost, "/api/assets/candidates/"+strconv.FormatInt(id, 10)+"/evaluate", `{"priority":1}`); rec.Code != http.StatusOK {
		t.Fatalf("evaluate = %d", rec.Code)
	}
	if rec := assetReq(t, s, http.MethodPost, "/api/assets/candidates/"+strconv.FormatInt(id, 10)+"/register", ""); rec.Code != http.StatusOK {
		t.Fatalf("register = %d %s", rec.Code, rec.Body.String())
	}
	rec := assetReq(t, s, http.MethodPost, "/api/assets/candidates/"+strconv.FormatInt(id, 10)+"/register", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("register again = %d %s, want 409", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "已登记") {
		t.Fatalf("409 should carry the settled reason: %s", rec.Body.String())
	}
}
