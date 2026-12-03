package api

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// Gateway failures are reported from provider error events. Authentication and
// quota rejection pause project work — unless the account chain
// (internal/llmroute, wired in handleGatewayFailure) first hands the failure to
// the next account. Within one run, retry policy belongs to the transport;
// model messages and tool results never drive this classifier.
type providerFailure int

const (
	providerFailureNone providerFailure = iota
	// providerFailureAuth: the provider rejected the credential (401/403,
	// invalid key, unauthorized).
	providerFailureAuth
	// providerFailureQuota: the credential is valid but out of quota/balance.
	providerFailureQuota
	// providerFailureRate: throttled (429, rate limit, overloaded). The key is
	// good and the engine's in-run retries usually absorb it; the account chain
	// still cools the key once a whole run has failed on it — one data point
	// per exhausted retry chain, not per 429.
	providerFailureRate
	// providerFailureTransient: anything else that failed the turn (network,
	// 5xx, harness error). Retrying may help; in route mode these cool the
	// connection (the endpoint is down), never one key.
	providerFailureTransient
)

func (f providerFailure) String() string {
	switch f {
	case providerFailureAuth:
		return "auth"
	case providerFailureQuota:
		return "quota"
	case providerFailureRate:
		return "rate"
	case providerFailureTransient:
		return "transient"
	default:
		return "none"
	}
}

// requiresOperator identifies terminal gateway rejection.
func (f providerFailure) requiresOperator() bool {
	return f == providerFailureAuth || f == providerFailureQuota
}

// providerFailureRule is one table row. Order is fixed: exact provider codes
// before fuzzy words, auth before quota before rate.
type providerFailureRule struct {
	class   providerFailure
	needles []string
}

// providerFailureRules is the single table the classifier reads. Needles are
// lowercase; the harness format is `API error (<NNN>): <message>` and vendor
// bodies use the code names below.
var providerFailureRules = []providerFailureRule{
	{providerFailureAuth, []string{
		"api error (401)", "api error (403)",
		"invalid_api_key", "invalid api key", "incorrect api key",
		"unauthorized", "authentication", "authentication_error",
		"permission denied", "invalid token",
	}},
	{providerFailureQuota, []string{
		"api error (402)",
		"insufficient_quota", "insufficient quota",
		"insufficient_balance", "insufficient balance",
		"quota exceeded", "quota_exceeded", "billing", "credit balance",
		"payment required", "余额", "欠费",
		"额度已用尽", "额度用尽", "额度不足", "配额不足", "配额已用完",
	}},
	{providerFailureRate, []string{
		"api error (429)", "rate limit", "rate_limit", "too many requests",
		"overloaded", "overloaded_error",
	}},
}

// classifyProviderFailure turns one failed run's structured result into a
// credential class. Success is not classified. The text it reads is only the
// provider contract (see the file comment); callers pass a Result whose Output
// may have the journal's error-event texts appended.
func classifyProviderFailure(res executor.Result) providerFailure {
	if !res.IsError && !strings.EqualFold(strings.TrimSpace(res.StopReason), "error") {
		return providerFailureNone
	}
	text := strings.ToLower(providerFailureText(res))
	for _, rule := range providerFailureRules {
		for _, needle := range rule.needles {
			if strings.Contains(text, needle) {
				return rule.class
			}
		}
	}
	return providerFailureTransient
}

// providerFailureText is the exact text the classifier may read: the
// transport's stderr/Output plus the harness's stop reason. Never model
// messages, never tool output.
func providerFailureText(res executor.Result) string {
	return res.Output + "\n" + res.StopReason
}

// providerErrorEvidence reads the run's journal and returns the text of its
// kind=error events only. Provider failures show up there as
// `API error (401): …`; the tool/message events around them are context for a
// human, not a credential signal, so they are ignored.
func (s *Server) providerErrorEvidence(runID string) string {
	if strings.TrimSpace(s.DataDir) == "" || !isPlainID(runID) {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(s.DataDir, "runs", runID+".jsonl"))
	if err != nil || len(data) == 0 {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	// A provider failure is at the end of the turn; the head is thousands of
	// ordinary events.
	if len(lines) > 400 {
		lines = lines[len(lines)-400:]
	}
	var b strings.Builder
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || !strings.Contains(line, `"kind":"`+executor.KindError+`"`) {
			continue
		}
		var ev struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		if ev.Kind != executor.KindError || ev.Text == "" {
			continue
		}
		b.WriteString(ev.Text)
		b.WriteByte('\n')
	}
	return b.String()
}

// PauseForGatewayFailure is the route manager's pause entry: the account
// chain exhausted while handling a credential rejection, so the shell pauses
// exactly as the single-key path would have. class is the classifier's name
// ("auth"/"quota"/…); it only shapes the reason text.
func (s *Server) PauseForGatewayFailure(class, why string) {
	var f providerFailure
	for _, c := range []providerFailure{providerFailureAuth, providerFailureQuota, providerFailureRate, providerFailureTransient} {
		if c.String() == class {
			f = c
			break
		}
	}
	s.pauseForProviderFailure(f, why)
}

// ClassifyProviderErrorText classifies a gateway error text with the same
// table the run classifier reads, for callers that only have a string — the
// route manager sees the node's ConfigError, not an executor result.
func ClassifyProviderErrorText(text string) providerFailure {
	return classifyProviderFailure(executor.Result{IsError: true, StopReason: "error", Output: text})
}

// freezeRouteKey records, at dispatch, which route key this run starts on. The
// node may be mid-switch when a new run launches: the run rides whatever is
// actually applied, so the frozen id — not a queued target — takes the blame
// for a failure.
func (s *Server) freezeRouteKey(runID string) {
	if s.RouteCurrentKey == nil {
		return
	}
	if id := s.RouteCurrentKey(); id != "" {
		s.runKeysMu.Lock()
		if s.runKeys == nil {
			s.runKeys = map[string]string{}
		}
		s.runKeys[runID] = id
		s.runKeysMu.Unlock()
	}
}

// frozenRouteKey is the key a failed run started on: the dispatch-time freeze,
// or the manager's current key when the run predates the hook.
func (s *Server) frozenRouteKey(runID string) string {
	s.runKeysMu.Lock()
	keyID := s.runKeys[runID]
	s.runKeysMu.Unlock()
	if keyID == "" && s.RouteCurrentKey != nil {
		keyID = s.RouteCurrentKey()
	}
	return keyID
}

func (s *Server) forgetRunKey(runID string) {
	s.runKeysMu.Lock()
	delete(s.runKeys, runID)
	s.runKeysMu.Unlock()
}

// handleGatewayFailure is the one place both failure paths — the executor
// settle hook and the commander round — go through: classify, offer the
// failure to the route manager, and pause only when the route is not in
// charge. A handled failure never replays: the run stays failed and the
// commander decides on retry, exactly as before; the manager is switching in
// the background.
func (s *Server) handleGatewayFailure(runID string, res executor.Result, why, operatorNote string) {
	class := s.providerFailureClass(runID, res)
	if class == providerFailureNone {
		return
	}
	if s.RouteFailure == nil {
		if class.requiresOperator() {
			if operatorNote != "" {
				s.addProviderWarning(runID, operatorNote)
			}
			s.pauseForProviderFailure(class, why)
		}
		s.forgetRunKey(runID)
		return
	}
	// The route sees the same text the classifier reads: transport output plus
	// the journal's structured error events, so its cooldown decision is made
	// from one source.
	msg := res.Output
	if evidence := s.providerErrorEvidence(runID); evidence != "" {
		msg += "\n" + evidence
	}
	handled, routeReason := s.RouteFailure(s.frozenRouteKey(runID), class.String(), msg)
	s.forgetRunKey(runID)
	if handled {
		s.addProviderWarning(runID, fmt.Sprintf(
			"模型网关拒绝（%s）；账号链路由已接管，正在切换账号，本 run 保持失败不重放", class))
		return
	}
	if class.requiresOperator() {
		if operatorNote != "" {
			// operatorNote 带 %s 的按分类填入，恢复无路由时的逐字原文。
			s.addProviderWarning(runID, fmt.Sprintf(operatorNote, class))
		}
		if routeReason != "" {
			why = routeReason
		}
		s.pauseForProviderFailure(class, why)
	}
}

// afterProviderFailure reports terminal gateway rejection; credentials and
// retries belong to the account chain now, never to task orchestration.
func (s *Server) afterProviderFailure(runID, intentID, status string, res executor.Result) {
	if status != model.RunFailed {
		return
	}
	s.handleGatewayFailure(runID, res, "模型网关拒绝请求", "")
}

// providerFailureClass merges the transport result with the journal's structured
// error events and classifies it. Both the executor hook and the commander round
// use this one function, so "is this the provider saying no?" has one answer.
func (s *Server) providerFailureClass(runID string, res executor.Result) providerFailure {
	probe := res
	if evidence := s.providerErrorEvidence(runID); evidence != "" {
		probe.Output = probe.Output + "\n" + evidence
	}
	return classifyProviderFailure(probe)
}

// pauseForProviderFailure is D67 wired. A credential that is gone is not a
// transient error: retrying it on a heartbeat only burns rounds and leaves
// half-finished cases. Stop dispatch, pause the commander and cancel live runs
// (their intents settle back to pending); only POST /api/project/resume brings
// the project back, and a human decides when.
func (s *Server) pauseForProviderFailure(class providerFailure, why string) {
	if s.paused.Load() {
		return
	}
	s.SetPaused(true)
	reason := fmt.Sprintf("模型网关不可用（%s，%s）：检查外部模型网关后手动继续", class, why)
	if s.Decider != nil {
		s.Decider.PauseFor(reason)
	}
	canceled := s.CancelAllWithCause(model.CancelCausePause, reason)
	log.Printf("provider_event=project_paused class=%s why=%q canceled=%d", class, why, canceled)
}

// addProviderWarning appends one operator-facing warning to a run. Warnings are
// diagnostics, not facts: they never change a run's status or an intent's state.
// The append itself lives in addRunWarning so every warning source shares one
// dedupe rule.
func (s *Server) addProviderWarning(runID, text string) {
	s.addRunWarning(runID, text)
}
