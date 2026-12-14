package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
	"github.com/c1ayooo/4zrcin/internal/verifier"
)

// retestAPIExec stands in for the harness behind both support runs: a retest
// turn writes retest.json, a review turn writes review.json, and either can be
// held in flight so a test can look at the ledger mid-run.
type retestAPIExec struct {
	block   chan struct{}
	body    string
	reviews int
	retests int
}

func (e *retestAPIExec) Name() string { return "retest-api-stub" }

func (e *retestAPIExec) Run(ctx context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
	artifact, purpose := verifier.RetestVerdictPath, "retest"
	if req.Purpose != "retest" {
		artifact, purpose = verifier.VerdictPath, "review"
	}
	if purpose == "retest" {
		e.retests++
	} else {
		e.reviews++
	}
	if e.block != nil {
		select {
		case <-e.block:
		case <-ctx.Done():
			return executor.Result{ExitCode: 1}, ctx.Err()
		}
	}
	if e.body != "" {
		if err := os.WriteFile(filepath.Join(req.WorkDir, artifact), []byte(e.body), 0o644); err != nil {
			return executor.Result{ExitCode: 1}, err
		}
	}
	return executor.Result{ExitCode: 0}, nil
}

// newRetestServer is newBatchServer under the retest tests' name: the kernel's
// Register already mounts the product routes (api.go), so the retest endpoints
// are on the same mux as the review ones.
func newRetestServer(t *testing.T, ex executor.Executor) (*Server, *store.Store, *http.ServeMux) {
	t.Helper()
	return newBatchServer(t, ex)
}

func retestPost(t *testing.T, mux *http.ServeMux, id string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/facts/"+id+"/retest", nil))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func retestGet(t *testing.T, mux *http.ServeMux, id string) (int, []model.Retest) {
	t.Helper()
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/facts/"+id+"/retests", nil))
	if rec.Code != http.StatusOK {
		return rec.Code, nil
	}
	var out struct {
		Retests []model.Retest `json:"retests"`
	}
	if json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		return rec.Code, nil
	}
	return rec.Code, out.Retests
}

func retestSettled(st *store.Store, factID string) bool {
	rows := st.Retests(factID)
	return len(rows) > 0 && rows[0].Status != model.RetestInProgress
}

// POST /api/facts/{id}/retest：202 已排队；跑完结论落台账与复核记录（映射）；
// 未知 id 404；资格不符（note 类）409。
func TestRetestEndpoints(t *testing.T) {
	ex := &retestAPIExec{body: `{"status":"reproduced","note":"仍可复现","proof":"p"}`}
	_, st, mux := newRetestServer(t, ex)
	f := addVerifyFact(t, st, "vuln")

	code, out := retestPost(t, mux, f.ID)
	if code != http.StatusAccepted || out["queued"] != true {
		t.Fatalf("start = %d %v", code, out)
	}
	waitFor(t, 5*time.Second, func() bool { return len(st.Reviews(f.ID)) == 1 })
	rows := st.Retests(f.ID)
	if len(rows) != 1 || rows[0].Status != model.RetestReproduced {
		t.Fatalf("retest rows = %+v", rows)
	}
	reviews := st.Reviews(f.ID)
	if reviews[0].Verdict != "pass" || reviews[0].VerifierRun != rows[0].RunID {
		t.Fatalf("mapped review = %+v, want pass bound to the retest run", reviews[0])
	}
	if ex.retests != 1 || ex.reviews != 0 {
		t.Fatalf("turns: retest=%d review=%d, want one retest turn", ex.retests, ex.reviews)
	}

	// GET：历史与状态原样带出。
	code, rows2 := retestGet(t, mux, f.ID)
	if code != http.StatusOK || len(rows2) != 1 || rows2[0].Status != model.RetestReproduced || rows2[0].ID != rows[0].ID {
		t.Fatalf("get retests = %d %+v", code, rows2)
	}

	// 404：不存在的 id。
	if code, _ := retestPost(t, mux, "f_nope"); code != http.StatusNotFound {
		t.Fatalf("unknown id = %d, want 404", code)
	}
	if code, rows3 := retestGet(t, mux, "f_nope"); code != http.StatusOK || len(rows3) != 0 {
		t.Fatalf("unknown id list = %d %+v, want empty 200", code, rows3)
	}

	// 409：资格不符（note 不可复测）。
	note := addVerifyFact(t, st, "note")
	if code, _ := retestPost(t, mux, note.ID); code != http.StatusConflict {
		t.Fatalf("note retest = %d, want 409", code)
	}
	if ex.retests != 1 {
		t.Fatalf("a refused start ran %d turn(s)", ex.retests-1)
	}
}

// 没有历史的事实时，台账接口回空数组而不是 JSON null：前端按 FactRetest[]
// 读这个字段（类型里没有 null），处理函数的注释也承诺了空数组。复现的是
// Store.Retests 返回 nil 切片、被直接写成 null 的那一版。
func TestRetestListIsEmptyArrayNotJSONNull(t *testing.T) {
	_, st, mux := newRetestServer(t, &retestAPIExec{})
	f := addVerifyFact(t, st, "vuln")

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/facts/"+f.ID+"/retests", nil))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"retests":[]}` {
		t.Fatalf("empty history = %d %s, want {\"retests\":[]}", rec.Code, rec.Body.String())
	}
}

// 已有进行中的复测（台账）时再发起：409，错误带进行中那条的编号。
func TestRetestStartRejectsAlreadyInProgress(t *testing.T) {
	ex := &retestAPIExec{block: make(chan struct{}), body: `{"status":"reproduced","note":"n"}`}
	_, st, mux := newRetestServer(t, ex)
	f := addVerifyFact(t, st, "vuln")

	if code, _ := retestPost(t, mux, f.ID); code != http.StatusAccepted {
		t.Fatalf("first start = %d", code)
	}
	waitFor(t, 5*time.Second, func() bool {
		rows := st.Retests(f.ID)
		return len(rows) == 1 && rows[0].Status == model.RetestInProgress
	})
	code, out := retestPost(t, mux, f.ID)
	if code != http.StatusConflict {
		t.Fatalf("double start = %d %v", code, out)
	}
	if reason, _ := out["error"].(string); !strings.Contains(reason, "rt_") {
		t.Fatalf("409 should name the in-flight retest: %v", out)
	}
	close(ex.block)
	// 等在跑的复测落账再结束：它还在往临时目录里写文件时清理会撞上
	// t.TempDir 的 RemoveAll。
	waitFor(t, 5*time.Second, func() bool { return retestSettled(st, f.ID) })
}

// 与复核互斥：复测运行中发起复核 409（共享 Verifier 的运行互斥）。
func TestRetestBlocksReviewWhileRunning(t *testing.T) {
	ex := &retestAPIExec{block: make(chan struct{}), body: `{"status":"reproduced","note":"n"}`}
	_, st, mux := newRetestServer(t, ex)
	f := addVerifyFact(t, st, "vuln")

	if code, _ := retestPost(t, mux, f.ID); code != http.StatusAccepted {
		t.Fatal("fixture start failed")
	}
	waitFor(t, 5*time.Second, func() bool {
		rows := st.Retests(f.ID)
		return len(rows) == 1 && rows[0].Status == model.RetestInProgress
	})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/facts/"+f.ID+"/verify", nil))
	if rec.Code != http.StatusConflict {
		t.Fatalf("review while retesting = %d", rec.Code)
	}
	close(ex.block)
	waitFor(t, 5*time.Second, func() bool { return retestSettled(st, f.ID) })
}

// 复测要调模型也要打目标：项目暂停或正在删除时发起回 409，不排队、不留
// 运行行。防的失败：先答 202、运行在登记处被暂停拒绝、立刻按「无法确认」
// 收口——操作员点一下，台账里多一条没跑过的结论。
func TestRetestStartRefusedWhilePausedOrDeleting(t *testing.T) {
	ex := &retestAPIExec{body: `{"status":"reproduced","note":"n"}`}
	s, st, mux := newRetestServer(t, ex)
	f := addVerifyFact(t, st, "vuln")

	s.SetPaused(true)
	if code, _ := retestPost(t, mux, f.ID); code != http.StatusConflict {
		t.Fatalf("start while paused = %d, want 409", code)
	}
	s.SetPaused(false)
	s.SetDeleting(true)
	if code, _ := retestPost(t, mux, f.ID); code != http.StatusConflict {
		t.Fatalf("start while deleting = %d, want 409", code)
	}
	s.SetDeleting(false)

	if ex.retests != 0 || len(st.Runs()) != 0 || len(st.Retests(f.ID)) != 0 {
		t.Fatalf("a refused start left state behind: turns=%d runs=%d retests=%d", ex.retests, len(st.Runs()), len(st.Retests(f.ID)))
	}
	// 恢复之后同一条请求照常排队。
	if code, _ := retestPost(t, mux, f.ID); code != http.StatusAccepted {
		t.Fatalf("start after resume = %d, want 202", code)
	}
	waitFor(t, 5*time.Second, func() bool { return retestSettled(st, f.ID) })
}

// 运行窗口关闭期间复测被拒，原因带下次开启时间——操作员据此决定等窗口还是
// 手动继续；其它暂停仍是通用句子。
func TestRetestStartRefusedOutsideTheRunWindow(t *testing.T) {
	ex := &retestAPIExec{body: `{"status":"reproduced","note":"n"}`}
	s, st, mux := newRetestServer(t, ex)
	f := addVerifyFact(t, st, "vuln")
	clock := windowAt(t, "2026-03-10T10:00:00Z")
	armWindow(t, s, utcWindow("08:00", "22:00"), &clock)
	clock = windowAt(t, "2026-03-10T22:30:00Z")
	s.runWindowTick()

	code, out := retestPost(t, mux, f.ID)
	if code != http.StatusConflict {
		t.Fatalf("start outside the window = %d %v, want 409", code, out)
	}
	reason, _ := out["error"].(string)
	if !strings.Contains(reason, "运行窗口已关闭") || !strings.Contains(reason, "2026-03-11T08:00:00Z") {
		t.Fatalf("refusal = %q, want the window sentence naming the next start", reason)
	}
	if ex.retests != 0 || len(st.Retests(f.ID)) != 0 {
		t.Fatalf("a refused start left state behind: turns=%d rows=%d", ex.retests, len(st.Retests(f.ID)))
	}
	// The window opening releases the pause; the same request is queued then.
	clock = windowAt(t, "2026-03-11T08:00:01Z")
	s.runWindowTick()
	if code, _ := retestPost(t, mux, f.ID); code != http.StatusAccepted {
		t.Fatalf("start after the window opened = %d, want 202", code)
	}
	waitFor(t, 5*time.Second, func() bool { return retestSettled(st, f.ID) })
}

// 没有校验器（没有节点）时入口明说未启用，不是 500。
func TestRetestStartsWithoutVerifierAnswers503(t *testing.T) {
	s, st, mux := newRetestServer(t, &retestAPIExec{})
	f := addVerifyFact(t, st, "vuln")
	s.Verifier = nil
	if code, _ := retestPost(t, mux, f.ID); code != http.StatusServiceUnavailable {
		t.Fatalf("start without a verifier = %d, want 503", code)
	}
}
