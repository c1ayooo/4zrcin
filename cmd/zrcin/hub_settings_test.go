package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/c1ayooo/4zcontrol/wafpolicy"
	"github.com/c1ayooo/4zrcin/internal/project"
)

func TestInvalidProjectSettingsDoNotApplyEarlierFields(t *testing.T) {
	for _, body := range []string{
		`{"scope":"changed","max_runs":-1}`,
		`{"scope":"changed","max_runs":2,"round_timeout":"bad-duration"}`,
		`{"scope":"changed","max_runs":2,"worker_profile":"missing"}`,
	} {
		t.Run(body, func(t *testing.T) {
			h, _ := singleModelHub(t)
			mgr, err := project.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			p, err := mgr.Create("settings", "original")
			if err != nil {
				t.Fatal(err)
			}
			h.mgr = mgr
			w := httptest.NewRecorder()
			h.updateProject(w, httptest.NewRequest(http.MethodPut, "/api/projects/"+p.ID, strings.NewReader(body)), p.ID)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d: %s", w.Code, w.Body.String())
			}
			// Reopen from disk too: a rejected request must leave no partial save.
			reopened, err := project.Open(mgr.Root)
			if err != nil {
				t.Fatal(err)
			}
			got := reopened.Get(p.ID)
			if got.ScopeText() != "original" || got.RoundTimeoutRaw() != "" {
				t.Fatalf("rejected settings changed scope or timeout")
			}
			if _, ok := got.MaxRunsOverride(); ok {
				t.Fatal("rejected settings changed concurrency")
			}
		})
	}
}

// The project info response carries no premise_policy key: the field is gone
// from the API surface, not merely defaulted.
func TestProjectInfoHasNoPremisePolicyKey(t *testing.T) {
	h, _ := singleModelHub(t)
	mgr, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("surface", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	h.mgr = mgr
	var body map[string]any
	if err := json.Unmarshal(mustJSON(t, h.info(mgr.Get(p.ID))), &body); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["premise_policy"]; ok {
		t.Fatalf("project info still carries premise_policy: %v", body)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// W2 的复现：手编 manifest 写入无效 waf_policy（绕过保存接口的校验）时，
// 项目信息接口要随 waf_policy 带出校验错误（waf_policy_error），面板才能
// 告诉操作员「存了原值但没生效」；配置有效或未配置时字段省略。
func TestProjectInfoCarriesWafPolicyError(t *testing.T) {
	h, _ := singleModelHub(t)
	mgr, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("waf", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	h.mgr = mgr

	// 未配置：无字段。
	info := h.info(p)
	if info.WafPolicyError != "" {
		t.Fatalf("unconfigured error = %q, want empty", info.WafPolicyError)
	}

	// 手编无效配置（绕过 SetWafPolicy 的校验——这正是手编 manifest 的路径）。
	p.WafPolicy = &wafpolicy.Config{Version: 99, BlockedStatuses: []int{403}}
	info = h.info(p)
	if info.WafPolicyError == "" {
		t.Fatal("invalid stored policy must carry waf_policy_error")
	}
	if info.WafPolicy == nil {
		t.Fatal("the stored value must still be carried verbatim")
	}

	// 修正为有效配置：错误消失。
	if err := mgr.SetWafPolicy(p.ID, &wafpolicy.Config{Version: 1, BlockedStatuses: []int{403}}); err != nil {
		t.Fatal(err)
	}
	info = h.info(p)
	if info.WafPolicyError != "" {
		t.Fatalf("valid policy error = %q, want empty", info.WafPolicyError)
	}
}
