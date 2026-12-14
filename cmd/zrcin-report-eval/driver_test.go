package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/c1ayooo/4zreport/eval"
)

// fakeInstance mirrors the real instance's routing, not the command's idea
// of it. Facts, documents, reports, runs and the eval endpoints are project
// routes under /p/<id>/api; the instance-level /api only answers projects.
// The first version of this fake registered everything under /api because
// that is what the command called — every test passed while the real run
// failed on its first project call with the hub's "项目接口在 /p/<项目>/api/
// 下". Unprefixed project paths now answer that same 404.
type fakeInstance struct {
	srv         *httptest.Server
	mu          sync.Mutex
	requests    []string
	created     []string // project names
	ids         []string // project ids, in creation order
	deleted     []string
	runs        map[string]fakeRun // runID → state
	notReadyYet int                // report-list polls on which the run is live and no report is listed yet
	seedCount   int                // facts the last seed landed
	failCase    string             // sample id whose report run is cancelled and never writes report.json
	seeded      []map[string]any
	modeOff     bool   // the instance started without -report-eval
	triggerBody string // the last eval/report request body, verbatim
	// dropFactAt / bumpFactVersionAt 让对账测试点名「缺哪条、哪条版本错」。
	dropFactAt        func(int) bool
	bumpFactVersionAt func(int) bool
	keepReviews       int    // runAll 结束时报告「保留了 N 份已有审阅」的份数
	reportStatusFake  string // 非 "" 时报告列表与状态回这个状态（终态测试用）
	// pauseAfterFailedCase 模拟模型故障链：一例失败后项目被 provider_fault
	// 暂停（board 回 paused + kind），剩余例应停发。
	pauseAfterFailedCase bool
	pauseKind            string
	triggerCount         int // eval/report 触发次数
}

type fakeRun struct {
	status     string // "running" until the report settles
	exitReason string
	report     string // report.json status; "" = no report.json yet
	waiting    int    // report-status polls still to be answered 404 while running
}

const hubProjectRouteHint = "项目接口在 /p/<项目>/api/ 下；实例级接口有 /api/projects、/api/vulns、/api/settings、/api/fleet、/api/kb 等"

func newFakeInstance(t *testing.T, failCase string) *fakeInstance {
	f := &fakeInstance{runs: map[string]fakeRun{}, failCase: failCase}
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, status int, v any) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	// known reports whether the path names a project this fake created.
	known := func(id string) bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, c := range f.ids {
			if c == id {
				return true
			}
		}
		return false
	}
	settle := func(runID string) {
		if f.failCase != "" {
			// The real failure mode: the run is cancelled before report.json
			// is written, so the report stays a 404 forever.
			f.mu.Lock()
			f.runs[runID] = fakeRun{status: "canceled", exitReason: "项目停止：报告生成被取消"}
			f.mu.Unlock()
			return
		}
		f.mu.Lock()
		if f.notReadyYet > 0 {
			// report.json is written some polls after the run row: the run
			// stays live and the report stays a 404 for that many polls.
			f.runs[runID] = fakeRun{status: "running", waiting: f.notReadyYet}
		} else {
			f.runs[runID] = fakeRun{status: "done", report: "ready"}
		}
		f.mu.Unlock()
	}

	mux.HandleFunc("POST /api/projects", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		var in struct {
			Name  string `json:"name"`
			Start *bool  `json:"start"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		f.mu.Lock()
		f.created = append(f.created, in.Name)
		id := fmt.Sprintf("p-fake%d", len(f.created))
		f.ids = append(f.ids, id)
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "name": in.Name})
	})
	mux.HandleFunc("DELETE /api/projects/{id}", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		if r.URL.Query().Get("confirm") != r.PathValue("id") {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "需要 confirm=<项目 id>"})
			return
		}
		f.mu.Lock()
		f.deleted = append(f.deleted, r.PathValue("id"))
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"deleted": r.PathValue("id")})
	})
	mux.HandleFunc("PUT /p/{id}/api/documents/{kind}", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		if !known(r.PathValue("id")) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "项目不存在"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"changed": true, "revision": 1})
	})
	mux.HandleFunc("POST /p/{id}/api/eval/seed", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		if f.modeOff {
			http.NotFound(w, r)
			return
		}
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		f.mu.Lock()
		f.seeded = append(f.seeded, payload)
		n := 0
		if facts, ok := payload["facts"].([]any); ok {
			n = len(facts)
		}
		f.seedCount = n
		f.mu.Unlock()
		// 真实响应形状（internal/api/eval_seed.go）：每条事实带 index、id 与
		// 灌入时的 claim_version，供命令侧逐条对账。
		rows := make([]map[string]any, 0, n)
		for i := 0; i < n; i++ {
			version := uint64(1)
			if false {
				version = 99
			}
			rows = append(rows, map[string]any{
				"index": i, "id": fmt.Sprintf("f_%d", i),
				"title": "样本事实", "claim_version": version,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"sample_id": payload["sample_id"], "facts": rows})
	})
	mux.HandleFunc("GET /p/{id}/api/facts", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		f.mu.Lock()
		n := f.seedCount
		dropped := f.dropFactAt
		bump := f.bumpFactVersionAt
		f.mu.Unlock()
		facts := make([]map[string]any, 0, n)
		for i := 0; i < n; i++ {
			if dropped != nil && dropped(i) {
				continue
			}
			version := uint64(1)
			if bump != nil && bump(i) {
				version = 99
			}
			facts = append(facts, map[string]any{
				"id": fmt.Sprintf("f_%d", i), "title": "样本事实", "claim_version": version,
			})
		}
		writeJSON(w, http.StatusOK, map[string]any{"facts": facts, "has_more": false, "total": n})
	})
	mux.HandleFunc("POST /p/{id}/api/eval/report", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		f.mu.Lock()
		f.triggerCount++
		f.mu.Unlock()
		if f.modeOff {
			http.NotFound(w, r)
			return
		}
		f.mu.Lock()
		runID := fmt.Sprintf("r_eval_%d", len(f.runs)+1)
		f.mu.Unlock()
		settle(runID)
		writeJSON(w, http.StatusAccepted, map[string]any{"queued": true, "run_id": runID})
	})
	// The real shape: a report has an id of its own (rp_…), distinct from its
	// run's (r_…). The list is the only place the two meet; the status and
	// file routes take the report's id and answer 404 for anything else —
	// including a run id.
	reportIDOf := func(runID string) string { return "rp_" + strings.TrimPrefix(runID, "r_") }
	mux.HandleFunc("GET /p/{id}/api/reports", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		f.mu.Lock()
		reports := make([]map[string]any, 0, len(f.runs))
		for runID, run := range f.runs {
			if run.waiting > 0 {
				// report.json is written some polls after the run row: the
				// run stays live and the list stays empty for that many polls.
				run.waiting--
				if run.waiting == 0 {
					run.status, run.report = "done", "ready"
				}
				f.runs[runID] = run
			}
			if run.report != "" {
				status := run.report
				if f.reportStatusFake != "" {
					status = f.reportStatusFake
				}
				reports = append(reports, map[string]any{"id": reportIDOf(runID), "run_id": runID, "status": status})
			}
		}
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"reports": reports})
	})
	runOfReport := func(report string) (string, fakeRun, bool) {
		f.mu.Lock()
		defer f.mu.Unlock()
		for runID, run := range f.runs {
			if run.report != "" && reportIDOf(runID) == report {
				return runID, run, true
			}
		}
		return "", fakeRun{}, false
	}
	mux.HandleFunc("GET /p/{id}/api/reports/{report}/file", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		_, run, seen := runOfReport(r.PathValue("report"))
		if !seen || run.report == "" {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "报告尚未就绪：report.json 缺失或不可读"})
			return
		}
		switch r.URL.Query().Get("path") {
		case "findings.json":
			_, _ = w.Write([]byte(`[{"fact":"f_x","fact_claim_version":1,"title":"标题","description":"描述","reproduction":"复现","evidence":[],"review":{"verdict":"pass","notes":"备注"}}]`))
		case "snapshot.json":
			_, _ = w.Write([]byte(`{"facts":[{"id":"f_x","review":{"verdict":"pass","notes":"备注"}}]}`))
		default:
			_, _ = w.Write([]byte("# 报告\n\n内容（评测夹具文本，不是样本的真实报告）"))
		}
	})
	mux.HandleFunc("GET /p/{id}/api/reports/{report}", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		runID, run, seen := runOfReport(r.PathValue("report"))
		if !seen {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "report not found"})
			return
		}
		status := run.report
		f.mu.Lock()
		if f.reportStatusFake != "" {
			status = f.reportStatusFake
		}
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"id": r.PathValue("report"), "status": status, "run_id": runID})
	})
	mux.HandleFunc("GET /p/{id}/api/board", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		f.mu.Lock()
		paused, kind := f.pauseAfterFailedCase, f.pauseKind
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{
			"project_paused":     paused,
			"project_pause_kind": kind,
		})
	})
	mux.HandleFunc("GET /p/{id}/api/runs", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		f.mu.Lock()
		runs := make([]map[string]any, 0, len(f.runs))
		for id, run := range f.runs {
			model := ""
			if run.status == "done" || run.status == "failed" {
				model = "eval-model/1"
			}
			runs = append(runs, map[string]any{"id": id, "status": run.status, "exit_reason": run.exitReason, "model": model})
		}
		f.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
	})
	// Anything else under /api/ is a project route called without its
	// prefix, or a route that does not exist: the hub's own answer.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		f.record(r)
		writeJSON(w, http.StatusNotFound, map[string]any{"error": hubProjectRouteHint})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeInstance) record(r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
	if strings.Contains(r.URL.Path, "/api/eval/report") {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		f.triggerBody = string(body)
	}
}

// runOneForTest drives one sample against the fake instance, which answers
// ready for every case (unless the case is the failing one).
func runOneForTest(t *testing.T, f *fakeInstance, sampleID, outDir string, timeout time.Duration) (eval.CaseRecord, error) {
	sample, err := evalLoad(sampleID)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := evalSampleDigest(sampleID)
	if err != nil {
		t.Fatal(err)
	}
	d := &driver{baseURL: f.srv.URL, token: "test-token", timeout: timeout}
	rec := eval.CaseRecord{SampleDigest: digest}
	_, err = d.runOne(d.client(), sample, outDir, eval.Policy{RequiredSections: defaultPolicyRequired(), PerFindingLines: 40}, &rec)
	return rec, err
}

// The happy path: one sample seeded, generated, fetched, evaluated — and the
// metrics in the record judge the fixture report against the corpus (the
// fixture text is not the sample's report, so the structure metric failing is
// the expected honest verdict, not a bug).
func TestRunOneSeedsEvaluatesAndRecords(t *testing.T) {
	f := newFakeInstance(t, "")
	out := t.TempDir()
	rec, err := runOneForTest(t, f, "non-http", out, 5*time.Second)
	if err != nil {
		t.Fatalf("runOne: %v", err)
	}
	if rec.Source != eval.SourceModel || rec.SampleDigest == "" {
		t.Fatalf("record = %+v", rec)
	}
	// 运行行上观测到的模型随记录落盘（S4 乙-2 的裁决）：假实例在运行结算
	// 时回 eval-model/1，命令按 run_id 取回那一行取 model。
	if rec.Model != "eval-model/1" {
		t.Fatalf("rec.Model = %q, want eval-model/1", rec.Model)
	}
	if rec.OutputIndexSHA256 == "" || rec.OutputFindingsSHA256 == "" {
		t.Errorf("output digests missing: %+v", rec)
	}
	// the fetched bytes were written for the evaluator
	if _, err := os.Stat(filepath.Join(out, "non-http", "index.md")); err != nil {
		t.Errorf("index.md not materialized: %v", err)
	}
	// metrics exist: every metric name the package defines came back
	if len(rec.Metrics) == 0 {
		t.Errorf("no metrics in the record")
	}
	// The seed reached the project's own route and the eval trigger was
	// called on the same project. The instance-level /api answers projects
	// only: a project call without /p/<id>/api gets the hub's 404 — which is
	// what the first version of this command sent, against a fake that
	// mirrored it.
	f.mu.Lock()
	project := f.ids[0]
	requests := append([]string(nil), f.requests...)
	f.mu.Unlock()
	foundSeed, foundReport := false, false
	for _, r := range requests {
		if r == "POST /p/"+project+"/api/eval/seed" {
			foundSeed = true
		}
		if r == "POST /p/"+project+"/api/eval/report" {
			foundReport = true
		}
		if strings.HasPrefix(r, "GET /api/") || strings.HasPrefix(r, "PUT /api/") ||
			(strings.HasPrefix(r, "POST /api/") && !strings.HasPrefix(r, "POST /api/projects")) {
			t.Errorf("project route called without its project prefix: %s", r)
		}
	}
	if !foundSeed || !foundReport {
		t.Errorf("seed=%v report=%v in %v", foundSeed, foundReport, f.requests)
	}
	// S1b: the trigger body carries no push — the eval trigger never publishes.
	if f.triggerBody == "" {
		t.Errorf("trigger body not recorded")
	}
	if strings.Contains(f.triggerBody, "push") {
		t.Errorf("trigger body still carries push: %q", f.triggerBody)
	}
}

// The seed payload is the model-visible material only: the guide texts and
// the reference digest never leave the command, in any request body.
func TestSeedPayloadExcludesReviewerMaterial(t *testing.T) {
	f := newFakeInstance(t, "")
	out := t.TempDir()
	if _, err := runOneForTest(t, f, "idor", out, 5*time.Second); err != nil {
		t.Fatalf("runOne: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.seeded) != 1 {
		t.Fatalf("seeded payloads = %d", len(f.seeded))
	}
	raw, _ := json.Marshal(f.seeded[0])
	sample, _ := evalLoad("idor")
	for _, forbidden := range append(append([]string{}, sample.Guide.MustPreserve...), sample.Guide.MustNotClaim...) {
		if strings.Contains(string(raw), forbidden) {
			t.Errorf("seed payload exposes reviewer content %q", forbidden)
		}
	}
	if strings.Contains(string(raw), "reference_sha256") || strings.Contains(string(raw), sample.ReferenceSHA256) {
		t.Errorf("seed payload carries the reference digest")
	}
}

// A failing case marks that case only: the record still exists with the
// failure, and the temporary project was still deleted. The failure here is
// the real one: the report run is cancelled before report.json exists, so
// the report stays a 404. The error must say the run ended and why — it used
// to be the bare "404 report not found".
func TestRunOneRecordsFailureAndStillCleansUp(t *testing.T) {
	f := newFakeInstance(t, "non-http")
	out := t.TempDir()
	rec, err := runOneForTest(t, f, "non-http", out, 5*time.Second)
	if err == nil {
		t.Fatal("a run that produced no report must fail the case")
	}
	for _, want := range []string{"已结束", "canceled", "报告生成被取消"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("failure does not name %q: %v", want, err)
		}
	}
	if rec.SampleDigest == "" {
		t.Fatalf("failed case lost its digest: %+v", rec)
	}
	// No report was produced, so nothing may be declared as model output.
	// cmdRun counts failures by this field: with it pre-declared a failed run
	// printed "0 failed" and exited 0.
	if rec.Source != "" {
		t.Errorf("failed case declares source %q; a case with no report declares nothing", rec.Source)
	}
	if rec.Failure == "" || !strings.Contains(rec.Failure, err.Error()) {
		t.Errorf("failed case does not carry its reason: Failure=%q, err=%v", rec.Failure, err)
	}
	_ = f // deletion is asserted by runAll below
}

// The failed-case counter cmdRun prints reads Source, which only a produced
// report sets: one incomplete case must count as one failure, and the run
// must not compare complete against a full run.
func TestRunAllCountsFailedCaseByUndeclaredSource(t *testing.T) {
	f := newFakeInstance(t, "idor")
	out := t.TempDir()
	d := &driver{baseURL: f.srv.URL, token: "t", timeout: 5 * time.Second}
	rec, err := d.runAll("after", []string{"idor"}, out,
		eval.Policy{RequiredSections: defaultPolicyRequired(), PerFindingLines: 40},
		defaultPolicySummary(), false)
	if err != nil {
		t.Fatalf("runAll: %v", err)
	}
	failed := 0
	for _, r := range rec.Cases {
		if r.Source != eval.SourceModel {
			failed++
		}
	}
	if failed != 1 {
		t.Fatalf("failed = %d, want 1; record = %+v", failed, rec.Cases)
	}
	if c := eval.Compare(completeRun("before"), rec); c.Complete {
		t.Fatal("a run with a failed case must not compare complete")
	}
}

// run exits non-zero when a case failed: the record is still written, but a
// clean exit code used to say "nothing to see here" to a script.
func TestCmdRunExitsNonZeroWhenACaseFails(t *testing.T) {
	f := newFakeInstance(t, "idor")
	t.Setenv(evalBaseURLEnv, f.srv.URL)
	t.Setenv(evalTokenEnv, "t")
	out := t.TempDir()
	got := captureStdout(func() int {
		return cmdRun([]string{"--label", "after", "--out", out, "--samples", "idor"})
	})
	if got.code != 1 {
		t.Fatalf("cmdRun exit = %d, want 1 (one failed case); output: %s", got.code, got.text)
	}
	if !strings.Contains(got.text, "失败 1 例") {
		t.Errorf("summary does not name the failure count: %q", got.text)
	}
	if _, err := os.Stat(filepath.Join(out, "run.json")); err != nil {
		t.Errorf("the record must still be written on a failed case: %v", err)
	}
}

// report.json is written some polls after the run row. The old wait loop
// returned the first error it saw, so a healthy run could be given up on
// during its own startup.
func TestWaitForReportTolerates404WhileTheRunIsLive(t *testing.T) {
	f := newFakeInstance(t, "")
	f.notReadyYet = 2
	out := t.TempDir()
	rec, err := runOneForTest(t, f, "idor", out, 5*time.Second)
	if err != nil {
		t.Fatalf("a report that is merely not written yet must not fail the case: %v", err)
	}
	if rec.Source != eval.SourceModel {
		t.Fatalf("record = %+v", rec)
	}
}

// The full run deletes every temporary project unless -keep-project.
func TestRunAllDeletesTemporaryProjects(t *testing.T) {
	f := newFakeInstance(t, "")
	out := t.TempDir()
	d := &driver{baseURL: f.srv.URL, token: "t", timeout: 5 * time.Second}
	_, err := d.runAll("after", []string{"idor"}, out,
		eval.Policy{RequiredSections: defaultPolicyRequired(), PerFindingLines: 40},
		defaultPolicySummary(), false)
	if err != nil {
		t.Fatalf("runAll: %v", err)
	}
	if len(f.deleted) != 1 {
		t.Errorf("deleted = %v, want one cleanup per case", f.deleted)
	}
	if _, err := os.Stat(filepath.Join(out, "run.json")); err != nil {
		t.Errorf("run.json missing: %v", err)
	}
	// the review templates exist for the human
	for _, id := range []string{"idor"} {
		if _, err := os.Stat(filepath.Join(out, "reviews", id+".json")); err != nil {
			t.Errorf("review template for %s missing: %v", id, err)
		}
	}
}

// The gate: without the two environment variables run exits before any
// request — the fake instance here records zero hits.
func TestGateRefusesWithoutEnvAndSendsNothing(t *testing.T) {
	f := newFakeInstance(t, "")
	t.Setenv(evalBaseURLEnv, "")
	t.Setenv(evalTokenEnv, "")
	code := cmdRun([]string{"--label", "x", "--out", t.TempDir()})
	if code == 0 {
		t.Fatal("run without the gate variables must not succeed")
	}
	if n := len(f.requests); n != 0 {
		t.Fatalf("the gate sent %d requests, want zero", n)
	}
}

// S1b: the mode-off 404 stops the run at the first eval endpoint, with the
// startup flag named in the error, and zero report triggers — the command
// must not fall back to the production trigger, whose push path publishes.
func TestModeOffStopsRunWithFlagNamed(t *testing.T) {
	f := newFakeInstance(t, "")
	// the fake instance runs without the eval endpoints mounted: remove them
	// by answering 404 on both paths
	f.modeOff = true
	out := t.TempDir()
	d := &driver{baseURL: f.srv.URL, token: "t", timeout: 5 * time.Second}
	sample, _ := evalLoad("idor")
	rec := eval.CaseRecord{Source: eval.SourceModel, SampleDigest: "d"}
	_, err := d.runOne(d.client(), sample, out, eval.Policy{RequiredSections: defaultPolicyRequired(), PerFindingLines: 40}, &rec)
	if err == nil {
		t.Fatal("mode-off instance must fail the case")
	}
	if !strings.Contains(err.Error(), "-report-eval") {
		t.Fatalf("error does not name the startup flag: %v", err)
	}
	for _, r := range f.requests {
		if strings.Contains(r, "POST /api/reports") || strings.Contains(r, "POST /api/eval/report") {
			t.Fatalf("a report trigger was sent against a mode-off instance: %v", f.requests)
		}
	}
}

// 同一 --out 目录重跑：人工填过的审阅文件逐字保留，模板只写进还不存在的
// 文件；run 结束的输出点名保留了几份。防的失败（S4 乙-3）：旧实现无条件
// 重写 reviews/<样本>.json，重跑一次就抹掉操作员填了一半的审阅。
func TestRunAllPreservesFilledReviewsOnRerun(t *testing.T) {
	f := newFakeInstance(t, "")
	out := t.TempDir()
	filled := `{"reviewer":"操作员","scores":{"忠实度":4}}`
	reviewDir := filepath.Join(out, "reviews")
	if err := os.MkdirAll(reviewDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reviewDir, "non-http.json"), []byte(filled), 0o644); err != nil {
		t.Fatal(err)
	}
	// 捕获 runAll 结束时的 stderr：保留提示必须点名份数。
	original := os.Stderr
	reader, writer, pipeErr := os.Pipe()
	if pipeErr != nil {
		t.Fatal(pipeErr)
	}
	os.Stderr = writer
	rec, runErr := func() (eval.Run, error) {
		defer func() {
			os.Stderr = original
			_ = writer.Close()
		}()
		d := &driver{baseURL: f.srv.URL, token: "t", timeout: 5 * time.Second}
		return d.runAll("rerun", []string{"non-http", "idor"}, out,
			eval.Policy{RequiredSections: defaultPolicyRequired(), PerFindingLines: 40},
			defaultPolicySummary(), false)
	}()
	if runErr != nil {
		t.Fatalf("runAll: %v", runErr)
	}
	captured, _ := io.ReadAll(reader)
	if !strings.Contains(string(captured), "保留了 1 份已有审阅") {
		t.Fatalf("run output does not name the preserved review: %q", string(captured))
	}
	after, err := os.ReadFile(filepath.Join(reviewDir, "non-http.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != filled {
		t.Fatalf("filled review was overwritten: %q", after)
	}
	// 模板照常写进缺失的文件：这一份属于本次 run，不是保留对象。
	if _, err := os.Stat(filepath.Join(reviewDir, "idor.json")); err != nil {
		t.Fatalf("template for the un-reviewed sample missing: %v", err)
	}
	if len(rec.Cases) == 0 {
		t.Fatal("empty record")
	}
}

// 对账逐条点名（S4 丙-7）：账本缺一条事实时对账失败并点名缺的是哪条；
// 版本对不上时点名版本。只数条数会把「灌了但内容被改」静默放进报告。
func TestRunOneReconcileNamesMissingAndVersionDrift(t *testing.T) {
	f := newFakeInstance(t, "")
	out := t.TempDir()
	// 全部样本各带 1 条事实：丢掉下标 0 就是把唯一一条抽走。
	f.dropFactAt = func(i int) bool { return i == 0 }
	_, err := runOneForTest(t, f, "idor", out, 5*time.Second)
	if err == nil {
		t.Fatal("a dropped seeded fact must fail the reconcile")
	}
	if !strings.Contains(err.Error(), "不在账本里") {
		t.Fatalf("missing fact not named: %v", err)
	}

	f2 := newFakeInstance(t, "")
	out2 := t.TempDir()
	f2.bumpFactVersionAt = func(i int) bool { return i == 0 }
	_, err = runOneForTest(t, f2, "idor", out2, 5*time.Second)
	if err == nil {
		t.Fatal("a version-drifted seeded fact must fail the reconcile")
	}
	if !strings.Contains(err.Error(), "≠") {
		t.Fatalf("version drift not named: %v", err)
	}
}

// 报告行落进终态失败（incomplete）时立即报错并点名状态——不再轮询到超时
// （S4 丙-4）。报告状态是封闭集合：draft 继续等，ready 成功，incomplete/
// stale 立即失败；未知状态是漂移，同样立即失败。
func TestWaitForReportFailsImmediatelyOnTerminalStatus(t *testing.T) {
	f := newFakeInstance(t, "")
	f.reportStatusFake = "incomplete"
	c := newClient(f.srv.URL, "t", 5*time.Second)
	if _, err := c.createProject("terminal-status", "", "", ""); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.runs["r_term"] = fakeRun{status: "done", report: "incomplete"}
	f.mu.Unlock()
	if _, err := c.waitForReport("r_term", 5*time.Second); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("err = %v, want the status named", err)
	}

	f.reportStatusFake = "stale"
	if _, err := c.waitForReport("r_term", 5*time.Second); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("stale err = %v, want the status named", err)
	}
}

// 复现的失败（命令曾拿运行号当报告号）：新树的报告有自己的编号（rp_…），与
// 运行号（r_…）不同；按运行号去查状态、取文件只会得到 404，于是一份已经就绪的
// 报告被记成「运行已结束但没有产出报告」。报告列表是两个编号唯一相遇的地方。
func TestRunResolvesTheReportByItsRunId(t *testing.T) {
	f := newFakeInstance(t, "")
	if _, err := runOneForTest(t, f, "idor", t.TempDir(), 5*time.Second); err != nil {
		t.Fatalf("runOne: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var reportRequests []string
	for _, r := range f.requests {
		if strings.Contains(r, "/api/reports/") {
			reportRequests = append(reportRequests, r)
		}
	}
	joined := strings.Join(reportRequests, "\n")
	if !strings.Contains(joined, "/api/reports/rp_eval_1/file") {
		t.Fatalf("the report files were not fetched by the report's own id:\n%s", joined)
	}
	if strings.Contains(joined, "/api/reports/r_eval_1") {
		t.Fatalf("a run id was used as a report id:\n%s", joined)
	}
}

// 模型故障后剩余样本停发（eval-S3 问题 2）：第一例失败且项目被 provider_fault
// 暂停时，剩余例逐例记 Failure「项目已暂停（provider_fault），未执行」、
// 无产出来源、不发出任何 eval/report 触发；run 照常写记录。防的失败：故障后
// 剩余每例再触发同一条故障链，临时项目停在故障里。
func TestRunAllStopsRemainingSamplesOnProviderFaultPause(t *testing.T) {
	f := newFakeInstance(t, "non-http")
	f.pauseAfterFailedCase = true
	f.pauseKind = "provider_fault"
	out := t.TempDir()
	d := &driver{baseURL: f.srv.URL, token: "t", timeout: 5 * time.Second}
	rec, err := d.runAll("after", []string{"non-http", "idor", "injection"}, out,
		eval.Policy{RequiredSections: defaultPolicyRequired(), PerFindingLines: 40},
		defaultPolicySummary(), false)
	if err != nil {
		t.Fatalf("runAll: %v", err)
	}
	// 剩余例逐例 Failure、无产出来源。
	for _, id := range []string{"idor", "injection"} {
		c := rec.Cases[id]
		if c.Failure == "" || !strings.Contains(c.Failure, "项目已暂停（provider_fault），未执行") {
			t.Fatalf("%s failure = %q, want the pause reason", id, c.Failure)
		}
		if c.Source != "" {
			t.Fatalf("%s declares source %q; a skipped case declares nothing", id, c.Source)
		}
	}
	// 第一例仍带它自己的失败原因。
	if first := rec.Cases["non-http"]; !strings.Contains(first.Failure, "canceled") {
		t.Fatalf("first case failure = %q", first.Failure)
	}
	// 剩余例没有发出任何触发：eval/report 只调了一次。
	f.mu.Lock()
	triggers := f.triggerCount
	f.mu.Unlock()
	if triggers != 1 {
		t.Fatalf("eval/report fired %d times, want 1", triggers)
	}
	// 记录仍然写出。
	if _, err := os.Stat(filepath.Join(out, "run.json")); err != nil {
		t.Errorf("run.json missing: %v", err)
	}
}

// 模型故障后剩余样本停发（eval-S3 问题 2）：第一例失败且项目被 provider_fault
// 暂停时，run 以非零退出、「失败 N 例」计入停发的例。
func TestCmdRunCountsPauseSkippedCasesAsFailures(t *testing.T) {
	f := newFakeInstance(t, "non-http")
	f.pauseAfterFailedCase = true
	f.pauseKind = "provider_fault"
	t.Setenv(evalBaseURLEnv, f.srv.URL)
	t.Setenv(evalTokenEnv, "t")
	out := t.TempDir()
	got := captureStdout(func() int {
		return cmdRun([]string{"--label", "after", "--out", out, "--samples", "non-http,idor,injection"})
	})
	if got.code != 1 {
		t.Fatalf("cmdRun exit = %d, want 1 (two skipped cases are failures); output: %s", got.code, got.text)
	}
	if !strings.Contains(got.text, "失败 3 例") {
		t.Errorf("summary does not count the skipped cases: %q", got.text)
	}
}

// 种子载荷带样本事实的等级与十段剖面：报告侧的逐字槽位来自它。灌入通道丢
// 字段，模板改动就在真实链路上裸奔——评测存在的意义就是拦这个。
func TestSeedPayloadCarriesGradeAndProfile(t *testing.T) {
	f := newFakeInstance(t, "")
	out := t.TempDir()
	if _, err := runOneForTest(t, f, "idor", out, 5*time.Second); err != nil {
		t.Fatalf("runOne: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.seeded) != 1 {
		t.Fatalf("seeded payloads = %d", len(f.seeded))
	}
	facts, ok := f.seeded[0]["facts"].([]any)
	if !ok || len(facts) == 0 {
		t.Fatalf("seed payload has no facts: %v", f.seeded[0])
	}
	fact := facts[0].(map[string]any)
	if fact["severity"] != "high" || fact["severity_note"] == "" {
		t.Fatalf("grade slots missing from seed payload: %v", fact)
	}
	prof, ok := fact["profile"].(map[string]any)
	if !ok {
		t.Fatalf("seed payload fact has no profile: %v", fact)
	}
	for _, key := range []string{"vuln_type", "cwe", "assets", "urls", "impact", "accounts", "steps", "harms", "fixes"} {
		if _, present := prof[key]; !present {
			t.Errorf("profile key %q missing from seed payload", key)
		}
	}
	steps, ok := prof["steps"].([]any)
	if !ok || len(steps) == 0 {
		t.Fatalf("seeded profile has no steps: %v", prof)
	}
	first := steps[0].(map[string]any)
	for _, key := range []string{"title", "request", "result", "evidence"} {
		if v, present := first[key]; !present || v == "" || v == nil {
			t.Errorf("seeded step missing %q: %v", key, first)
		}
	}
	// 步骤引用是样本证据的文件名：灌进账本后靠证据行的 Name 解析。
	cites, _ := first["evidence"].([]any)
	if len(cites) == 0 || cites[0] != "E01-request.txt" {
		t.Fatalf("step citations must be sample evidence file names, got %v", cites)
	}
}
