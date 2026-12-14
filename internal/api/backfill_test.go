package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/verifier"
)

// backfillAPIExec stands in for the harness behind the backfill endpoint: a
// backfill turn writes backfill.json, and it can be held in flight so a test
// can look at the ledger mid-run.
type backfillAPIExec struct {
	block   chan struct{}
	body    string
	entries int
}

func (e *backfillAPIExec) Name() string { return "backfill-api-stub" }

func (e *backfillAPIExec) Run(ctx context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
	if req.Purpose != "backfill" {
		// The server shares one executor with review runs; a review-shaped turn
		// is not this test's subject, so answer it without writing anything.
		return executor.Result{ExitCode: 0}, nil
	}
	e.entries++
	if e.block != nil {
		select {
		case <-e.block:
		case <-ctx.Done():
			return executor.Result{ExitCode: 1}, ctx.Err()
		}
	}
	if e.body != "" {
		if err := os.WriteFile(filepath.Join(req.WorkDir, verifier.BackfillArtifactPath), []byte(e.body), 0o644); err != nil {
			return executor.Result{ExitCode: 1}, err
		}
	}
	return executor.Result{ExitCode: 0}, nil
}

func backfillPost(t *testing.T, mux *http.ServeMux, id string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/facts/"+id+"/backfill", nil))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

// POST /api/facts/{id}/backfill：202 已排队；补写落账（标题/摘要/正文/剖面/
// 定级依据重写，断言版本 +1）；未知 id 404；资格不符（note 类）409。
// 补写是只读运行，操作员手动暂停不拦（与复核同一语义，与复测不同）。
func TestBackfillEndpoints(t *testing.T) {
	ex := &backfillAPIExec{body: `{"title":"10.0.0.5 存在管理接口越权漏洞","summary":"普通会话可读全部订单。","doc":"根因是服务端不校会话归属。","severity_note":"未授权读他人数据。","profile":{"impact":"全库订单可拉取。"}}`}
	_, st, mux := newBatchServer(t, ex)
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
	if got.SeverityNote == "" {
		t.Fatalf("severity_note did not land: %+v", got)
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

	// 操作员手动暂停不拦：补写是只读运行，不是对外执行（与复核同一语义）。
	s2, st2, mux2 := newBatchServer(t, ex)
	s2.pauseCause = pauseCauseManual
	s2.SetPaused(true)
	f2 := addVerifyFact(t, st2, "vuln")
	if code, _ := backfillPost(t, mux2, f2.ID); code != http.StatusAccepted {
		t.Fatalf("manual-pause backfill = %d, want 202", code)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, _ := st2.FactByID(f2.ID)
		return got.Profile != nil
	})
}

// 互斥：补写运行中再发起 409；结束后同一事实可以重新发起。
func TestBackfillStartRejectsWhileRunning(t *testing.T) {
	ex := &backfillAPIExec{block: make(chan struct{}), body: `{"title":"t 资产 问题 危害","summary":"s 摘要。","doc":"d 正文。","severity_note":"n 依据。","profile":{"impact":"i 影响。"}}`}
	_, st, mux := newBatchServer(t, ex)
	f := addVerifyFact(t, st, "vuln")

	if code, _ := backfillPost(t, mux, f.ID); code != http.StatusAccepted {
		t.Fatalf("first start = %d", code)
	}
	waitFor(t, 5*time.Second, func() bool {
		for _, r := range st.Runs() {
			if r.Purpose == "backfill" && r.Status == model.RunRunning {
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
	ex := &backfillAPIExec{body: "not json"}
	_, st, mux := newBatchServer(t, ex)
	f := addVerifyFact(t, st, "vuln")

	if code, _ := backfillPost(t, mux, f.ID); code != http.StatusAccepted {
		t.Fatalf("start = %d", code)
	}
	waitFor(t, 5*time.Second, func() bool {
		for _, r := range st.Runs() {
			if r.Purpose == "backfill" && r.Status != model.RunRunning {
				return true
			}
		}
		return false
	})
	got, _ := st.FactByID(f.ID)
	if got.Profile != nil || got.Title != f.Title || got.ClaimVersion != f.ClaimVersion {
		t.Fatalf("a bad artifact touched the fact: %+v", got)
	}
	for _, r := range st.Runs() {
		if r.Purpose == "backfill" && r.Status != model.RunFailed {
			t.Fatalf("the run row must fail honestly: %+v", r)
		}
	}
}

// 正在删除的项目拒发起：账本马上就没了，落账没有去处。
func TestBackfillStartRefusedWhileDeleting(t *testing.T) {
	ex := &backfillAPIExec{body: `{"title":"t","summary":"s","doc":"d","severity_note":"n","profile":{"impact":"i"}}`}
	s, st, mux := newBatchServer(t, ex)
	f := addVerifyFact(t, st, "vuln")

	s.SetDeleting(true)
	if code, _ := backfillPost(t, mux, f.ID); code != http.StatusConflict {
		t.Fatalf("start while deleting = %d, want 409", code)
	}
	s.SetDeleting(false)
	if ex.entries != 0 || len(st.Runs()) != 0 {
		t.Fatalf("a refused start left state behind: turns=%d runs=%d", ex.entries, len(st.Runs()))
	}
	if code, _ := backfillPost(t, mux, f.ID); code != http.StatusAccepted {
		t.Fatalf("start after undelete = %d, want 202", code)
	}
	waitFor(t, 5*time.Second, func() bool {
		got, _ := st.FactByID(f.ID)
		return got.Profile != nil
	})
}

// 没有校验器（没有节点）时入口明说未启用，不是 500。
func TestBackfillStartsWithoutVerifierAnswers503(t *testing.T) {
	s, st, mux := newBatchServer(t, &backfillAPIExec{})
	f := addVerifyFact(t, st, "vuln")
	saved := s.Verifier
	s.Verifier = nil
	if code, _ := backfillPost(t, mux, f.ID); code != http.StatusServiceUnavailable {
		t.Fatalf("start without a verifier = %d, want 503", code)
	}
	s.Verifier = saved
}

// supportPurpose 把 backfill 认作辅助运行：这是内核 api.go 里那行钩子的全部
// 载体。钩子被改掉（比如去掉 backfill）时这条先红——指挥官/执行者会话就会
// 看见补写运行、把它算进意图历史与用量。
func TestBackfillIsASupportPurpose(t *testing.T) {
	if !supportPurpose("backfill") {
		t.Fatal("a backfill run must be invisible on the commander/executor surface (supportPurpose)")
	}
}
