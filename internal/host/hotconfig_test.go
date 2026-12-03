package host

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/testutil"
)

// fakeHarness serves ConfigService/UpdateConfig and AgentService/ListAgents the
// way the real harness does (Connect JSON over HTTP/1.1).
func fakeHarness(t *testing.T, updateStatus int, updateBody string, statuses func(call int32) string) *httptest.Server {
	t.Helper()
	var calls int32
	return testutil.NewServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer host-token" {
			t.Errorf("Authorization = %q", got)
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/UpdateConfig"):
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("UpdateConfig request: %v", err)
			}
			if _, ok := body["config"].(map[string]any); !ok {
				t.Errorf("UpdateConfig body = %v", body)
			}
			// The harness's Connect handler always answers with this header; the
			// generated client refuses to decode an unlabelled body.
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(updateStatus)
			_, _ = w.Write([]byte(updateBody))
		case strings.HasSuffix(r.URL.Path, "/ListAgents"):
			n := atomic.AddInt32(&calls, 1)
			// Same header as UpdateConfig below: ListAgents reads through the
			// engine's generated client too.
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(statuses(n)))
		default:
			http.NotFound(w, r)
		}
	}))
}

func agentsJSON(provider, model string) string {
	return `{"agents":[{"hello":{"nodeId":"local"},"status":{"provider":"` + provider + `","model":"` + model + `","bound":true}}]}`
}

func fastHotApplyPoll(t *testing.T) {
	t.Helper()
	previous := hotApplyPoll
	hotApplyPoll = time.Millisecond
	t.Cleanup(func() { hotApplyPoll = previous })
}

func TestPushRuntimeConfigWaitsForAgentBinding(t *testing.T) {
	fastHotApplyPoll(t)
	srv := fakeHarness(t, http.StatusOK, `{"config":{"loaded":true}}`, func(call int32) string {
		if call == 1 {
			return agentsJSON("openai", "old-model")
		}
		return agentsJSON("openai", "new-model")
	})
	defer srv.Close()
	config := map[string]any{"llm": map[string]any{"providers": []any{map[string]any{"model": "new-model"}}}}
	if err := PushRuntimeConfig(context.Background(), srv.URL, "host-token", config, "local", "openai", "new-model", 2*time.Second, ""); err != nil {
		t.Fatal(err)
	}
}

func TestPushRuntimeConfigReportsHostRejection(t *testing.T) {
	fastHotApplyPoll(t)
	srv := fakeHarness(t, http.StatusBadRequest, `{"code":"invalid_argument","message":"model is required"}`, func(int32) string {
		return agentsJSON("openai", "old")
	})
	defer srv.Close()
	err := PushRuntimeConfig(context.Background(), srv.URL, "host-token", map[string]any{}, "local", "openai", "new", 2*time.Second, "")
	if err == nil || !strings.Contains(err.Error(), "拒绝") || !strings.Contains(err.Error(), "model is required") {
		t.Fatalf("rejection = %v", err)
	}
}

func TestPushRuntimeConfigTimesOutWithLastBinding(t *testing.T) {
	fastHotApplyPoll(t)
	srv := fakeHarness(t, http.StatusOK, `{"config":{"loaded":true}}`, func(int32) string {
		return agentsJSON("openai", "old")
	})
	defer srv.Close()
	err := PushRuntimeConfig(context.Background(), srv.URL, "host-token", map[string]any{}, "local", "openai", "wanted", 300*time.Millisecond, "")
	if err == nil || !strings.Contains(err.Error(), "超时") || !strings.Contains(err.Error(), "openai/old") {
		t.Fatalf("timeout = %v", err)
	}
}

// The hot path must not restart the host: StageConfig updates the values a
// future launch reads, and the live child keeps running.
func TestStageConfigUpdatesPendingLaunchWithoutRestart(t *testing.T) {
	h := &Host{}
	h.StageConfig([]string{"CYBER_MODEL=new"}, []string{"--config", "hub.yaml"}, []string{"--config", "node.yaml"})
	if got := h.cfg.Env; len(got) != 1 || got[0] != "CYBER_MODEL=new" {
		t.Fatalf("env = %v", got)
	}
	if got := h.cfg.HubArgs; len(got) != 2 || got[1] != "hub.yaml" {
		t.Fatalf("hub args = %v", got)
	}
	if got := h.cfg.Args; len(got) != 2 || got[1] != "node.yaml" {
		t.Fatalf("node args = %v", got)
	}
	if h.cmd != nil || h.running {
		t.Fatal("StageConfig started or touched a child process")
	}
}

func TestBindingMatchesOnlyEnforcesAskedFields(t *testing.T) {
	if !bindingMatches("anything", "") {
		t.Fatal("empty want must not be enforced (provider may be inferred by the host)")
	}
	if !bindingMatches("OpenAI", "openai") {
		t.Fatal("binding comparison should ignore case")
	}
	if bindingMatches("other", "openai") {
		t.Fatal("a different binding matched")
	}
}

// Key-only confirmation: success is the agent spending the whole window
// without a ConfigError. A ConfigError is an immediate, definitive answer.
func TestPushRuntimeConfigWatchSucceedsOnQuietWindow(t *testing.T) {
	fastHotApplyPoll(t)
	srv := fakeHarness(t, http.StatusOK, `{"config":{"loaded":true}}`, func(int32) string {
		// The binding does not change on a key-only switch: the same values
		// the whole window, which is exactly why binding confirmation cannot
		// prove anything here.
		return agentsJSON("openai", "same-model")
	})
	defer srv.Close()
	start := time.Now()
	if err := PushRuntimeConfigWatch(context.Background(), srv.URL, "host-token", map[string]any{}, "local", 80*time.Millisecond, ""); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) < 80*time.Millisecond {
		t.Fatalf("returned early after %v; a quiet window must be spent", time.Since(start))
	}
}

func TestPushRuntimeConfigWatchReportsProbeRejection(t *testing.T) {
	fastHotApplyPoll(t)
	rejected := `{"agents":[{"hello":{"nodeId":"local"},"status":{"provider":"openai","model":"m","configError":"provider probe failed: API error (402): insufficient quota"}}]}`
	srv := fakeHarness(t, http.StatusOK, `{"config":{"loaded":true}}`, func(int32) string { return rejected })
	defer srv.Close()
	err := PushRuntimeConfigWatch(context.Background(), srv.URL, "host-token", map[string]any{}, "local", time.Second, "")
	if err == nil || !strings.Contains(err.Error(), "宿主报告配置错误") || !strings.Contains(err.Error(), "402") {
		t.Fatalf("rejection = %v", err)
	}
	var rej *NodeRejection
	if !errors.As(err, &rej) || rej.Text != "provider probe failed: API error (402): insufficient quota" || !ProbeFailure(rej.Text) {
		t.Fatalf("rejection = %#v, want a typed probe failure carrying the node's text", err)
	}
}

func TestPushRuntimeConfigWatchTimesOutWhenAgentMissing(t *testing.T) {
	fastHotApplyPoll(t)
	// ListAgents answers, but never contains the pinned agent.
	srv := fakeHarness(t, http.StatusOK, `{"config":{"loaded":true}}`, func(int32) string {
		return `{"agents":[]}`
	})
	defer srv.Close()
	err := PushRuntimeConfigWatch(context.Background(), srv.URL, "host-token", map[string]any{}, "local", 60*time.Millisecond, "")
	if err == nil || !strings.Contains(err.Error(), "超时") || !strings.Contains(err.Error(), "未注册") {
		t.Fatalf("missing-agent timeout = %v", err)
	}
}

// AOF helper: ensure the fake server's shape stays the same one aop.Agents
// decodes (the host package uses the shared client, not a second decoder).
func TestFakeHarnessShapeIsReadableByAOP(t *testing.T) {
	srv := fakeHarness(t, http.StatusOK, `{}`, func(int32) string { return agentsJSON("p", "m") })
	defer srv.Close()
	agents, err := aop.New(srv.URL, "host-token").Agents(context.Background())
	if err != nil || len(agents) != 1 || agents[0].ID != "local" || agents[0].Model != "m" {
		t.Fatalf("agents = %+v err = %v", agents, err)
	}
}

// 快照过的旧错误不算「新判决」，但它也不是成功：换厂商走绑定确认，绑定对上才是
// 被接受，旧错误不拖后腿；同家换号没有绑定可看，旧错误若整个窗口都没被清掉，
// 说明节点没有接受这次下发（接受会清掉它），只能照节点仍报的那个错误判。
func TestStaleConfigErrorIsNotARejection(t *testing.T) {
	fastHotApplyPoll(t)
	stale := `{"agents":[{"hello":{"nodeId":"local"},"status":{"provider":"openai","model":"m","configError":"provider probe failed: API error (402): insufficient_quota"}}]}`
	srv := fakeHarness(t, http.StatusOK, `{"config":{"loaded":true}}`, func(int32) string { return stale })
	defer srv.Close()
	// 绑定确认：快照相同 → 绑定匹配即成功，不被旧错误拖到超时。
	if err := PushRuntimeConfig(context.Background(), srv.URL, "host-token", map[string]any{}, "local", "openai", "m", time.Second,
		"provider probe failed: API error (402): insufficient_quota"); err != nil {
		t.Fatalf("binding confirmation blocked by the stale error: %v", err)
	}
	// Watch：快照相同且从未被清掉 → 节点没有接受这次下发，类型上带着仍立着的错误。
	err := PushRuntimeConfigWatch(context.Background(), srv.URL, "host-token", map[string]any{}, "local", 60*time.Millisecond,
		"provider probe failed: API error (402): insufficient_quota")
	var rej *NodeRejection
	if !errors.As(err, &rej) || rej.Text != "provider probe failed: API error (402): insufficient_quota" {
		t.Fatalf("a standing error was taken as success: %v", err)
	}
	// 快照不同 → 照样立即判拒。
	err = PushRuntimeConfigWatch(context.Background(), srv.URL, "host-token", map[string]any{}, "local", time.Second, "")
	if err == nil || !strings.Contains(err.Error(), "宿主报告配置错误") {
		t.Fatalf("a fresh error must reject: %v", err)
	}
}

// 推送前立着的错误在窗口内被清掉 = 节点用接受回答了这次下发：这是同家换号
// 唯一的正面证据，拿到就返回，不必把窗口走完。
func TestPushRuntimeConfigWatchAcceptanceClearsStandingError(t *testing.T) {
	fastHotApplyPoll(t)
	stale := `{"agents":[{"hello":{"nodeId":"local"},"status":{"provider":"openai","model":"m","configError":"provider probe failed: API error (402): insufficient_quota"}}]}`
	srv := fakeHarness(t, http.StatusOK, `{"config":{"loaded":true}}`, func(call int32) string {
		if call == 1 {
			return stale
		}
		return agentsJSON("openai", "m")
	})
	defer srv.Close()
	start := time.Now()
	if err := PushRuntimeConfigWatch(context.Background(), srv.URL, "host-token", map[string]any{}, "local", time.Hour,
		"provider probe failed: API error (402): insufficient_quota"); err != nil {
		t.Fatalf("the node's acceptance was reported as %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("ran %v; an acceptance must end the wait at once", time.Since(start))
	}
}

// 换厂商走绑定确认：节点拒绝时不会立刻返回，而是等到超时、把原因带在错误
// 里。原因若是节点仍报的配置错误，类型上必须是 NodeRejection——账号链据此
// 冷却候选；绑定对不上但节点没报错（比如还在跑旧模型）不是对 Key 的判决。
func TestPushRuntimeConfigCarriesTypedRejection(t *testing.T) {
	fastHotApplyPoll(t)
	rejected := `{"agents":[{"hello":{"nodeId":"local"},"status":{"provider":"openai","model":"m","configError":"provider probe failed: API error (401): invalid api key"}}]}`
	srv := fakeHarness(t, http.StatusOK, `{"config":{"loaded":true}}`, func(int32) string { return rejected })
	defer srv.Close()
	for name, prev := range map[string]string{"fresh": "", "stale": "provider probe failed: API error (401): invalid api key"} {
		err := PushRuntimeConfig(context.Background(), srv.URL, "host-token", map[string]any{}, "local", "anthropic", "m2", 60*time.Millisecond, prev)
		var rej *NodeRejection
		if !errors.As(err, &rej) || rej.Text != "provider probe failed: API error (401): invalid api key" || !ProbeFailure(rej.Text) {
			t.Fatalf("%s: rejection = %#v, want the typed probe failure", name, err)
		}
		if !strings.Contains(err.Error(), "超时") {
			t.Fatalf("%s: message = %q, want the timeout wrapper", name, err.Error())
		}
	}
	plain := fakeHarness(t, http.StatusOK, `{"config":{"loaded":true}}`, func(int32) string { return agentsJSON("openai", "old") })
	defer plain.Close()
	err := PushRuntimeConfig(context.Background(), plain.URL, "host-token", map[string]any{}, "local", "openai", "m", 60*time.Millisecond, "")
	var rej *NodeRejection
	if err == nil || errors.As(err, &rej) {
		t.Fatalf("a binding mismatch without a node error = %#v, want an untyped timeout", err)
	}
}

// 节点对一次下发的回答分两种：探测失败（「provider probe failed…」）是它拿
// 这把 Key 真去试过的结论；其余文本（探测期间状态又变了、控制器不可用、
// 上下文取消）是引擎自己没做成这次检查，与 Key 无关。两者都必须原样带出，
// 由调用方决定记不记账。
func TestProbeFailure(t *testing.T) {
	for _, text := range []string{"provider probe failed", "provider probe failed: API error (402): insufficient quota"} {
		rej := &NodeRejection{Text: text}
		if !ProbeFailure(text) || rej.Error() != "宿主报告配置错误："+text {
			t.Fatalf("%q: ProbeFailure=%v message=%q", text, ProbeFailure(text), rej.Error())
		}
	}
	for _, text := range []string{"", "provider state changed while checking configuration", "provider controller is unavailable",
		"provider extension is unavailable", "context deadline exceeded", "unsupported provider \"x\""} {
		if ProbeFailure(text) {
			t.Fatalf("%q is the engine declining the check, not a verdict on the key", text)
		}
	}
}
