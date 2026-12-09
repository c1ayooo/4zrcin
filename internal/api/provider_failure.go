package api

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/c1ayooo/4zcontrol/llmfail"
	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/project"
)

// Gateway failures are reported from provider error events. Authentication
// rejection, exhausted quota and provider timeouts pause project work (see
// requiresOperator) — unless the account chain (internal/llmroute, wired in
// handleGatewayFailure) first hands the failure to the next account. Within
// one run, retry policy belongs to the transport; model messages and tool
// results never drive this classifier.
//
// The classification table has exactly one copy, in 4zcontrol/llmfail; the
// shell only maps results onto its own vocabulary through the constants below.
type providerFailure = llmfail.Failure

const (
	providerFailureNone      = llmfail.None
	providerFailureAuth      = llmfail.Auth
	providerFailureQuota     = llmfail.Quota
	providerFailureRate      = llmfail.Rate
	providerFailureTimeout   = llmfail.Timeout
	providerFailureTransient = llmfail.Transient
)

// classifyProviderFailure turns one failed run's structured result into a
// credential class. Success is not classified. The text it reads is only the
// provider contract (see the file comment); callers pass a Result whose Output
// may have the journal's error-event texts appended. The matching table lives
// in llmfail — this wrapper keeps the shell's success short-circuit and its
// text source in one place.
func classifyProviderFailure(res executor.Result) providerFailure {
	if !res.IsError && !strings.EqualFold(strings.TrimSpace(res.StopReason), "error") {
		return providerFailureNone
	}
	return llmfail.Classify(providerFailureText(res))
}

// providerFailureText is the exact text the classifier may read: the
// transport's stderr/Output plus the harness's stop reason. Never model
// messages, never tool output.
func providerFailureText(res executor.Result) string {
	return res.Output + "\n" + res.StopReason
}

// providerErrorEvidence reads the run's journal and returns the text of the
// harness's own error events only. Provider failures show up there as
// `API error (<NNN>): …`. The rows the control plane itself wrote — media
// preservation failures, decode failures of relayed payloads — carry
// ErrorSource=shell and are skipped by that marker, not by their text: their
// local "i/o timeout" wording must never read as the provider timing out.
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
		if line == "" {
			continue
		}
		var ev struct {
			Kind        string `json:"kind"`
			Text        string `json:"text"`
			ErrorSource string `json:"error_source"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		if ev.Kind != executor.KindError || ev.ErrorSource != "" || ev.Text == "" {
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
	// The lookup lives in llmfail next to the classification table, so a new
	// class needs one edit there and nowhere else.
	f, _ := llmfail.ByName(class)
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
	// A dropped AOP link is the shell's own transport dying, not the provider
	// saying no; its recovery belongs to autoresume's transportDeath path
	// (autoresume.go). The credential classifier only reads provider contract
	// text, and link-death output can carry local timeout words that would
	// misread as a provider timeout and pause the project.
	if res.FailureClass == aop.FailureTransport {
		return
	}
	class := s.providerFailureClass(runID, res)
	if class == providerFailureNone {
		return
	}
	if s.RouteFailure == nil {
		if class.Pauses() {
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
	if class.Pauses() {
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

// pauseForProviderFailure is D67 wired. A credential that is gone, a quota
// that ran out and a provider that times the request out are not transient
// errors: retrying them on a heartbeat only burns rounds and leaves
// half-finished cases. Stop dispatch, pause the commander and cancel live runs
// (their intents settle back to pending); only POST /api/project/resume brings
// the project back, and a human decides when. One consecutive failure streak
// registers and notifies exactly once; the streak state resets on resume.
// While the project sits on this pause, a different fault class moves the
// recorded class and announces once; a pause asked for by something else is
// left exactly as it is.
func (s *Server) pauseForProviderFailure(class providerFailure, why string) {
	// Already paused on the same class: nothing to update or announce.
	// Already paused on a DIFFERENT class: the operator is repairing the wrong
	// thing if the state still claims the old one, so the recorded class moves
	// and the new class announces once (llmfail's interleaved-classes rule) —
	// while the pause kind and the already-canceled runs stay untouched.
	if s.paused.Load() {
		if s.ModelFaultClassOf() == class.String() {
			return
		}
		// Only the provider-fault pause describes a fault class. A pause the
		// operator, the run window or a stand-by asked for keeps its own cause:
		// a provider failure landing on it (a run settling late) is not what
		// paused the project, so nothing here relabels or announces it.
		if !s.parkedOnProviderFault() {
			return
		}
		if s.modelFaultDedupe.ShouldAnnounce(class) {
			s.setModelFaultClass(class.String())
			if s.ModelFaultPauseNotify != nil {
				title, summary := providerFaultNotice(s.Project)
				s.ModelFaultPauseNotify(title, summary)
			}
			log.Printf("provider_event=fault_class_changed class=%s", class)
		}
		return
	}
	// The dedupe closes the window between concurrent runs failing before the
	// paused gate is visible: the first pausing failure in a streak registers
	// the pause and notifies, the rest find either the gate or the dedupe
	// closed. setProjectPausedKind resets it when the project un-pauses.
	if !s.modelFaultDedupe.ShouldAnnounce(class) {
		return
	}
	s.SetPaused(true)
	reason := providerFaultPauseReason(class, why)
	if s.Decider != nil {
		s.Decider.PauseFor(reason)
	}
	canceled := s.CancelAllWithCause(model.CancelCausePause, reason)
	// The class rides the pause as runtime memory: the state endpoint surfaces
	// it as model_fault_class, and the resume funnel clears it.
	s.setModelFaultClass(class.String())
	log.Printf("provider_event=project_paused class=%s why=%q canceled=%d", class, why, canceled)
	if s.ModelFaultPauseNotify != nil {
		title, summary := providerFaultNotice(s.Project)
		s.ModelFaultPauseNotify(title, summary)
	}
}

// parkedOnProviderFault reports whether the project's current pause is the
// provider-fault one, by the one classification the state endpoint answers
// with (projectStateLocked).
func (s *Server) parkedOnProviderFault() bool {
	s.controlMu.Lock()
	defer s.controlMu.Unlock()
	return s.projectStateLocked().Kind == pauseKindProviderFault
}

// providerFaultPauseReason names the cause per failure class with the project
// entry and the recovery advice. It never quotes provider error text: the
// operator repairs the account or the config, not the message.
func providerFaultPauseReason(class providerFailure, why string) string {
	switch class {
	case providerFailureQuota:
		return fmt.Sprintf("模型额度耗尽，项目已自动暂停（%s）：补充额度或调整模型配置后，从项目页继续恢复运行", why)
	case providerFailureTimeout:
		return fmt.Sprintf("模型请求持续超时，项目已自动暂停（%s）：确认模型服务可用后，从项目页继续恢复运行", why)
	case providerFailureAuth:
		return fmt.Sprintf("模型认证被拒，项目已自动暂停（%s）：修复凭据或模型配置后，从项目页继续恢复运行", why)
	default:
		return fmt.Sprintf("模型网关不可用（%s，%s）：检查外部模型网关后手动继续", class, why)
	}
}

// providerFaultNotice builds the operator-facing notification. The title
// carries the project name; the summary carries the project entry and the
// recovery advice. Neither carries provider error text.
func providerFaultNotice(p *project.Project) (string, string) {
	name := ""
	if p != nil {
		name = p.Name
		if name == "" {
			name = p.ID
		}
	}
	title := "模型异常暂停"
	summary := "修复模型配置或凭据后，从项目页继续恢复运行。"
	if name != "" {
		title = "「" + name + "」" + title
		summary = "项目入口：控制台「" + name + "」项目页；" + summary
	}
	return title, summary
}

// addProviderWarning appends one operator-facing warning to a run. Warnings are
// diagnostics, not facts: they never change a run's status or an intent's state.
// The append itself lives in addRunWarning so every warning source shares one
// dedupe rule.
func (s *Server) addProviderWarning(runID, text string) {
	s.addRunWarning(runID, text)
}
