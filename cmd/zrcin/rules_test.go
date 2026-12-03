package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/c1ayooo/4zrcin/internal/rules"
)

const (
	builtinPOCYAML = "- id: builtin-poc\n  info:\n    name: Builtin POC\n    severity: high\n"
	pocYAML        = "id: mine\ninfo:\n  name: Mine\n  severity: info\nhttp:\n  - method: GET\n    path:\n      - \"{{BaseURL}}/\"\n"
)

// ruleHub is a hub whose node reported one built-in POC.
func ruleHub(t *testing.T) (*hub, string) {
	t.Helper()
	dir := t.TempDir()
	node := filepath.Join(dir, rules.NodeDir)
	if err := os.MkdirAll(node, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(node, "builtin-pocs.yaml"), []byte(builtinPOCYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	return &hub{rules: rules.New(dir), cfg: hubConfig{DataDir: dir}}, dir
}

func serve(t *testing.T, handler http.HandlerFunc, method, target, body string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	w := httptest.NewRecorder()
	handler(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// first returns the one rule a write returned.
func first(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	rows, _ := out["rules"].([]any)
	if len(rows) != 1 {
		t.Fatalf("rules = %v, want one", out["rules"])
	}
	row, _ := rows[0].(map[string]any)
	return row
}

func TestARuleLibraryThatIsNotConfiguredIsUnavailable(t *testing.T) {
	if code, _ := serve(t, (&hub{}).serveRules, http.MethodGet, "/api/rules", ""); code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", code)
	}
}

func TestServeRulesListsBothLayers(t *testing.T) {
	h, dir := ruleHub(t)
	if code, out := serve(t, h.serveRuleFile, http.MethodPost, "/api/rules/file", `{"content":`+quote(pocYAML)+`}`); code != http.StatusOK {
		t.Fatalf("write = %d %v", code, out)
	}
	code, out := serve(t, h.serveRules, http.MethodGet, "/api/rules", "")
	if code != http.StatusOK || out["matched"] != float64(2) || out["dir"] != dir {
		t.Fatalf("list = %d %v", code, out)
	}
	if code, out := serve(t, h.serveRules, http.MethodGet, "/api/rules?kind=pocs&source=instance", ""); code != http.StatusOK || out["matched"] != float64(1) {
		t.Fatalf("filtered list = %d %v", code, out)
	}
	// The console's "everything" filters must not be read as a kind or a source.
	if code, out := serve(t, h.serveRules, http.MethodGet, "/api/rules?kind=all&source=all", ""); code != http.StatusOK || out["matched"] != float64(2) {
		t.Fatalf("list with the all filters = %d %v, want both rows", code, out)
	}
}

func TestRuleFileWritesRewritesAndRemoves(t *testing.T) {
	h, dir := ruleHub(t)
	code, out := serve(t, h.serveRuleFile, http.MethodPost, "/api/rules/file", `{"content":`+quote(pocYAML)+`}`)
	if code != http.StatusOK {
		t.Fatalf("write = %d %v", code, out)
	}
	row := first(t, out)
	if row["path"] != "pocs/mine.yaml" || row["revision"] == "" {
		t.Fatalf("written rule = %v", row)
	}
	revision, _ := row["revision"].(string)
	rewrite := `{"path":"pocs/mine.yaml","content":` + quote(strings.ReplaceAll(pocYAML, "Mine", "Mine v2")) + `,"revision":"stale"}`
	if code, out := serve(t, h.serveRuleFile, http.MethodPut, "/api/rules/file", rewrite); code != http.StatusConflict {
		t.Fatalf("rewrite with a stale revision = %d %v", code, out)
	}
	rewrite = `{"path":"pocs/mine.yaml","content":` + quote(strings.ReplaceAll(pocYAML, "Mine", "Mine v2")) + `,"revision":` + quote(revision) + `}`
	if code, out = serve(t, h.serveRuleFile, http.MethodPut, "/api/rules/file", rewrite); code != http.StatusOK {
		t.Fatalf("rewrite = %d %v", code, out)
	}
	row = first(t, out)
	if code, _ := serve(t, h.serveRuleFile, http.MethodDelete, "/api/rules/file", `{"path":"pocs/mine.yaml","revision":"stale"}`); code != http.StatusConflict {
		t.Fatalf("delete with a stale revision = %d", code)
	}
	if code, _ := serve(t, h.serveRuleFile, http.MethodDelete, "/api/rules/file", `{"path":"pocs/mine.yaml","revision":`+quote(row["revision"].(string))+`}`); code != http.StatusOK {
		t.Fatalf("delete = %d", code)
	}
	if _, err := os.Stat(filepath.Join(dir, "pocs", "mine.yaml")); !os.IsNotExist(err) {
		t.Fatalf("the file is still there: %v", err)
	}
}

func TestRuleFileCoversABuiltInIDAndRefusesWhatIsNotARule(t *testing.T) {
	h, _ := ruleHub(t)
	code, out := serve(t, h.serveRuleFile, http.MethodPost, "/api/rules/file", `{"content":`+quote("id: builtin-poc\ninfo:\n  name: Again\n")+`}`)
	if code != http.StatusOK {
		t.Fatalf("a built-in id = %d %v", code, out)
	}
	if row := first(t, out); row["covers_builtin"] != true {
		t.Fatalf("a POC with a built-in id = %v; want it to cover the built-in", row)
	}
	if code, _ := serve(t, h.serveRuleFile, http.MethodPost, "/api/rules/file", `{"content":"just: a mapping\n"}`); code != http.StatusBadRequest {
		t.Fatalf("a mapping that is not a rule = %d", code)
	}
	if code, _ := serve(t, h.serveRuleFile, http.MethodPut, "/api/rules/file", `{"content":"id: x\n"}`); code != http.StatusBadRequest {
		t.Fatalf("a rewrite without a path = %d", code)
	}
}

func TestRuleContentReadsBothLayers(t *testing.T) {
	h, _ := ruleHub(t)
	if code, _ := serve(t, h.serveRuleFile, http.MethodPost, "/api/rules/file", `{"content":`+quote(pocYAML)+`}`); code != http.StatusOK {
		t.Fatalf("write = %d", code)
	}
	if code, out := serve(t, h.serveRuleContent, http.MethodGet, "/api/rules/content?path=pocs/mine.yaml", ""); code != http.StatusOK || out["content"] != pocYAML {
		t.Fatalf("instance content = %d %v", code, out)
	}
	if code, out := serve(t, h.serveRuleContent, http.MethodGet, "/api/rules/content?kind=pocs&name=builtin-poc", ""); code != http.StatusOK || !strings.Contains(out["content"].(string), "id: builtin-poc") {
		t.Fatalf("built-in content = %d %v", code, out)
	}
	if code, _ := serve(t, h.serveRuleContent, http.MethodGet, "/api/rules/content?kind=pocs&name=missing", ""); code != http.StatusNotFound {
		t.Fatalf("a missing built-in = %d, want 404", code)
	}
}

func TestImportRulesResolvesAgainstTheDataDirectory(t *testing.T) {
	h, dir := ruleHub(t)
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "src", "a.yaml"), []byte(pocYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := serve(t, h.importRules, http.MethodPost, "/api/rules/import", `{"path":"src/a.yaml"}`)
	if code != http.StatusOK || out["imported"] != float64(1) {
		t.Fatalf("import = %d %v", code, out)
	}
}

func TestRulesStatusSaysWhenTheNodeHasNotReported(t *testing.T) {
	h, _ := ruleHub(t)
	code, out := serve(t, h.serveRulesStatus, http.MethodGet, "/api/rules/status", "")
	if code != http.StatusOK || out["reported"] != false {
		t.Fatalf("status = %d %v", code, out)
	}
}

// The kinds registry is the console's only list of kinds: it comes from the
// shell, so the frontend never carries a second one.
func TestRuleKindsEndpointListsTheTwelveDirectories(t *testing.T) {
	h, _ := ruleHub(t)
	code, out := serve(t, h.serveRuleKinds, http.MethodGet, "/api/rules/kinds", "")
	if code != http.StatusOK {
		t.Fatalf("kinds = %d %v", code, out)
	}
	kinds, _ := out["kinds"].([]any)
	if len(kinds) != 12 {
		t.Fatalf("kinds = %d, want 12: %v", len(kinds), out["kinds"])
	}
	first, _ := kinds[0].(map[string]any)
	if first["id"] != "fingers" || first["label"] == "" || first["format"] == "" || first["layout"] == "" {
		t.Fatalf("first kind = %v", first)
	}
	// The four per-call kinds are marked in the same registry, so the console
	// disables them without keeping a second list.
	wantPerCall := map[string]string{
		"zombie-rules":  "zombie --pwdrule/--userrule",
		"zombie-common": "zombie --pwdrule/--userrule",
		"port":          "gogo --port-config",
		"workflows":     "gogo -w",
	}
	seen := map[string]bool{}
	for _, item := range kinds {
		kind, _ := item.(map[string]any)
		id, _ := kind["id"].(string)
		hint, want := wantPerCall[id]
		if perCall, _ := kind["per_call"].(bool); perCall != want {
			t.Fatalf("kind %q per_call = %v, want %v", id, perCall, want)
		}
		if want {
			if text, _ := kind["per_call_hint"].(string); !strings.Contains(text, hint) {
				t.Fatalf("kind %q per_call_hint = %q, want it to name %q", id, text, hint)
			}
			seen[id] = true
		}
	}
	if len(seen) != len(wantPerCall) {
		t.Fatalf("per-call kinds = %v, want %v", seen, wantPerCall)
	}
	// Proton carries its three routes so the console picks one instead of
	// keeping a second list.
	for _, item := range kinds {
		kind, _ := item.(map[string]any)
		if kind["id"] != "proton" {
			continue
		}
		routes, _ := kind["routes"].([]any)
		if len(routes) != 3 || routes[0] != "keys" || routes[1] != "spray" || routes[2] != "spray-proton" {
			t.Fatalf("proton routes = %v, want keys/spray/spray-proton", kind["routes"])
		}
		return
	}
	t.Fatal("proton kind missing from the registry")
}

// The four per-call kinds are refused by the single-file write routes with a
// 400 that names the per-invocation spelling; the kinds picker still lists
// them. A container (archive or directory) is handled per entry instead, see
// TestImportMixedDirectorySkipsThePerCallEntry.
func TestRuleWritesRefuseThePerCallKinds(t *testing.T) {
	h, _ := ruleHub(t)
	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
		method  string
		target  string
		body    string
		hint    string
	}{
		{"new by kind", h.serveRuleFile, http.MethodPost, "/api/rules/file",
			`{"kind":"port","content":"- name: common\n  range: 1-1024\n"}`, "gogo --port-config"},
		{"rewrite by path", h.serveRuleFile, http.MethodPut, "/api/rules/file",
			`{"path":"workflows/quick.yaml","content":"- name: quick\n  steps: []\n","revision":""}`, "gogo -w"},
		{"upload named kind", h.uploadRules, http.MethodPost, "/api/rules/upload?kind=zombie-rules&name=pass.rule", "user:pass\n", "zombie --pwdrule/--userrule"},
		{"import named kind", h.importRules, http.MethodPost, "/api/rules/import",
			`{"path":"pass.rule","kind":"zombie-common"}`, "zombie --pwdrule/--userrule"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out := serve(t, tc.handler, tc.method, tc.target, tc.body)
			message, _ := out["error"].(string)
			if code != http.StatusBadRequest || !strings.Contains(message, "按次") || !strings.Contains(message, tc.hint) {
				t.Fatalf("%s = %d %v, want 400 naming %q", tc.name, code, out, tc.hint)
			}
		})
	}
}

// A directory that mixes a valid rule with a per-call entry imports the valid
// one and skips the per-call one by name; the response says which path and why.
func TestImportMixedDirectorySkipsThePerCallEntry(t *testing.T) {
	h, dir := ruleHub(t)
	mixed := filepath.Join(dir, "mixed")
	for path, body := range map[string]string{
		"pocs/ok.yaml": pocYAML,
		"port/x.yaml":  "- name: common\n  range: 1-1024\n",
	} {
		full := filepath.Join(mixed, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	code, out := serve(t, h.importRules, http.MethodPost, "/api/rules/import", `{"path":"mixed"}`)
	if code != http.StatusOK || out["imported"] != float64(1) || out["skipped"] != float64(1) {
		t.Fatalf("mixed import = %d %v, want the POC imported and the per-call file skipped", code, out)
	}
	errs, _ := out["errors"].([]any)
	if len(errs) != 1 || !strings.Contains(errs[0].(string), "按次") || !strings.Contains(errs[0].(string), "gogo --port-config") {
		t.Fatalf("skipped reasons = %v, want the per-call spelling", errs)
	}
	if _, err := os.Stat(filepath.Join(dir, "port", "x.yaml")); !os.IsNotExist(err) {
		t.Fatalf("the per-call entry landed: %v", err)
	}
}

// Proton writes address one of the three routes the brick loads; a flat path
// or a missing route is a 400 that names them.
func TestRuleFileRoutesProtonTemplates(t *testing.T) {
	h, dir := ruleHub(t)
	const protonYAML = "id: handler-key\ninfo:\n  name: Handler Key\nfile:\n  - extensions:\n      - all\n    matchers:\n      - type: word\n        words:\n          - handler-marker\n"
	code, out := serve(t, h.serveRuleFile, http.MethodPost, "/api/rules/file",
		`{"kind":"proton","category":"keys","content":`+quote(protonYAML)+`}`)
	if code != http.StatusOK {
		t.Fatalf("routed proton write = %d %v", code, out)
	}
	if row := first(t, out); row["path"] != "proton/keys/handler-key.yaml" {
		t.Fatalf("routed proton row = %v", row)
	}
	if _, err := os.Stat(filepath.Join(dir, "proton", "keys", "handler-key.yaml")); err != nil {
		t.Fatalf("routed proton file missing: %v", err)
	}

	code, out = serve(t, h.serveRuleFile, http.MethodPost, "/api/rules/file",
		`{"kind":"proton","content":`+quote(protonYAML)+`}`)
	message, _ := out["error"].(string)
	if code != http.StatusBadRequest || !strings.Contains(message, "proton/<路由>") {
		t.Fatalf("proton without a route = %d %v, want 400 naming the routes", code, out)
	}

	code, out = serve(t, h.serveRuleFile, http.MethodPut, "/api/rules/file",
		`{"path":"proton/flat.yaml","content":`+quote(protonYAML)+`,"revision":""}`)
	message, _ = out["error"].(string)
	if code != http.StatusBadRequest || !strings.Contains(message, "proton/<路由>") {
		t.Fatalf("flat proton write = %d %v, want 400 naming the routes", code, out)
	}
}

// The node's additive handoff failures travel through the status endpoint
// untouched: the console decides how to show them.
func TestRulesStatusPassesHandoffsThrough(t *testing.T) {
	h, dir := ruleHub(t)
	node := filepath.Join(dir, rules.NodeDir)
	state := `{"brick":3,"available":true,"handoffs":{"gogo_fingers":{"error":"gogo: fingers rejected","at":"2026-12-01T01:02:03Z"}}}`
	if err := os.WriteFile(filepath.Join(node, "state.json"), []byte(state), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := serve(t, h.serveRulesStatus, http.MethodGet, "/api/rules/status", "")
	if code != http.StatusOK {
		t.Fatalf("status = %d %v", code, out)
	}
	stateOut, _ := out["state"].(map[string]any)
	handoffs, _ := stateOut["handoffs"].(map[string]any)
	entry, _ := handoffs["gogo_fingers"].(map[string]any)
	if entry["error"] != "gogo: fingers rejected" || entry["at"] != "2026-12-01T01:02:03Z" {
		t.Fatalf("handoffs = %v, want the node's entry passed through", stateOut["handoffs"])
	}
}

// A write with a kind but no path derives the file name from the kind's
// identity: a dictionary's name is its file name.
func TestRuleFileDerivesThePathFromTheNamedKind(t *testing.T) {
	h, dir := ruleHub(t)
	code, out := serve(t, h.serveRuleFile, http.MethodPost, "/api/rules/file",
		`{"kind":"dicts","name":"words","content":"alpha\nbeta\n"}`)
	if code != http.StatusOK {
		t.Fatalf("write = %d %v", code, out)
	}
	row := first(t, out)
	if row["path"] != "dicts/words.txt" || row["origin"] != "instance" || row["lines"] != float64(2) {
		t.Fatalf("written dict = %v", row)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "dicts", "words.txt")); err != nil || string(data) != "alpha\nbeta\n" {
		t.Fatalf("dict file = %q, %v", data, err)
	}
}

// Promotion is an explicit operator action over the generated entry; a stale
// revision is a 409 and the move keeps the source block as history.
func TestPromoteRuleMovesTheGeneratedEntry(t *testing.T) {
	h, dir := ruleHub(t)
	code, out := serve(t, h.serveRuleFile, http.MethodPost, "/api/rules/file",
		`{"path":"dicts/gen/custom.txt","content":"alpha\nbeta\n"}`)
	if code != http.StatusOK {
		t.Fatalf("seed write = %d %v", code, out)
	}
	revision, _ := first(t, out)["revision"].(string)
	if code, _ := serve(t, h.serveRulePromote, http.MethodPost, "/api/rules/promote",
		`{"path":"dicts/gen/custom.txt","revision":"stale"}`); code != http.StatusConflict {
		t.Fatalf("stale promote = %d, want 409", code)
	}
	code, out = serve(t, h.serveRulePromote, http.MethodPost, "/api/rules/promote",
		`{"path":"dicts/gen/custom.txt","revision":`+quote(revision)+`}`)
	if code != http.StatusOK || out["from"] != "dicts/gen/custom.txt" || out["to"] != "dicts/custom.txt" {
		t.Fatalf("promote = %d %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "dicts", "gen", "custom.txt")); !os.IsNotExist(err) {
		t.Fatalf("the generated file is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "dicts", "custom.txt")); err != nil {
		t.Fatalf("promoted file missing: %v", err)
	}
}

// The list carries the node's fallback kinds and per-kind built-in counts so
// the page can mark them; a kind with no manifest is absent, not zero.
func TestRuleListCarriesFallbackKindsAndBuiltinCounts(t *testing.T) {
	h, dir := ruleHub(t)
	node := filepath.Join(dir, rules.NodeDir)
	if err := os.WriteFile(filepath.Join(node, "builtin-dicts.json"),
		[]byte(`{"items":[{"name":"common","lines":10},{"name":"passwords","lines":20}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(node, "state.json"),
		[]byte(`{"brick":3,"available":true,"fallback_kinds":["dicts"],"builtin":{"dicts":2}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out := serve(t, h.serveRules, http.MethodGet, "/api/rules?kind=dicts", "")
	if code != http.StatusOK {
		t.Fatalf("list = %d %v", code, out)
	}
	fallback, _ := out["fallback_kinds"].([]any)
	if len(fallback) != 1 || fallback[0] != "dicts" {
		t.Fatalf("fallback_kinds = %v", out["fallback_kinds"])
	}
	builtin, _ := out["builtin"].(map[string]any)
	if builtin["dicts"] != float64(2) {
		t.Fatalf("builtin = %v, want dicts:2", out["builtin"])
	}
	if _, ok := builtin["extract"]; ok {
		t.Fatalf("builtin = %v, want no entry for a kind with no manifest", out["builtin"])
	}
}

// The console's single-file limit is 16 MiB end to end: the handler accepts a
// body at the limit and refuses one byte more with 413, not by truncating.
func TestRuleFileAcceptsSixteenMiBAndRefusesOneByteMore(t *testing.T) {
	h, _ := ruleHub(t)
	content := strings.Repeat("x", 16<<20)
	body := `{"kind":"dicts","name":"big","content":` + quote(content) + `}`
	if code, out := serve(t, h.serveRuleFile, http.MethodPost, "/api/rules/file", body); code != http.StatusOK {
		t.Fatalf("16 MiB = %d %v", code, out)
	}
	body = `{"kind":"dicts","name":"big2","content":` + quote(content+"x") + `}`
	if code, out := serve(t, h.serveRuleFile, http.MethodPost, "/api/rules/file", body); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("16 MiB + 1 = %d %v, want 413", code, out)
	}
}

// quote renders a string the way a JSON body needs it.
func quote(text string) string {
	data, _ := json.Marshal(text)
	return string(data)
}
