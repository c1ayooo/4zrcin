package host

// Configuration hot update against a running harness.
//
// The supervisor's Update() restarts the child so it re-reads its --config file.
// The harness also exposes ConfigService/UpdateConfig, which commits the shared
// configuration (llm/agent/traffic) and broadcasts a reload to every connected
// scan. A model-only settings save uses this path and only falls back to Update()
// when the host is offline, rejects the document, or does not report the new
// provider/model within the bounded wait.
//
// The wait is a read-only confirmation, not a retry: the config was already
// committed by the host. A timeout means "the running agents did not show the
// new binding", which is exactly when the restart fallback is the honest answer.
//
// A node answers a reload with Ok (the Hub clears its ConfigError) or with an
// error (the Hub stores it as ConfigError). That text is the only per-reload
// signal, and it carries no revision: an error that already stood before the
// push reads the same as the same error answered again.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aop"
)

// HotApplyTimeout bounds how long the control plane waits for the running host
// to report the pushed provider/model. The config commit itself is usually
// immediate; a scan reload that has not answered within this window should take
// the restart path instead of leaving the console waiting.
const HotApplyTimeout = 10 * time.Second

// hotApplyPoll is the ListAgents confirmation interval. It is a variable so the
// tests can shorten the window without sleeping for the real timeout.
var hotApplyPoll = 250 * time.Millisecond

// PushRuntimeConfig commits one shared configuration document to the running
// harness and waits until its agent reports the expected provider/model. config
// is the DistributeConfig object ({"llm": {...}, "extensions": {...}}); agentID
// pins the local agent when the host serves more than one.
//
// The returned error distinguishes the stages: an UpdateConfig rejection is
// returned as-is (the operator needs the host's reason), while an unmet
// confirmation is reported with the last observed binding so the caller can log
// why it fell back to a restart.
// prevError is the agent's ConfigError before the push: an identical error
// during confirmation is the previous candidate's leftover, not this push's
// verdict (agent status carries no config revision). Empty keeps the old
// behaviour of treating any error as disqualifying.
func PushRuntimeConfig(ctx context.Context, endpoint, token string, config map[string]any, agentID, wantProvider, wantModel string, timeout time.Duration, prevError string) error {
	client := aop.New(endpoint, token)
	if _, err := client.UpdateConfig(ctx, config); err != nil {
		return fmt.Errorf("宿主拒绝热更新：%w", err)
	}
	if timeout <= 0 {
		timeout = HotApplyTimeout
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// lastBinding is the most recent successful read; lastErr is the fallback
	// when no read ever succeeded. A read that races the deadline must not hide
	// the binding an earlier poll already observed.
	lastBinding, lastErr := "", ""
	// lastRejected is the node error standing at the most recent read. It rides
	// on the timeout error: with no matching binding, an error the node still
	// reports is its answer to this push, whether or not it already stood
	// before (see NodeRejection).
	var lastRejected *NodeRejection
	for {
		agents, err := client.Agents(waitCtx)
		if err == nil {
			agent, found := aop.Find(agents, agentID)
			lastRejected = nil
			switch {
			case !found:
				lastBinding = "宿主未注册本机执行者"
			case agent.ConfigError != "" && agent.ConfigError != prevError:
				lastRejected = &NodeRejection{Text: agent.ConfigError}
				lastBinding = lastRejected.Error()
			case bindingMatches(agent.Provider, wantProvider) && bindingMatches(agent.Model, wantModel):
				return nil
			default:
				if agent.ConfigError != "" {
					lastRejected = &NodeRejection{Text: agent.ConfigError}
				}
				lastBinding = fmt.Sprintf("宿主当前绑定 %s/%s", agent.Provider, agent.Model)
			}
			lastErr = ""
		} else if lastBinding == "" {
			lastErr = "读取宿主 agent 失败：" + err.Error()
		}
		select {
		case <-waitCtx.Done():
			reason := lastBinding
			if reason == "" {
				reason = lastErr
			}
			if reason == "" {
				reason = waitCtx.Err().Error()
			}
			return &applyTimeout{timeout: timeout, reason: reason, rejected: lastRejected}
		case <-time.After(hotApplyPoll):
		}
	}
}

// RejectWindow is the confirmation window for a key-only switch. The node's
// probe of a replacement key takes up to 5s (the replacement budget in
// agent/provider), plus queueing margin: a switch counts as applied once the
// node has spent this long WITHOUT reporting a ConfigError. That is absence of
// evidence by construction — the agent status has no config revision to show —
// and callers must present it as "节点未报告拒绝", never as a confirmed binding.
const RejectWindow = 8 * time.Second

// PushRuntimeConfigWatch pushes and confirms a key-only switch: the provider
// and model do not change, so agent status cannot show progress; the only
// observable signals are ConfigError and its absence. prevError is the agent's
// ConfigError snapshot taken before the push. The three outcomes:
//   - a different ConfigError appears: the node's verdict, returned at once;
//   - the error is cleared (prevError was non-empty): the node accepted, and
//     this is the one piece of positive evidence a key-only switch can get;
//   - prevError was empty and rejectWindow passes without an error: no
//     rejection was reported. That is absence of evidence by construction —
//     present it as such, never as a confirmed binding.
//
// An error that stood before the push and is never cleared means the node did
// not take this push either (accepting clears it), so it is returned as the
// node's answer. Reading it as success would mark a rejected key as applied.
func PushRuntimeConfigWatch(ctx context.Context, endpoint, token string, config map[string]any, agentID string, rejectWindow time.Duration, prevError string) error {
	client := aop.New(endpoint, token)
	if _, err := client.UpdateConfig(ctx, config); err != nil {
		return fmt.Errorf("宿主拒绝热更新：%w", err)
	}
	if rejectWindow <= 0 {
		rejectWindow = RejectWindow
	}
	waitCtx, cancel := context.WithTimeout(ctx, rejectWindow+2*time.Second)
	defer cancel()
	start := time.Now()
	lastProblem := ""
	for {
		agents, err := client.Agents(waitCtx)
		if err == nil {
			agent, found := aop.Find(agents, agentID)
			switch {
			case !found:
				lastProblem = "宿主未注册本机执行者"
			case agent.ConfigError == "":
				if prevError != "" {
					return nil
				}
				lastProblem = ""
			case agent.ConfigError != prevError:
				return &NodeRejection{Text: agent.ConfigError}
			default:
				lastProblem = "" // the standing error: keep watching for the window
			}
		} else if lastProblem == "" {
			lastProblem = "读取宿主 agent 失败：" + err.Error()
		}
		if lastProblem == "" && time.Since(start) >= rejectWindow {
			if prevError != "" {
				// Never cleared through the window: the node did not take this
				// push, and the standing text is its account of why.
				return &NodeRejection{Text: prevError}
			}
			return nil
		}
		select {
		case <-waitCtx.Done():
			if lastProblem != "" {
				return fmt.Errorf("确认超时：%s", lastProblem)
			}
			return fmt.Errorf("确认窗口未走完：%v", waitCtx.Err())
		case <-time.After(hotApplyPoll):
		}
	}
}

// NodeRejection is the node's error answer to a pushed configuration. Text is
// the engine's own ConfigError string. The agent status has no config
// revision, so an error that already stood before the push is delivered with
// the same type when the node never clears it: not accepting is the only
// answer a key-only push can observe, and the standing text is the node's
// account of it.
type NodeRejection struct{ Text string }

func (e *NodeRejection) Error() string { return "宿主报告配置错误：" + e.Text }

// probeFailedPrefix is the engine's State.Update text for a client that failed
// the probe it must pass before replacing the running one
// (agent/provider/state.go).
const probeFailedPrefix = "provider probe failed"

// ProbeFailure reports whether a node error is its verdict on the pushed key
// and endpoint: the node built the client, probed it, and the probe failed.
// Any other text — the provider state changed during the check, the controller
// was unavailable, the context was cancelled — means the engine did not run
// the check. That is not a verdict on the key and must never cool one.
func ProbeFailure(text string) bool {
	return strings.HasPrefix(text, probeFailedPrefix)
}

// applyTimeout is PushRuntimeConfig's unmet confirmation. rejected is the node
// error standing at the last read, nil when none did.
type applyTimeout struct {
	timeout  time.Duration
	reason   string
	rejected *NodeRejection
}

func (e *applyTimeout) Error() string {
	return fmt.Sprintf("等待宿主应用模型配置超时（%s）：%s", e.timeout, e.reason)
}

// Unwrap returns an untyped nil when no error stood: a typed nil would
// satisfy errors.As and hand callers a nil *NodeRejection.
func (e *applyTimeout) Unwrap() error {
	if e.rejected == nil {
		return nil
	}
	return e.rejected
}

// bindingMatches compares one binding field. An empty want means "not asserted":
// the runtime file may legitimately leave provider blank (the host infers it
// from the base URL), so only a value the caller asked for is enforced.
func bindingMatches(got, want string) bool {
	want = strings.TrimSpace(want)
	if want == "" {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(got), want)
}

// StageConfig records the environment/flags a future launch must use without
// touching the live child. The hot-update path commits the new configuration to
// the running host, so the control plane must not restart it; the pending
// values still have to be in place for a crash restart.
func (h *Host) StageConfig(env, hubArgs, nodeArgs []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cfg.Env = append([]string(nil), env...)
	h.cfg.HubArgs = append([]string(nil), hubArgs...)
	h.cfg.Args = append([]string(nil), nodeArgs...)
}
