package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
)

func backfillPost(t *testing.T, mux *http.ServeMux, id string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/facts/"+id+"/backfill", nil))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// backfillRuns 返回该事实用途为 backfill 的 run 行（补写没有台账行，运行状态
// 就是账本 run 行本身）。
func backfillRuns(st interface {
	Runs() []model.Run
}, factID string) []model.Run {
	var out []model.Run
	for _, r := range st.Runs() {
		if r.Purpose == "backfill" && r.IntentID != "" {
			// run 行不带 fact id；同一夹具里 fact 的意图固定，按意图归属过滤。
			out = append(out, r)
		}
	}
	return out
}

// POST /api/facts/{id}/backfill：202 已排队；补写落账（标题/摘要/正文/剖面/
// 定级依据重写，断言版本 +1）；未知 id 404；资格不符（note 类）409。
// 补写是只读运行，操作员手动暂停不拦（与复核同一语义，与复测不同）。
func TestBackfillEndpoints(t *testing.T) {
	ex := &batchExec{backfillBody: `{"title":"10.0.0.5 存在管理接口越权漏洞","summary":"普通会话可读全部订单。","doc":"根因是服务端不校会话归属。","severity_note":"未授权读他人数据。","profile":{"impact":"全库订单可拉取。"}}`}
	s, st, mux := newBatchServer(t, ex)
	f := addVerifyFact(t, st, "vuln")

	code, out := backfillPost(t, mux, f.ID)
	if code != http.StatusAccepted || out["queued"] != true {
		t.Fatalf("start = %d %v", code, out)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, _ := st.FactByID(f.ID)
		return got.Profile != nil
	})
	got, _ := st.FactByID(f.ID)
	if got.Title != "10.0.0.5 存在管理接口越权漏洞" || got.ClaimVersion != f.ClaimVersion+1 {
		t.Fatalf("fact after backfill = %+v (started at v%d)", got, f.ClaimVersion)
	}

	// 404：不存在的 id。
	if code, _ := backfillPost(t, mux, "f_nope"); code != http.StatusNotFound {
		t.Fatalf("unknown id = %d", code)
	}
	// 409：资格不符（note 不补写）。
	note := addVerifyFact(t, st, "note")
	if code, _ := backfillPost(t, mux, note.ID); code != http.StatusConflict {
		t.Fatalf("note backfill = %d, want 409", code)
	}

	// 操作员手动暂停不拦：补写是只读运行，不是对外执行。
	s.pauseCause = pauseCauseManual
	s.SetPaused(true)
	f2 := addVerifyFact(t, st, "vuln")
	if code, _ := backfillPost(t, mux, f2.ID); code != http.StatusAccepted {
		t.Fatalf("manual-pause backfill = %d, want 202", code)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, _ := st.FactByID(f2.ID)
		return got.Profile != nil
	})
}

// 互斥：补写运行中再发起 409；结束后同一事实可以重新发起。
func TestBackfillStartRejectsWhileRunning(t *testing.T) {
	ex := &batchExec{block: make(chan struct{}), backfillBody: `{"title":"t 资产 问题 危害","summary":"s 摘要。","doc":"d 正文。","severity_note":"n 依据。","profile":{"impact":"i 影响。"}}`}
	_, st, mux := newBatchServer(t, ex)
	f := addVerifyFact(t, st, "vuln")

	if code, _ := backfillPost(t, mux, f.ID); code != http.StatusAccepted {
		t.Fatalf("first start = %d", code)
	}
	waitFor(t, 5*time.Second, func() bool {
		for _, r := range backfillRuns(st, f.ID) {
			if r.Status == model.RunRunning {
				return true
			}
		}
		return false
	})
	if code, _ := backfillPost(t, mux, f.ID); code != http.StatusConflict {
		t.Fatalf("double start = %d, want 409", code)
	}
	close(ex.block)
	waitFor(t, 5*time.Second, func() bool {
		got, _ := st.FactByID(f.ID)
		return got.Profile != nil
	})
}

// 产物不合法：运行落败、账本不动——202 不会变成半成品（原因在 run 行，可读）。
func TestBackfillBadArtifactLeavesFactUntouched(t *testing.T) {
	ex := &batchExec{backfillBody: "not json"}
	_, st, mux := newBatchServer(t, ex)
	f := addVerifyFact(t, st, "vuln")

	if code, _ := backfillPost(t, mux, f.ID); code != http.StatusAccepted {
		t.Fatalf("start = %d", code)
	}
	waitFor(t, 5*time.Second, func() bool {
		for _, r := range backfillRuns(st, f.ID) {
			if r.Status != model.RunRunning {
				return true
			}
		}
		return false
	})
	got, _ := st.FactByID(f.ID)
	if got.Profile != nil || got.Title != f.Title || got.ClaimVersion != f.ClaimVersion {
		t.Fatalf("a bad artifact touched the fact: %+v", got)
	}
}
