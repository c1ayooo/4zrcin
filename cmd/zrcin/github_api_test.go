package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/c1ayooo/4zops/github"
	"github.com/c1ayooo/4zrcin/internal/ghmonitor"
	"github.com/c1ayooo/4zrcin/internal/rules"
)

func githubHubFixture(t *testing.T) *hub {
	t.Helper()
	svc, err := ghmonitor.New(t.TempDir(), ghmonitor.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return &hub{gh: svc}
}

func githubAPIRequest(t *testing.T, h *hub, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var rd *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rd = bytes.NewReader(raw)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func githubAPIQueryInput() map[string]any {
	return map[string]any{
		"name": "密钥检索", "syntax": "ghp_ OR api_key", "kind": "code", "limit": 20, "notify": true,
	}
}

func TestGitHubMetaShapeAndTokenMasking(t *testing.T) {
	h := githubHubFixture(t)
	const secret = "ghp_supersecret1234"
	if _, err := h.gh.AddTokens([]github.Token{{Label: "ci-1", Value: secret}}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.gh.AddQuery(github.Query{ID: "q1", Name: "密钥", Syntax: "ghp_", Kind: github.KindCode, Limit: 20, Notify: true}); err != nil {
		t.Fatal(err)
	}
	if err := h.gh.Record(github.Finding{
		ID: "f1", QueryID: "q1", Kind: github.KindCode, Category: github.CategoryCredential,
		RuleName: "GitHub Token", Severity: "high", Repo: "org/one", Path: "a.yml",
		FirstSeen: time.Now().UTC(), LastSeen: time.Now().UTC(), Status: github.StatusNew,
	}); err != nil {
		t.Fatal(err)
	}

	rec := githubAPIRequest(t, h, http.MethodGet, "/api/github/meta", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("meta status = %d: %s", rec.Code, rec.Body.String())
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &keys); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"enabled", "interval_minutes", "running", "stats", "categories", "states", "queries", "tokens"} {
		if _, ok := keys[key]; !ok {
			t.Fatalf("meta missing %q: %s", key, rec.Body.String())
		}
	}
	var meta githubMetaDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil {
		t.Fatal(err)
	}
	if meta.Enabled || meta.IntervalMinutes != 60 || meta.Running {
		t.Fatalf("unexpected meta runtime: %+v", meta)
	}
	if meta.Stats.Findings != 1 || meta.Stats.New != 1 || meta.Stats.Queries != 1 {
		t.Fatalf("unexpected meta stats: %+v", meta.Stats)
	}
	if len(meta.Categories) != 3 || len(meta.States) != 3 || len(meta.Queries) != 1 {
		t.Fatalf("unexpected meta enums/queries: %+v", meta)
	}
	q := meta.Queries[0]
	if q.ID != "q1" || q.Limit != 20 || !q.Notify || q.Baseline || q.Hits != 0 {
		t.Fatalf("unexpected query DTO: %+v", q)
	}
	if meta.Tokens.Count != 1 || len(meta.Tokens.Items) != 1 || meta.Tokens.Items[0].Masked != github.MaskToken(secret) {
		t.Fatalf("unexpected token DTO: %+v", meta.Tokens)
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatal("meta leaked the original token")
	}
}

func TestGitHubQueryAndRunRoutes(t *testing.T) {
	h := githubHubFixture(t)
	rec := githubAPIRequest(t, h, http.MethodPost, "/api/github/queries", githubAPIQueryInput())
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d: %s", rec.Code, rec.Body.String())
	}
	var created githubQueryDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.Name != "密钥检索" || !created.Notify {
		t.Fatalf("unexpected created query: %+v", created)
	}
	rec = githubAPIRequest(t, h, http.MethodGet, "/api/github/queries", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), created.ID) {
		t.Fatalf("queries list failed: %d %s", rec.Code, rec.Body.String())
	}

	bad := githubAPIQueryInput()
	bad["limit"] = 101
	if rec := githubAPIRequest(t, h, http.MethodPut, "/api/github/queries/"+created.ID, bad); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid limit status = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := githubAPIRequest(t, h, http.MethodPut, "/api/github/queries/missing", githubAPIQueryInput()); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown query status = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := githubAPIRequest(t, h, http.MethodDelete, "/api/github/queries/"+created.ID, nil); rec.Code != http.StatusOK {
		t.Fatalf("delete status = %d: %s", rec.Code, rec.Body.String())
	}

	if rec := githubAPIRequest(t, h, http.MethodPost, "/api/github/run", map[string]any{}); rec.Code != http.StatusAccepted {
		t.Fatalf("run status = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := githubAPIRequest(t, h, http.MethodPost, "/api/github/run/cancel", map[string]any{}); rec.Code != http.StatusAccepted {
		t.Fatalf("cancel status = %d: %s", rec.Code, rec.Body.String())
	}
	h.gh.Wait()
	if rec := githubAPIRequest(t, h, http.MethodPut, "/api/github/settings", map[string]any{"enabled": true, "interval_minutes": 15}); rec.Code != http.StatusOK {
		t.Fatalf("settings status = %d: %s", rec.Code, rec.Body.String())
	}
	cfg := h.gh.Config()
	if !cfg.Enabled || cfg.IntervalMinutes != 15 {
		t.Fatalf("settings not applied: %+v", cfg)
	}
	if rec := githubAPIRequest(t, h, http.MethodPut, "/api/github/settings", map[string]any{"interval_minutes": 1}); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad interval status = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestGitHubFindingsAuditAndTokensRoutes(t *testing.T) {
	h := githubHubFixture(t)
	f := github.Finding{
		ID: "f1", QueryID: "q1", Kind: github.KindCode, Category: github.CategoryCredential,
		RuleID: "rule-1", RuleName: "GitHub Token", Severity: "high", Repo: "org/one",
		Path: "a.yml", SHA: "abc", URL: "https://example.test", Secret: "ghp_secret",
		FirstSeen: time.Now().UTC(), LastSeen: time.Now().UTC(), Status: github.StatusNew,
	}
	if err := h.gh.Record(f); err != nil {
		t.Fatal(err)
	}
	rec := githubAPIRequest(t, h, http.MethodGet, "/api/github/findings?category=credential&state=new&limit=10", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("findings status = %d: %s", rec.Code, rec.Body.String())
	}
	var page struct {
		Findings []githubFindingDTO `json:"findings"`
		Total    int                `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || len(page.Findings) != 1 || page.Findings[0].ID != "f1" {
		t.Fatalf("unexpected findings page: %+v", page)
	}
	if page.Findings[0].Secret != "ghp_secret" {
		t.Fatal("finding secret must be copied verbatim into the DTO")
	}
	if rec := githubAPIRequest(t, h, http.MethodPost, "/api/github/findings/f1", map[string]any{"status": "accepted"}); rec.Code != http.StatusOK {
		t.Fatalf("status patch = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := githubAPIRequest(t, h, http.MethodGet, "/api/github/findings?state=accepted", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "\"status\":\"accepted\"") {
		t.Fatalf("folded status not visible: %d %s", rec.Code, rec.Body.String())
	}
	if rec := githubAPIRequest(t, h, http.MethodPost, "/api/github/findings/missing", map[string]any{"status": "new"}); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown finding status = %d: %s", rec.Code, rec.Body.String())
	}

	// No token file: the audit gate must fail closed with a dangerous verdict,
	// never a 200 "safe" that hides an unauthenticated read failure.
	rec = githubAPIRequest(t, h, http.MethodPost, "/api/github/findings/f1/audit", map[string]any{})
	if rec.Code != http.StatusOK {
		t.Fatalf("audit status = %d: %s", rec.Code, rec.Body.String())
	}
	var verdict githubAuditDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &verdict); err != nil {
		t.Fatal(err)
	}
	if verdict.Level != "dangerous" || verdict.Summary == "" {
		t.Fatalf("audit should fail closed: %+v", verdict)
	}

	const secret = "ghp_abcdefgh1234"
	rec = githubAPIRequest(t, h, http.MethodPut, "/api/github/tokens", map[string]any{
		"add": []map[string]string{{"label": "ci-2", "token": secret}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("token save = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatal("token endpoint leaked the original value")
	}
	var tokens githubTokensDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &tokens); err != nil {
		t.Fatal(err)
	}
	if tokens.Count != 1 || tokens.Items[0].Masked != github.MaskToken(secret) {
		t.Fatalf("unexpected tokens: %+v", tokens)
	}
	rec = githubAPIRequest(t, h, http.MethodPut, "/api/github/tokens", map[string]any{"remove": []string{"ci-2"}})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "\"count\":0") {
		t.Fatalf("token removal failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec := githubAPIRequest(t, h, http.MethodPost, "/api/github/baseline/reset", map[string]any{"query_id": "missing"}); rec.Code != http.StatusNotFound {
		t.Fatalf("baseline reset status = %d: %s", rec.Code, rec.Body.String())
	}
	if rec := githubAPIRequest(t, h, http.MethodPost, "/api/github/baseline/reset", map[string]any{}); rec.Code != http.StatusOK {
		t.Fatalf("baseline reset all = %d: %s", rec.Code, rec.Body.String())
	}
}

func TestGitHubConnectionCandidatesParsesSnippetWithoutWriting(t *testing.T) {
	h := githubHubFixture(t)
	now := time.Now().UTC()
	secret := "mysql://root:dbpass@"
	context := `DATABASE_URL="` + secret + `db.internal:3306/app"; ALT="postgres://reader:pgpass@pg.internal:5432/report?sslmode=disable"; MQ="amqp://guest:guest@mq:5672/"`
	if err := h.gh.Record(github.Finding{
		ID: "f-conn", QueryID: "q1", Kind: github.KindCode, Category: github.CategoryCredential,
		RuleID: "mysql-dsn", RuleName: "MySQL 连接串", Severity: "high", Repo: "org/repo",
		Path: "config.yml", Line: 7, Secret: secret, Context: context,
		FirstSeen: now, LastSeen: now, Status: github.StatusNew,
	}); err != nil {
		t.Fatal(err)
	}
	rec := githubAPIRequest(t, h, http.MethodGet, "/api/github/findings/f-conn/connection-candidates", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("candidate status = %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("candidate headers = %v", rec.Header())
	}
	var page struct {
		Candidates []githubConnectionCandidateDTO `json:"candidates"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Candidates) != 2 {
		t.Fatalf("candidates = %+v", page.Candidates)
	}
	first := page.Candidates[0]
	if first.FindingID != "f-conn" || first.RuleID != "mysql-dsn" || first.Repo != "org/repo" ||
		first.Path != "config.yml" || first.Line != 7 {
		t.Fatalf("candidate provenance = %+v", first)
	}
	if first.Kind != "mysql" || first.Host != "db.internal" || first.Port != 3306 ||
		first.Username != "root" || first.Database != "app" || first.Auth != "password" ||
		first.Credential.Password != "dbpass" {
		t.Fatalf("mysql candidate = %+v", first)
	}
	second := page.Candidates[1]
	if second.Kind != "postgres" || second.Host != "pg.internal" || second.Port != 5432 ||
		second.Database != "report" || second.Credential.Password != "pgpass" {
		t.Fatalf("postgres candidate = %+v", second)
	}

	unsupported := "amqp://guest:guest@mq:5672/"
	if err := h.gh.Record(github.Finding{
		ID: "f-amqp", QueryID: "q1", Kind: github.KindCode, Category: github.CategoryCredential,
		RuleID: "amqp-dsn", Secret: unsupported, Context: unsupported,
		FirstSeen: now, LastSeen: now, Status: github.StatusNew,
	}); err != nil {
		t.Fatal(err)
	}
	rec = githubAPIRequest(t, h, http.MethodGet, "/api/github/findings/f-amqp/connection-candidates", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"candidates":[]`) {
		t.Fatalf("unsupported snippet = %d %s", rec.Code, rec.Body.String())
	}
	if rec := githubAPIRequest(t, h, http.MethodPost, "/api/github/findings/f-conn/connection-candidates", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("wrong method = %d %s", rec.Code, rec.Body.String())
	}
	if rec := githubAPIRequest(t, h, http.MethodGet, "/api/github/findings/missing/connection-candidates", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown finding = %d %s", rec.Code, rec.Body.String())
	}
}

// The scan node learns the rule library through the host environment, and every
// place that assembles that environment carries it: the one at start and the
// two that re-stage the host after a settings save. Without it the node would
// run the snapshot baked into its binary and never what the rule source synced.
func TestHostEnvNamesTheRuleLibrary(t *testing.T) {
	env := rulesEnv([]string{"A=1"}, "/data")
	if len(env) != 2 || env[0] != "A=1" || env[1] != "CYBER_RULES_DIR=/data/"+rules.DirName {
		t.Fatalf("rulesEnv = %q", env)
	}
	for _, file := range []string{"main.go", "hub.go"} {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(source), "\n") {
			if strings.Contains(line, "githubHostEnv(hostEnv(") && !strings.Contains(line, "rulesEnv(") {
				t.Errorf("%s assembles the host env without the rule library: %s", file, strings.TrimSpace(line))
			}
		}
	}
}

func TestGitHubHostEnvCarriesPathsNotTokens(t *testing.T) {
	base := []string{"A=1"}
	env := githubHostEnv(base, "/data", "/usr/bin/cyber-audit", []string{"--config", "/data/host/config/audit.yaml"})
	joined := strings.Join(env, "\n")
	for _, want := range []string{
		"ZRCIN_GITHUB_TOKENS=/data/github/tokens.json",
		"ZRCIN_GITHUB_DATA=/data/github",
		"ZRCIN_AUDIT_BIN=/usr/bin/cyber-audit",
		"ZRCIN_AUDIT_ARGS=[\"--config\",\"/data/host/config/audit.yaml\"]",
		"ZRCIN_AUDIT_TIMEOUT=180",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("host env missing %q: %s", want, joined)
		}
	}
	if strings.Contains(joined, "ghp_") {
		t.Fatal("host env must not carry a credential")
	}
}

func TestGitHubRuleRoutesEditAndTestWithoutSaving(t *testing.T) {
	h := githubHubFixture(t)
	rec := githubAPIRequest(t, h, http.MethodGet, "/api/github/rules", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d: %s", rec.Code, rec.Body.String())
	}
	var page githubRulesDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Rules) != len(github.BuiltinRules()) || page.BuiltinChanged {
		t.Fatalf("seeded page = %d rules, changed=%v", len(page.Rules), page.BuiltinChanged)
	}
	if !page.Rules[0].Builtin || !page.Rules[0].Enabled || page.Rules[0].Pattern == "" {
		t.Fatalf("seeded rule DTO = %+v", page.Rules[0])
	}

	// A draft test compiles the pattern and reports hits without saving it.
	rec = githubAPIRequest(t, h, http.MethodPost, "/api/github/rules/test", map[string]any{
		"pattern": `\bacme_[a-z0-9]{8}\b`, "text": "token = acme_abcd1234",
	})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "acme_abcd1234") {
		t.Fatalf("draft test = %d %s", rec.Code, rec.Body.String())
	}
	rec = githubAPIRequest(t, h, http.MethodPost, "/api/github/rules/test", map[string]any{
		"pattern": `(`, "text": "x",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("broken draft = %d %s", rec.Code, rec.Body.String())
	}

	rec = githubAPIRequest(t, h, http.MethodPost, "/api/github/rules", map[string]any{
		"id": "acme-token", "name": "Acme 令牌", "category": "credential",
		"severity": "high", "pattern": `\bacme_[a-z0-9]{32}\b`, "entropy": 0,
	})
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"id":"acme-token"`) {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	if rec := githubAPIRequest(t, h, http.MethodPost, "/api/github/rules", map[string]any{
		"id": "acme-token", "name": "dup", "category": "credential", "severity": "high", "pattern": "x",
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("duplicate create = %d %s", rec.Code, rec.Body.String())
	}

	rec = githubAPIRequest(t, h, http.MethodPut, "/api/github/rules/acme-token", map[string]any{
		"name": "Acme 令牌（改）", "category": "credential", "severity": "critical",
		"pattern": `\bacme_[a-z0-9]{40}\b`,
	})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"severity":"critical"`) {
		t.Fatalf("update = %d %s", rec.Code, rec.Body.String())
	}
	// The URL id wins; a mismatched body id cannot split the rule in two.
	rec = githubAPIRequest(t, h, http.MethodPut, "/api/github/rules/acme-token", map[string]any{
		"id": "other-id", "name": "Acme 令牌（改）", "category": "credential",
		"severity": "critical", "pattern": `\bacme_[a-z0-9]{40}\b`,
	})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"id":"acme-token"`) {
		t.Fatalf("id drift = %d %s", rec.Code, rec.Body.String())
	}

	rec = githubAPIRequest(t, h, http.MethodPut, "/api/github/rules/acme-token/enabled", map[string]any{"enabled": false})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"enabled":false`) {
		t.Fatalf("disable = %d %s", rec.Code, rec.Body.String())
	}
	// A full update without enabled keeps the switch off.
	rec = githubAPIRequest(t, h, http.MethodPut, "/api/github/rules/acme-token", map[string]any{
		"name": "Acme 令牌（改）", "category": "credential", "severity": "critical",
		"pattern": `\bacme_[a-z0-9]{40}\b`,
	})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"enabled":false`) {
		t.Fatalf("update re-enabled the rule = %d %s", rec.Code, rec.Body.String())
	}
	if rec := githubAPIRequest(t, h, http.MethodPut, "/api/github/rules/missing/enabled", map[string]any{"enabled": true}); rec.Code != http.StatusNotFound {
		t.Fatalf("toggle unknown = %d %s", rec.Code, rec.Body.String())
	}
	if rec := githubAPIRequest(t, h, http.MethodPut, "/api/github/rules/acme-token/enabled", map[string]any{}); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing enabled = %d %s", rec.Code, rec.Body.String())
	}

	if rec := githubAPIRequest(t, h, http.MethodDelete, "/api/github/rules/acme-token", nil); rec.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
	if rec := githubAPIRequest(t, h, http.MethodDelete, "/api/github/rules/acme-token", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("delete twice = %d %s", rec.Code, rec.Body.String())
	}
	if rec := githubAPIRequest(t, h, http.MethodGet, "/api/github/rules/acme-token", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("unknown method = %d %s", rec.Code, rec.Body.String())
	}
}
