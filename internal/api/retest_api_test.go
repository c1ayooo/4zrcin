package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/verifier"
)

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

// POST /api/facts/{id}/retest：202 已排队；跑完结论落台账与复核记录（映射）；
// 未知 id 404；资格不符（note 类）409。
func TestRetestEndpoints(t *testing.T) {
	ex := &batchExec{retestBody: `{"status":"reproduced","note":"仍可复现","proof":"p"}`}
	_, st, mux := newBatchServer(t, ex)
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
	if reviews[0].Verdict != "pass" {
		t.Fatalf("mapped verdict = %s, want pass", reviews[0].Verdict)
	}

	// GET：历史与状态原样带出。
	code, rows2 := retestGet(t, mux, f.ID)
	if code != http.StatusOK || len(rows2) != 1 || rows2[0].Status != model.RetestReproduced {
		t.Fatalf("get retests = %d %+v", code, rows2)
	}

	// 404：不存在的 id。
	if code, _ := retestPost(t, mux, "f_nope"); code != http.StatusNotFound {
		t.Fatalf("unknown id = %d", code)
	}
	if code, _ := retestGet(t, mux, "f_nope"); code != http.StatusOK {
		t.Fatalf("unknown id list = %d, want empty 200", code)
	}

	// 409：资格不符（note 不可复测）。
	note := addVerifyFact(t, st, "note")
	if code, _ := retestPost(t, mux, note.ID); code != http.StatusConflict {
		t.Fatalf("note retest = %d, want 409", code)
	}
}

// 没有历史的事实时，台账接口回空数组而不是 JSON null：前端按
// FactRetest[] 读这个字段（类型里没有 null），处理函数的注释也承诺了空数组。
// 复现的是 Store.Retests 返回 nil 切片、被直接写成 null 的那一版。
func TestRetestListIsEmptyArrayNotJSONNull(t *testing.T) {
	_, st, mux := newBatchServer(t, &batchExec{})
	f := addVerifyFact(t, st, "vuln")

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/facts/"+f.ID+"/retests", nil))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"retests":[]}` {
		t.Fatalf("empty history = %d %s, want {\"retests\":[]}", rec.Code, rec.Body.String())
	}
}

// 已有进行中的复测（台账）时再发起：409，错误带进行中那条的编号。
func TestRetestStartRejectsAlreadyInProgress(t *testing.T) {
	ex := &batchExec{block: make(chan struct{}), retestBody: `{"status":"reproduced","note":"n"}`}
	_, st, mux := newBatchServer(t, ex)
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
	waitFor(t, 5*time.Second, func() bool {
		rows := st.Retests(f.ID)
		return len(rows) == 1 && rows[0].Status != model.RetestInProgress
	})
}

// 与复核互斥：复测运行中发起复核 409（共享 Verifier 的运行互斥）。
func TestRetestBlocksReviewWhileRunning(t *testing.T) {
	ex := &batchExec{block: make(chan struct{}), retestBody: `{"status":"reproduced","note":"n"}`}
	_, st, mux := newBatchServer(t, ex)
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
	// 同上：等复测落账，清理不与后台写入抢临时目录。
	waitFor(t, 5*time.Second, func() bool {
		rows := st.Retests(f.ID)
		return len(rows) == 1 && rows[0].Status != model.RetestInProgress
	})
}

// S3 评审乙-1a 的发起闸：复测是对外执行，窗口关闭（run_window）与模型故障
// 暂停（provider_fault）期间发起要 409——窗口的 409 带下一次开启时间，故障
// 的 409 带类别；操作员自己的暂停（manual）不拦，仍 202。复现的失败：没有
// 闸时窗口外的复测会照跑，违反授权窗口；故障模型上再跑一轮白烧额度。
func TestRetestStartGatedByRunWindowAndProviderFault(t *testing.T) {
	ex := &batchExec{retestBody: `{"status":"reproduced","note":"仍可复现"}`}

	// 窗口关闭：409 带 run_window_next_start。
	s, st, mux := newBatchServer(t, ex)
	f := addVerifyFact(t, st, "vuln")
	s.SetRunWindow(mustWindowSchedule(t, utcWindow("08:00", "22:00")), func() time.Time {
		return time.Date(2026, 6, 1, 23, 0, 0, 0, time.UTC)
	})
	s.pauseCause = pauseCauseRunWindow
	s.SetPaused(true)
	if code, out := retestPost(t, mux, f.ID); code != http.StatusConflict ||
		!strings.Contains(out["error"].(string), "2026-06-02") {
		t.Fatalf("window-closed start = %d %v, want 409 naming the next start", code, out)
	}

	// 模型故障暂停：409 带类别。provider_fault 的分类要求 Project 非空且
	// 未被落盘暂停（运行态暂停）——用 binding 夹具构造这个形状。
	bs, bp := newBindingServer(t)
	bs.Exec = ex
	bs.Project = bp
	bs.Verifier = verifier.New(bp.Store, ex, bp.CaseDir)
	f2 := addVerifyFact(t, bp.Store, "vuln")
	mux2 := http.NewServeMux()
	bs.Register(mux2)
	bs.pauseCause = "" // provider_fault 是运行态：不落 manifest
	bs.SetPaused(true)
	bs.setModelFaultClass("quota")
	if code, out := retestPost(t, mux2, f2.ID); code != http.StatusConflict ||
		!strings.Contains(out["error"].(string), "quota") {
		t.Fatalf("provider-fault start = %d %v, want 409 naming the class", code, out)
	}

	// 操作员手动暂停：不拦——显式动作由操作员自己负责。
	s3, st3, mux3 := newBatchServer(t, ex)
	f3 := addVerifyFact(t, st3, "vuln")
	s3.pauseCause = pauseCauseManual
	s3.SetPaused(true)
	if code, out := retestPost(t, mux3, f3.ID); code != http.StatusAccepted {
		t.Fatalf("manual-pause start = %d %v, want 202", code, out)
	}
	// 202 只是排队：复测在后台跑完才结束测试，否则它还在往临时目录里写
	// 文件时清理就先跑了（t.TempDir 的 RemoveAll 会撞上「directory not
	// empty」）。
	waitFor(t, 5*time.Second, func() bool {
		rows := st3.Retests(f3.ID)
		return len(rows) == 1 && rows[0].Status != model.RetestInProgress
	})
}

// S3 第 3 条的收口面：窗口关闭取消在跑的复测（取消原因经收口进「无法确认」
// 备注），同刻在跑的复核不被该快照取消（D137 不破）；复测跑着时窗口快照的
// 取消计数为 1（「项目有在跑的运行」按登记处加总）。
func TestWindowCloseCancelsRetestButNotReview(t *testing.T) {
	ex := &batchExec{retestBody: `{"status":"reproduced","note":"仍可复现"}`}
	s, _, _ := newBatchServer(t, ex)

	var retestCanceled, reviewCanceled int
	releaseRetest := s.TrackRetestRun("r_rt", func() { retestCanceled++ })
	releaseReview := s.TrackReviewRun("r_rv", func() { reviewCanceled++ })
	defer releaseRetest()
	defer releaseReview()

	if !s.Lifecycle.RunActive("r_rt") || !s.Lifecycle.RunActive("r_rv") {
		t.Fatal("both runs must be active before the window closes")
	}
	if n := s.CancelIntentRunsWithCause(model.CancelCausePause, "运行窗口已到暂停时间"); n != 1 {
		t.Fatalf("window sweep canceled %d runs, want exactly the retest", n)
	}
	if retestCanceled != 1 || reviewCanceled != 0 {
		t.Fatalf("retest=%d review=%d, want the retest canceled and the review untouched", retestCanceled, reviewCanceled)
	}
	if cause := releaseRetest(); cause != model.CancelCausePause {
		t.Fatalf("retest settle cause = %q, want %q (feeds the inconclusive note)", cause, model.CancelCausePause)
	}
}
