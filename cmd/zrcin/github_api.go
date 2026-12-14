package main

// GitHub 情报的实例面 API。和通知中心一样挂在控制台鉴权之后：ServeHTTP 的
// /api/github 前缀分发到这里，hub.gh 为 nil 时只说不可用，不假装空数据。
// 令牌文件里的原值只经 ghmonitor 的掩码视图出接口。

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/c1ayooo/4zops/github"
	"github.com/c1ayooo/4zops/ops"
	"github.com/c1ayooo/4zrcin/internal/collab"
	"github.com/c1ayooo/4zrcin/internal/ghmonitor"
	"github.com/c1ayooo/4zrcin/internal/rules"
)

const githubAuditTimeout = 180 * time.Second

type githubLabelDTO struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type githubStatsDTO struct {
	Findings      int `json:"findings"`
	New           int `json:"new"`
	Accepted      int `json:"accepted"`
	FalsePositive int `json:"false_positive"`
	Queries       int `json:"queries"`
}

type githubQueryDTO struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	Syntax    string      `json:"syntax"`
	Kind      github.Kind `json:"kind"`
	Limit     int         `json:"limit"`
	Notify    bool        `json:"notify"`
	Baseline  bool        `json:"baseline"`
	LastRun   *time.Time  `json:"last_run,omitempty"`
	LastError string      `json:"last_error,omitempty"`
	Hits      int         `json:"hits"`
}

type githubTokenItemDTO struct {
	Label    string     `json:"label"`
	Masked   string     `json:"masked"`
	State    string     `json:"state"`
	LastUsed *time.Time `json:"last_used,omitempty"`
}

type githubTokensDTO struct {
	Count int                  `json:"count"`
	Items []githubTokenItemDTO `json:"items"`
}

// githubRuleDTO is one editable detection rule. Builtin tells the console
// whether the id comes from the embedded set, which only changes the badge
// and the "restore builtin" hint, not what may be edited.
type githubRuleDTO struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Category string  `json:"category"`
	Severity string  `json:"severity"`
	Pattern  string  `json:"pattern"`
	Entropy  float64 `json:"entropy"`
	Enabled  bool    `json:"enabled"`
	Builtin  bool    `json:"builtin"`
}

type githubRulesDTO struct {
	Rules          []githubRuleDTO `json:"rules"`
	BuiltinChanged bool            `json:"builtin_changed"`
}

// githubRuleInput is the console's write shape. Entropy and enabled are
// pointers so an update that omits them keeps the saved values.
type githubRuleInput struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Category string   `json:"category"`
	Severity string   `json:"severity"`
	Pattern  string   `json:"pattern"`
	Entropy  *float64 `json:"entropy"`
	Enabled  *bool    `json:"enabled"`
}

func (in githubRuleInput) entry(enabled bool) ghmonitor.RuleEntry {
	entropy := 0.0
	if in.Entropy != nil {
		entropy = *in.Entropy
	}
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	return ghmonitor.RuleEntry{
		Rule: github.Rule{
			ID: in.ID, Name: in.Name, Category: in.Category,
			Severity: in.Severity, Pattern: in.Pattern, Entropy: entropy,
		},
		Enabled: enabled,
	}
}

type githubFindingDTO struct {
	github.Finding
	AuditLevel   string `json:"audit_level"`
	AuditSummary string `json:"audit_summary"`
	AuditReport  string `json:"audit_report"`
}

type githubAuditDTO struct {
	Level   string `json:"level"`
	Summary string `json:"summary"`
	Report  string `json:"report"`
}

// githubConnectionCandidateDTO is a parsed lead, not a ledger row. The
// credential is carried only to the operator's confirmation form; the ledger
// seals it when the operator chooses a project and registers the connection.
type githubConnectionCredentialDTO struct {
	Password   string `json:"password,omitempty"`
	PrivateKey string `json:"private_key,omitempty"`
	Passphrase string `json:"passphrase,omitempty"`
}

type githubConnectionCandidateDTO struct {
	FindingID   string                        `json:"finding_id"`
	RuleID      string                        `json:"rule_id"`
	Repo        string                        `json:"repo"`
	Path        string                        `json:"path"`
	Line        int                           `json:"line"`
	Kind        ops.Kind                      `json:"kind"`
	Host        string                        `json:"host"`
	Port        int                           `json:"port"`
	Username    string                        `json:"username,omitempty"`
	Auth        ops.Auth                      `json:"auth"`
	Database    string                        `json:"database,omitempty"`
	Fingerprint string                        `json:"fingerprint,omitempty"`
	AllowWrite  bool                          `json:"allow_write"`
	TLS         ops.TLSMode                   `json:"tls"`
	Credential  githubConnectionCredentialDTO `json:"credential"`
}

type githubConnectionCandidatesDTO struct {
	Candidates []githubConnectionCandidateDTO `json:"candidates"`
}

type githubMetaDTO struct {
	Enabled         bool             `json:"enabled"`
	IntervalMinutes int              `json:"interval_minutes"`
	Running         bool             `json:"running"`
	LastRun         *time.Time       `json:"last_run,omitempty"`
	LastError       string           `json:"last_error,omitempty"`
	Stats           githubStatsDTO   `json:"stats"`
	Categories      []githubLabelDTO `json:"categories"`
	States          []githubLabelDTO `json:"states"`
	Queries         []githubQueryDTO `json:"queries"`
	Tokens          githubTokensDTO  `json:"tokens"`
}

func githubCategories() []githubLabelDTO {
	return []githubLabelDTO{
		{ID: github.CategoryCredential, Label: "凭据"},
		{ID: github.CategoryAsset, Label: "资产"},
		{ID: github.CategoryKeyword, Label: "关键词"},
	}
}

func githubStates() []githubLabelDTO {
	return []githubLabelDTO{
		{ID: github.StatusNew, Label: "新发现"},
		{ID: github.StatusAccepted, Label: "已接受"},
		{ID: github.StatusFalsePositive, Label: "误报"},
	}
}

// githubTimePtr drops a zero timestamp instead of rendering 0001-01-01: the
// console treats an absent time as "never".
func githubTimePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	copy := t
	return &copy
}

func toGithubQueryDTO(q ghmonitor.QueryStatus) githubQueryDTO {
	return githubQueryDTO{
		ID: q.ID, Name: q.Name, Syntax: q.Syntax, Kind: q.Kind, Limit: q.Limit,
		Notify: q.Notify, Baseline: q.Baseline, LastRun: githubTimePtr(q.LastRun),
		LastError: q.LastError, Hits: q.Hits,
	}
}

func toGithubFindingDTO(f ghmonitor.FindingView) githubFindingDTO {
	return githubFindingDTO{
		Finding: f.Finding, AuditLevel: f.AuditLevel,
		AuditSummary: f.AuditSummary, AuditReport: f.AuditReport,
	}
}

func toGithubRuleDTO(entry ghmonitor.RuleEntry, builtin map[string]struct{}) githubRuleDTO {
	_, isBuiltin := builtin[entry.ID]
	return githubRuleDTO{
		ID: entry.ID, Name: entry.Name, Category: entry.Category,
		Severity: entry.Severity, Pattern: entry.Pattern, Entropy: entry.Entropy,
		Enabled: entry.Enabled, Builtin: isBuiltin,
	}
}

func builtinRuleIDs() map[string]struct{} {
	rules := github.BuiltinRules()
	out := make(map[string]struct{}, len(rules))
	for _, rule := range rules {
		out[rule.ID] = struct{}{}
	}
	return out
}

func toGithubTokensDTO(views []ghmonitor.TokenView) githubTokensDTO {
	items := make([]githubTokenItemDTO, 0, len(views))
	for _, v := range views {
		items = append(items, githubTokenItemDTO{
			Label: v.Label, Masked: v.Masked, State: v.State, LastUsed: githubTimePtr(v.LastUsed),
		})
	}
	return githubTokensDTO{Count: len(items), Items: items}
}

// serveGitHub dispatches the whole /api/github surface.
func (h *hub) serveGitHub(w http.ResponseWriter, r *http.Request) {
	if h.gh == nil {
		reason := strings.TrimSpace(h.ghErr)
		if reason == "" {
			reason = "GitHub 情报不可用（监控服务未初始化）"
		}
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": reason})
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/github")
	switch {
	case rest == "/meta":
		h.githubMeta(w, r)
	case rest == "/settings":
		h.githubSettings(w, r)
	case rest == "/queries":
		h.githubQueries(w, r)
	case strings.HasPrefix(rest, "/queries/"):
		h.githubQueryItem(w, r, strings.TrimPrefix(rest, "/queries/"))
	case rest == "/run":
		h.githubRun(w, r)
	case rest == "/run/cancel":
		h.githubCancel(w, r)
	case rest == "/findings":
		h.githubFindings(w, r)
	case strings.HasPrefix(rest, "/findings/"):
		h.githubFindingItem(w, r, strings.TrimPrefix(rest, "/findings/"))
	case rest == "/baseline/reset":
		h.githubBaselineReset(w, r)
	case rest == "/tokens":
		h.githubTokens(w, r)
	case rest == "/rules":
		h.githubRules(w, r)
	case rest == "/rules/test":
		h.githubRuleTest(w, r)
	case rest == "/rules/restore":
		h.githubRuleRestore(w, r)
	case rest == "/rules/sync":
		h.githubRuleSync(w, r)
	case strings.HasPrefix(rest, "/rules/"):
		h.githubRuleItem(w, r, strings.TrimPrefix(rest, "/rules/"))
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未知的 GitHub 情报接口"})
	}
}

func githubError(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]any{"error": err.Error()})
}

func githubServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ghmonitor.ErrQueryNotFound):
		githubError(w, http.StatusNotFound, errors.New("查询不存在"))
	case errors.Is(err, ghmonitor.ErrFindingNotFound):
		githubError(w, http.StatusNotFound, errors.New("线索不存在"))
	case errors.Is(err, ghmonitor.ErrRuleNotFound):
		githubError(w, http.StatusNotFound, errors.New("规则不存在"))
	default:
		githubError(w, http.StatusBadRequest, err)
	}
}

func decodeGithubBody(w http.ResponseWriter, r *http.Request, out any, allowEmpty bool) bool {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		githubError(w, http.StatusBadRequest, errors.New("请求体读取失败"))
		return false
	}
	if len(bytes.TrimSpace(raw)) == 0 && allowEmpty {
		return true
	}
	if err := json.Unmarshal(raw, out); err != nil {
		githubError(w, http.StatusBadRequest, errors.New("请求体不是合法 JSON"))
		return false
	}
	return true
}

// githubMeta is the page's one-shot snapshot. State corruption is reported
// as last_error so the operator sees why the loop is paused.
func (h *hub) githubMeta(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 GET"})
		return
	}
	cfg := h.gh.Config()
	status := h.gh.Status()
	counts, err := h.gh.Counts()
	if err != nil {
		githubError(w, http.StatusServiceUnavailable, fmtGithubError("读取线索统计失败", err))
		return
	}
	lastError := status.LastError
	if status.StateError != "" {
		if lastError != "" {
			lastError += "；" + status.StateError
		} else {
			lastError = status.StateError
		}
	}
	if status.RulesError != "" {
		if lastError != "" {
			lastError += "；" + status.RulesError
		} else {
			lastError = status.RulesError
		}
	}
	queries := make([]githubQueryDTO, 0, len(status.Queries))
	for _, q := range status.Queries {
		queries = append(queries, toGithubQueryDTO(q))
	}
	writeJSON(w, http.StatusOK, githubMetaDTO{
		Enabled: cfg.Enabled, IntervalMinutes: cfg.IntervalMinutes,
		Running: status.Running, LastRun: githubTimePtr(status.LastRun), LastError: lastError,
		Stats: githubStatsDTO{
			Findings: counts.Findings, New: counts.New, Accepted: counts.Accepted,
			FalsePositive: counts.FalsePositive, Queries: len(cfg.Queries),
		},
		Categories: githubCategories(), States: githubStates(), Queries: queries,
		Tokens: toGithubTokensDTO(h.gh.TokenViews()),
	})
}

func fmtGithubError(prefix string, err error) error {
	return errors.New(prefix + "：" + err.Error())
}

func (h *hub) githubSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 PUT"})
		return
	}
	var in struct {
		Enabled         *bool `json:"enabled"`
		IntervalMinutes *int  `json:"interval_minutes"`
	}
	if !decodeGithubBody(w, r, &in, false) {
		return
	}
	if in.Enabled == nil && in.IntervalMinutes == nil {
		githubError(w, http.StatusBadRequest, errors.New("没有要修改的设置"))
		return
	}
	if err := h.gh.UpdateSettings(in.Enabled, in.IntervalMinutes); err != nil {
		githubServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *hub) githubQueries(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		status := h.gh.Status()
		out := make([]githubQueryDTO, 0, len(status.Queries))
		for _, q := range status.Queries {
			out = append(out, toGithubQueryDTO(q))
		}
		writeJSON(w, http.StatusOK, map[string]any{"queries": out})
	case http.MethodPost:
		var in github.Query
		if !decodeGithubBody(w, r, &in, false) {
			return
		}
		created, err := h.gh.AddQuery(in)
		if err != nil {
			githubServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, toGithubQueryDTO(ghmonitor.QueryStatus{
			ID: created.ID, Name: created.Name, Syntax: created.Syntax,
			Kind: created.Kind, Limit: created.Limit, Notify: created.Notify,
			Hits: 0,
		}))
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 GET/POST"})
	}
}

func (h *hub) githubQueryItem(w http.ResponseWriter, r *http.Request, rawID string) {
	id, err := url.PathUnescape(rawID)
	if err != nil || strings.TrimSpace(id) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "查询 ID 无效"})
		return
	}
	switch r.Method {
	case http.MethodPut:
		var in github.Query
		if !decodeGithubBody(w, r, &in, false) {
			return
		}
		updated, err := h.gh.UpdateQuery(id, in)
		if err != nil {
			githubServiceError(w, err)
			return
		}
		old := h.gh.Status().Queries
		out := ghmonitor.QueryStatus{ID: updated.ID, Name: updated.Name, Syntax: updated.Syntax, Kind: updated.Kind, Limit: updated.Limit, Notify: updated.Notify}
		for _, q := range old {
			if q.ID == id {
				out.Baseline, out.LastRun, out.LastError, out.Hits = q.Baseline, q.LastRun, q.LastError, q.Hits
			}
		}
		writeJSON(w, http.StatusOK, toGithubQueryDTO(out))
	case http.MethodDelete:
		if err := h.gh.RemoveQuery(id); err != nil {
			githubServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 PUT/DELETE"})
	}
}

func (h *hub) githubRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 POST"})
		return
	}
	if !h.gh.RunNow() {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "已有巡检在跑"})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"running": true})
}

func (h *hub) githubCancel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 POST"})
		return
	}
	h.gh.Cancel()
	writeJSON(w, http.StatusAccepted, map[string]any{"running": h.gh.Running()})
}

func (h *hub) githubFindings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 GET"})
		return
	}
	query := r.URL.Query()
	limit := 100
	if raw := strings.TrimSpace(query.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			githubError(w, http.StatusBadRequest, errors.New("limit 必须是整数"))
			return
		}
		limit = n
	}
	findings, total, err := h.gh.List(ghmonitor.Filter{
		Category: query.Get("category"), State: query.Get("state"),
		Query: query.Get("query"), Q: query.Get("q"), Limit: limit,
	})
	if err != nil {
		githubError(w, http.StatusServiceUnavailable, fmtGithubError("读取线索失败", err))
		return
	}
	out := make([]githubFindingDTO, 0, len(findings))
	for _, f := range findings {
		out = append(out, toGithubFindingDTO(f))
	}
	writeJSON(w, http.StatusOK, map[string]any{"findings": out, "total": total})
}

func (h *hub) githubFindingItem(w http.ResponseWriter, r *http.Request, tail string) {
	id, op, hasOp := strings.Cut(tail, "/")
	id, err := url.PathUnescape(id)
	if err != nil || strings.TrimSpace(id) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "线索 ID 无效"})
		return
	}
	if hasOp && op == "audit" {
		h.githubAuditFinding(w, r, id)
		return
	}
	if hasOp && op == "connection-candidates" {
		h.githubConnectionCandidates(w, r, id)
		return
	}
	if hasOp {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "未知的线索接口"})
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 POST"})
		return
	}
	var in struct {
		Status string `json:"status"`
	}
	if !decodeGithubBody(w, r, &in, false) {
		return
	}
	switch in.Status {
	case github.StatusNew, github.StatusAccepted, github.StatusFalsePositive:
	default:
		githubError(w, http.StatusBadRequest, errors.New("状态只能是 new、accepted 或 false_positive"))
		return
	}
	if err := h.gh.SetStatus(id, in.Status); err != nil {
		githubServiceError(w, err)
		return
	}
	f, ok, err := h.gh.Find(id)
	if err != nil {
		githubError(w, http.StatusServiceUnavailable, fmtGithubError("读取线索失败", err))
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "线索不存在"})
		return
	}
	writeJSON(w, http.StatusOK, toGithubFindingDTO(f))
}

func (h *hub) githubAuditFinding(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 POST"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), githubAuditTimeout)
	defer cancel()
	verdict, err := h.gh.AuditFinding(ctx, id)
	if err != nil {
		githubServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, githubAuditDTO{
		Level: string(verdict.Level), Summary: verdict.Summary, Report: verdict.ReportDir,
	})
}

// githubCandidateURIs lists every DSN-shaped token in a lead and puts the one
// matching the rule's original hit first. A snippet can hold several
// examples; the operator, not regexp order, decides which one to register.
func githubCandidateURIs(f github.Finding) []string {
	raw := ops.ExtractConnectionURIs(f.Context)
	if len(raw) == 0 {
		raw = ops.ExtractConnectionURIs(f.Secret)
	}
	secret := strings.TrimSpace(f.Secret)
	preferred := make([]string, 0, len(raw))
	rest := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, candidate := range raw {
		if seen[candidate] {
			continue
		}
		seen[candidate] = true
		if secret != "" && strings.Contains(candidate, secret) {
			preferred = append(preferred, candidate)
		} else {
			rest = append(rest, candidate)
		}
	}
	return append(preferred, rest...)
}

// githubConnectionCandidates parses one lead into ledger-ready halves. It
// does not write anything and does not choose a project: the console shows the
// candidates, the operator confirms one, and the project-face create handler
// performs the registration. Parse failures are skipped silently so an
// unsupported DSN cannot become a half-filled connection or leak its secret
// through an error message.
func (h *hub) githubConnectionCandidates(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 GET"})
		return
	}
	f, ok, err := h.gh.Find(id)
	if err != nil {
		githubError(w, http.StatusServiceUnavailable, fmtGithubError("读取线索失败", err))
		return
	}
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "线索不存在"})
		return
	}
	out := githubConnectionCandidatesDTO{Candidates: []githubConnectionCandidateDTO{}}
	source := ops.Source{Kind: ops.SourceManual, Operator: collab.OperatorID}
	for _, raw := range githubCandidateURIs(f.Finding) {
		spec, credential, err := ops.ParseConnectionURI(raw, source, ops.Credential{})
		if err != nil {
			continue
		}
		out.Candidates = append(out.Candidates, githubConnectionCandidateDTO{
			FindingID: f.ID, RuleID: f.RuleID, Repo: f.Repo, Path: f.Path, Line: f.Line,
			Kind: spec.Kind, Host: spec.Host, Port: spec.Port, Username: spec.Username,
			Auth: spec.Auth, Database: spec.Database, Fingerprint: spec.Fingerprint,
			AllowWrite: spec.AllowWrite, TLS: spec.TLS,
			Credential: githubConnectionCredentialDTO{
				Password: credential.Password, PrivateKey: credential.PrivateKey, Passphrase: credential.Passphrase,
			},
		})
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	writeJSON(w, http.StatusOK, out)
}

func (h *hub) githubBaselineReset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 POST"})
		return
	}
	var in struct {
		QueryID string `json:"query_id"`
	}
	if !decodeGithubBody(w, r, &in, true) {
		return
	}
	if err := h.gh.RebuildBaseline(strings.TrimSpace(in.QueryID)); err != nil {
		githubServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *hub) githubTokens(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, toGithubTokensDTO(h.gh.TokenViews()))
	case http.MethodPut:
		// The console says "token"; 4zops calls the same field "value".
		var in struct {
			Add []struct {
				Label string `json:"label"`
				Token string `json:"token"`
			} `json:"add"`
			Remove []string `json:"remove"`
		}
		if !decodeGithubBody(w, r, &in, false) {
			return
		}
		add := make([]github.Token, 0, len(in.Add))
		for _, item := range in.Add {
			add = append(add, github.Token{Label: item.Label, Value: item.Token})
		}
		// Remove first so replacing a token under the same label is one save.
		if _, err := h.gh.RemoveTokens(in.Remove); err != nil {
			githubServiceError(w, err)
			return
		}
		views, err := h.gh.AddTokens(add)
		if err != nil {
			githubServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, toGithubTokensDTO(views))
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 GET/PUT"})
	}
}

// githubRules lists the whole editable rule set. A corrupt file is reported
// as 503 with the parser's message: the console must not show an empty list
// that looks like "every rule was deleted".
func (h *hub) githubRules(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		set, err := h.gh.Rules()
		if err != nil {
			githubError(w, http.StatusServiceUnavailable, fmtGithubError("读取检测规则失败", err))
			return
		}
		builtin := builtinRuleIDs()
		out := make([]githubRuleDTO, 0, len(set.Rules))
		for _, entry := range set.Rules {
			out = append(out, toGithubRuleDTO(entry, builtin))
		}
		writeJSON(w, http.StatusOK, githubRulesDTO{Rules: out, BuiltinChanged: h.gh.BuiltinChanged()})
	case http.MethodPost:
		var in githubRuleInput
		if !decodeGithubBody(w, r, &in, false) {
			return
		}
		entry, err := h.gh.CreateRule(in.entry(true))
		if err != nil {
			githubServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, toGithubRuleDTO(entry, builtinRuleIDs()))
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 GET/POST"})
	}
}

// githubRuleItem updates or deletes one rule, or toggles its enable switch.
// The id comes from the URL, so an edit cannot rename a rule by accident.
func (h *hub) githubRuleItem(w http.ResponseWriter, r *http.Request, tail string) {
	rawID, op, hasOp := strings.Cut(tail, "/")
	id, err := url.PathUnescape(rawID)
	if err != nil || strings.TrimSpace(id) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "规则 ID 无效"})
		return
	}
	if hasOp {
		if op != "enabled" {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "未知的规则接口"})
			return
		}
		h.githubRuleEnabled(w, r, id)
		return
	}
	switch r.Method {
	case http.MethodPut:
		var in githubRuleInput
		if !decodeGithubBody(w, r, &in, false) {
			return
		}
		enabled := true
		if set, err := h.gh.Rules(); err == nil {
			for _, old := range set.Rules {
				if old.ID == id {
					enabled = old.Enabled
					break
				}
			}
		}
		entry, err := h.gh.UpdateRule(id, in.entry(enabled))
		if err != nil {
			githubServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, toGithubRuleDTO(entry, builtinRuleIDs()))
	case http.MethodDelete:
		if err := h.gh.DeleteRule(id); err != nil {
			githubServiceError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 PUT/DELETE"})
	}
}

func (h *hub) githubRuleEnabled(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method != http.MethodPut {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 PUT"})
		return
	}
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if !decodeGithubBody(w, r, &in, false) {
		return
	}
	if in.Enabled == nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "缺少 enabled 字段"})
		return
	}
	entry, err := h.gh.SetRuleEnabled(id, *in.Enabled)
	if err != nil {
		githubServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toGithubRuleDTO(entry, builtinRuleIDs()))
}

// githubRuleTest compiles a draft pattern and runs it on sample text. Nothing
// is saved, so a pattern with a typo cannot break the next pass.
func (h *hub) githubRuleTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 POST"})
		return
	}
	var in struct {
		Pattern string  `json:"pattern"`
		Entropy float64 `json:"entropy"`
		Text    string  `json:"text"`
	}
	if !decodeGithubBody(w, r, &in, false) {
		return
	}
	hits, err := ghmonitor.TestRule(in.Pattern, in.Entropy, in.Text)
	if err != nil {
		githubServiceError(w, err)
		return
	}
	if hits == nil {
		hits = []github.Secret{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"hits": hits})
}

func (h *hub) githubRuleRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 POST"})
		return
	}
	if err := h.gh.RestoreBuiltinRules(); err != nil {
		githubServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *hub) githubRuleSync(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "仅支持 POST"})
		return
	}
	added, err := h.gh.SyncBuiltinRules()
	if err != nil {
		githubServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"added": added})
}

// githubHostEnv appends the GitHub tool contract to an existing host
// environment. These values are file paths and argv, never token contents;
// callers must not log the result.
func githubHostEnv(base []string, dataDir, auditBin string, auditArgs []string) []string {
	rawArgs, _ := json.Marshal(auditArgs)
	gitDir := filepath.Join(dataDir, ghmonitor.GitHubDir)
	return append(base,
		"ZRCIN_GITHUB_TOKENS="+filepath.Join(gitDir, "tokens.json"),
		"ZRCIN_GITHUB_DATA="+gitDir,
		"ZRCIN_AUDIT_BIN="+auditBin,
		"ZRCIN_AUDIT_ARGS="+string(rawArgs),
		"ZRCIN_AUDIT_TIMEOUT=180",
	)
}

func (h *hub) githubHostEnv(base []string) []string {
	return githubHostEnv(base, h.cfg.DataDir, h.cfg.GitHub.Bin, h.cfg.GitHub.Args)
}

// rulesEnv hands the scan node the rule library's directory. The node reads it
// when it starts, after its embedded resources, so what the rule source synced
// last is what it runs with. The library is the one the rule source writes
// (`<数据目录>/rules`); a directory that does not exist yet is an empty library.
func rulesEnv(base []string, dataDir string) []string {
	return append(base, "CYBER_RULES_DIR="+filepath.Join(dataDir, rules.DirName))
}
