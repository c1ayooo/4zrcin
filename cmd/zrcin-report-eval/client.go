package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// evalModeOffError marks a 404 from an eval endpoint: the instance was not
// started with -report-eval, so the run must stop instead of falling back to
// the production trigger (which publishes).
type evalModeOffError struct{ cause error }

func (e evalModeOffError) Error() string {
	if e.cause != nil {
		return e.cause.Error()
	}
	return "404"
}

// evalNotMounted reports whether err is the mode-off 404 marker.
func evalNotMounted(err error) bool {
	_, ok := err.(evalModeOffError)
	return ok
}

// client is the thin HTTP face of the instance. Every call the run makes
// goes through here; the endpoints are the console's own (projects, documents,
// facts, reports) plus the operator-only seed. The token header name follows
// the hub's console authentication.
type client struct {
	baseURL string
	token   string
	http    *http.Client
	// projectID is the engagement the project-face routes address. Facts,
	// documents, reports and the eval endpoints live under /p/<id>/api; the
	// instance-level /api only answers projects, vulns and settings. The
	// command used to call them without the prefix — the fake instance in the
	// tests mirrored that, so every sample passed its tests and then failed
	// against a real instance on the first project call.
	projectID string
}

func newClient(baseURL, token string, timeout time.Duration) *client {
	return &client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		http:    &http.Client{Timeout: 30 * time.Second},
	}
}

func (c *client) do(method, path string, body any) (json.RawMessage, int, error) {
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return nil, 0, err
		}
	}
	req, err := http.NewRequest(method, c.baseURL+path, &buf)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	// The operator credential is the session JWT minted at console login,
	// carried as a bearer (cmd/zrcin/auth.go:307) — the bearer form exists
	// exactly so scripts do not have to log in through the HTML form.
	req.Header.Set("Authorization", "Bearer "+c.token)
	res, err := c.http.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return nil, res.StatusCode, err
	}
	if res.StatusCode >= 400 {
		msg := strings.TrimSpace(string(raw))
		if msg == "" {
			msg = res.Status
		}
		return raw, res.StatusCode, fmt.Errorf("%s %s：%d %s", method, path, res.StatusCode, msg)
	}
	return raw, res.StatusCode, nil
}

func (c *client) post(path string, body any) (json.RawMessage, error) {
	raw, _, err := c.do(http.MethodPost, path, body)
	return raw, err
}

func (c *client) get(path string) (json.RawMessage, error) {
	raw, _, err := c.do(http.MethodGet, path, nil)
	return raw, err
}

// pdo is do for the current project's routes: /p/<id>/api/<path>.
func (c *client) pdo(method, path string, body any) (json.RawMessage, int, error) {
	if c.projectID == "" {
		return nil, 0, fmt.Errorf("没有当前项目：先建临时项目再调项目接口")
	}
	return c.do(method, "/p/"+c.projectID+"/api/"+path, body)
}

// createProject starts the temporary engagement paused (start=false): a
// project that cannot dispatch anything, so seeding and report generation are
// the only things that ever run in it.
func (c *client) createProject(name, scope, goal, description string) (string, error) {
	raw, err := c.post("/api/projects", map[string]any{
		"name": name, "scope": scope, "goal": goal, "description": description,
		"start": false,
	})
	if err != nil {
		return "", err
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("项目创建响应无法解析：%v", err)
	}
	if out.ID == "" {
		return "", fmt.Errorf("项目创建响应缺少 id")
	}
	c.projectID = out.ID
	return out.ID, nil
}

func (c *client) deleteProject(id string) error {
	_, _, err := c.do(http.MethodDelete, "/api/projects/"+id+"?confirm="+id, nil)
	return err
}

func (c *client) saveConstraints(text string) error {
	// A fresh project has no constraint document yet: revision 0 is the create.
	// The author is fixed server-side to the operator (anti-spoofing), so the
	// request carries no "by" field.
	_, _, err := c.pdo(http.MethodPut, "documents/constraints", map[string]any{
		"revision": 0, "text": text,
	})
	return err
}

type seededFactRow struct {
	Index        int    `json:"index"`
	ID           string `json:"id"`
	Title        string `json:"title"`
	ClaimVersion uint64 `json:"claim_version"`
}

func (c *client) seedMaterial(material seedPayload) (map[int]seededFactRow, error) {
	raw, status, err := c.pdo(http.MethodPost, "eval/seed", material)
	if status == http.StatusNotFound {
		return nil, evalModeOffError{err}
	}
	if err != nil {
		return nil, err
	}
	var out struct {
		Facts []seededFactRow `json:"facts"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("灌入响应无法解析：%v", err)
	}
	byIndex := map[int]seededFactRow{}
	for _, row := range out.Facts {
		byIndex[row.Index] = row
	}
	return byIndex, nil
}

type factRow struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	ClaimVersion uint64 `json:"claim_version"`
}

// reconcileFacts 核对灌入是否完整生效（S4 丙-7）：seed 响应带每条事实的 id
// 与 claim_version，这里按清单逐条核对——缺哪条、哪条版本对不上都点名。
// 只数条数会让「灌了但内容被改」静默溜进报告。
func (c *client) reconcileFacts(seeded map[int]seededFactRow, want int) error {
	raw, _, err := c.pdo(http.MethodGet, "facts", nil)
	if err != nil {
		return err
	}
	var out struct {
		Facts []factRow `json:"facts"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return fmt.Errorf("facts 响应无法解析：%v", err)
	}
	byID := make(map[string]factRow, len(out.Facts))
	for _, f := range out.Facts {
		byID[f.ID] = f
	}
	var missing, mismatched []string
	for i := 0; i < want; i++ {
		row, ok := seeded[i]
		if !ok {
			continue
		}
		got, ok := byID[row.ID]
		if !ok {
			missing = append(missing, fmt.Sprintf("facts[%d]（%s）不在账本里", i, row.ID))
			continue
		}
		if got.ClaimVersion != row.ClaimVersion {
			mismatched = append(mismatched, fmt.Sprintf(
				"facts[%d]（%s）断言版本 v%d ≠ 灌入时的 v%d", i, row.ID, got.ClaimVersion, row.ClaimVersion))
		}
	}
	if len(missing) > 0 || len(mismatched) > 0 {
		return fmt.Errorf("灌入未完整生效：%s；%s",
			strings.Join(missing, "；"), strings.Join(mismatched, "；"))
	}
	return nil
}

func (c *client) startReport() (string, error) {
	// The eval-mode trigger only: no push, no publish — the generator runs
	// through StartEvalReport, whose trigger never calls OnAutoReady. A 404
	// means the instance did not start with -report-eval; the caller stops
	// instead of falling back to the production trigger.
	raw, status, err := c.pdo(http.MethodPost, "eval/report", map[string]any{})
	if status == http.StatusNotFound {
		return "", evalModeOffError{err}
	}
	if err != nil {
		return "", err
	}
	var out struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("报告触发响应无法解析：%v", err)
	}
	if out.RunID == "" {
		return "", fmt.Errorf("报告触发响应缺少 run_id")
	}
	return out.RunID, nil
}

type reportStatus struct {
	Status string `json:"status"`
}

// waitForReport polls one report until it settles; ready is the success,
// incomplete and the rest are failures with the status named. The run row is
// written before report.json, so a 404 means "not yet" while the run is live
// — and "the run ended without producing a report" once it has settled. The
// old loop returned the first error it saw, so a healthy run could be given
// up on during its own startup, and a cancelled one only came back as an
// opaque 404.
func (c *client) waitForReport(runID string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		raw, status, err := c.pdo(http.MethodGet, "reports/"+runID, nil)
		switch {
		case err == nil:
			var st reportStatus
			if jerr := json.Unmarshal(raw, &st); jerr != nil {
				return fmt.Errorf("报告状态响应无法解析：%v", jerr)
			}
			switch st.Status {
			case "ready":
				return nil
			case "draft":
				// report.json 是冻结时写的初稿状态，生成收口后才翻
				// ready/incomplete：draft 就是"还在生成"，继续等。
			case "incomplete", "stale":
				// 终态失败：incomplete 是收口时给的不完整结论，stale 是
				// 读侧发现账本已变——评测流程里账本冻结后不该出现，出现
				// 即点名状态立即失败，不等超时。
				return fmt.Errorf("报告未就绪：%s", st.Status)
			default:
				// 状态是封闭集合（draft/ready/incomplete/stale）：不在集合
				// 里的值是实现漂移，点名后立即失败。
				return fmt.Errorf("报告状态未知：%q", st.Status)
			}
		case status == http.StatusNotFound:
			run, rerr := c.runRow(runID)
			if rerr == nil && run.Status != "running" {
				return fmt.Errorf("报告运行已结束（%s：%s）但没有产出报告", run.Status, run.ExitReason)
			}
		default:
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("等待报告 %s 超过 %s，放弃", runID, timeout)
		}
		time.Sleep(2 * time.Second)
	}
}

type projectPause struct {
	Paused bool   `json:"project_paused"`
	Kind   string `json:"project_pause_kind,omitempty"`
}

// evalPauseStopsRun 报告一种暂停是否该停止整个评测：模型故障（provider_fault）
// 或运行窗口关闭（run_window）会让剩余每例走同一条失败链；操作员暂停、待命
// 不停——评测实例是一次性的，但发起口与别的口规则一致（eval-S3）。机器码
// 比较，不解析文本。
func evalPauseStopsRun(kind string) bool {
	return kind == "provider_fault" || kind == "run_window"
}

// projectPauseState reads the project's pause classification from the board —
// the project face's own state source; this adds no interface.
func (c *client) projectPauseState() (projectPause, error) {
	raw, _, err := c.pdo(http.MethodGet, "board", nil)
	if err != nil {
		return projectPause{}, err
	}
	var out projectPause
	if err := json.Unmarshal(raw, &out); err != nil {
		return projectPause{}, fmt.Errorf("board 响应无法解析：%v", err)
	}
	return out, nil
}

type runRow struct {
	ID         string `json:"id"`
	Status     string `json:"status"`
	ExitReason string `json:"exit_reason"`
	Model      string `json:"model"`
}

// runRow finds one run in the project's run list. There is no single-run
// route; a temporary eval project holds only the runs of one sample.
func (c *client) runRow(runID string) (runRow, error) {
	raw, _, err := c.pdo(http.MethodGet, "runs", nil)
	if err != nil {
		return runRow{}, err
	}
	var out struct {
		Runs []runRow `json:"runs"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return runRow{}, err
	}
	for _, r := range out.Runs {
		if r.ID == runID {
			return r, nil
		}
	}
	return runRow{}, fmt.Errorf("运行 %s 不在列表里", runID)
}

func (c *client) reportFile(runID, rel string) ([]byte, error) {
	raw, _, err := c.pdo(http.MethodGet, "reports/"+runID+"/file?path="+rel, nil)
	if err != nil {
		return nil, err
	}
	return raw, nil
}
