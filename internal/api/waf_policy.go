package api

// 4z product file. WAF 识别策略的读写（4zcontrol/wafpolicy）：项目面的
// /api/waf-policy。策略存项目清单的 waf_policy，判定在 internal/api/wafwatch.go。

import (
	"encoding/json"
	"net/http"

	"github.com/c1ayooo/4zcontrol/wafpolicy"
)

type wafPolicySettings struct {
	// WafPolicy is the stored policy, exactly as the manifest holds it; null
	// means the engagement is not identifying anything.
	WafPolicy *wafpolicy.Config `json:"waf_policy"`
	// WafPolicyError is why the stored policy does not validate (a hand-edited
	// manifest). The route returns the policy anyway so the console can show
	// and fix it; the judgment side ignores it until then.
	WafPolicyError string `json:"waf_policy_error,omitempty"`
}

func (s *Server) wafPolicySettings() wafPolicySettings {
	out := wafPolicySettings{WafPolicy: s.Project.WafPolicyConfig()}
	if out.WafPolicy == nil {
		return out
	}
	if _, err := wafpolicy.Validate(*out.WafPolicy); err != nil {
		out.WafPolicyError = err.Error()
	}
	return out
}

// getWafPolicy handles GET /api/waf-policy.
func (s *Server) getWafPolicy(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.wafPolicySettings())
}

// putWafPolicy handles PUT /api/waf-policy: the body is {"waf_policy":
// <policy>|null}. The policy is validated whole before anything persists, so a
// bad field keeps the previous policy untouched; null clears it. The judgment
// side reads the manifest on every captured flow, so the new policy applies to
// the next capture with nothing to re-arm.
func (s *Server) putWafPolicy(w http.ResponseWriter, r *http.Request) {
	if s.Project == nil {
		writeErr(w, http.StatusConflict, "独立服务没有项目清单，无法保存 WAF 识别策略")
		return
	}
	var in struct {
		WafPolicy json.RawMessage `json:"waf_policy"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil || len(in.WafPolicy) == 0 {
		writeErr(w, http.StatusBadRequest, `请求体需要 {"waf_policy": {…}} 或 {"waf_policy": null}`)
		return
	}
	var stored *wafpolicy.Config
	if string(in.WafPolicy) != "null" {
		var cfg wafpolicy.Config
		if err := json.Unmarshal(in.WafPolicy, &cfg); err != nil {
			writeErr(w, http.StatusBadRequest, "waf_policy 不是合法的 JSON 对象")
			return
		}
		if _, err := wafpolicy.Validate(cfg); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		stored = &cfg
	}
	// A settings save and a delete end at the same manifest: hold the
	// project's lifecycle lock for the write, as the hub's settings save does.
	unlock, locked := s.Project.TryLockLifecycle()
	if !locked {
		writeErr(w, http.StatusConflict, "项目正在执行另一个操作（保存或删除），稍后重试")
		return
	}
	defer unlock()
	if err := s.Project.SetWafPolicy(stored); err != nil {
		writeErr(w, http.StatusInternalServerError, "保存失败："+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.wafPolicySettings())
}
