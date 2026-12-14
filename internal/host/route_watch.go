package host

// 4z fork-owned. The confirmation the account chain needs for a key-only
// switch, next to the kernel's PushRuntimeConfig (hotconfig.go): a switched key
// keeps provider and model, so the agent binding cannot show progress; the only
// observable signals are the node's ConfigError and its absence.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aop"
)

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

// PushRuntimeConfigVerdict is the kernel's PushRuntimeConfig for the chain. A
// push the node did not confirm is read once more: a configuration error
// standing there is the node's answer to this key, joined into the returned
// error as a *NodeRejection so the manager cools the key it just tried instead
// of reading a bare timeout. The kernel's own reason stays in the message: a
// document the Hub refused is still reported as that refusal.
func PushRuntimeConfigVerdict(ctx context.Context, endpoint, token string, config map[string]any, agentID, wantProvider, wantModel string, timeout time.Duration) error {
	err := PushRuntimeConfig(ctx, endpoint, token, config, agentID, wantProvider, wantModel, timeout)
	if err == nil {
		return nil
	}
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	agents, agErr := aop.New(endpoint, token).Agents(readCtx)
	if ag, ok := aop.Find(agents, agentID); agErr == nil && ok && ag.ConfigError != "" {
		return fmt.Errorf("%w；%w", err, &NodeRejection{Text: ag.ConfigError})
	}
	return err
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
