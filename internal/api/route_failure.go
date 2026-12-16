package api

// 4z fork-owned. The account chain's seat on the two paths where a model
// gateway can reject a run: the executor settle hook (AfterProviderFailure in
// api.go) and a failed commander round (commander.go). Each of those upstream
// sites is one registered line into this file. Without a chain (RouteFailure
// nil) both paths run the kernel's own code; with one the failure is first
// offered to the chain manager, which switches accounts in the background, and
// the project pauses only when the chain has nothing left.

import (
	"fmt"

	"github.com/c1ayooo/4zcontrol/llmfail"
	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// freezeRouteKey records, at dispatch, which route key this run starts on. The
// node may be mid-switch when a new run launches: the run rides whatever is
// actually applied, so the frozen id — not a queued target — takes the blame
// for a failure.
func (s *Server) freezeRouteKey(runID string) {
	p := s.ProductState()
	if p.RouteCurrentKey == nil {
		return
	}
	if id := p.RouteCurrentKey(); id != "" {
		p.runKeysMu.Lock()
		if p.runKeys == nil {
			p.runKeys = map[string]string{}
		}
		p.runKeys[runID] = id
		p.runKeysMu.Unlock()
	}
}

// frozenRouteKey is the key a failed run started on: the dispatch-time freeze,
// or the manager's current key when the run predates the freeze.
func (s *Server) frozenRouteKey(runID string) string {
	p := s.ProductState()
	p.runKeysMu.Lock()
	keyID := p.runKeys[runID]
	p.runKeysMu.Unlock()
	if keyID == "" && p.RouteCurrentKey != nil {
		keyID = p.RouteCurrentKey()
	}
	return keyID
}

func (s *Server) forgetRunKey(runID string) {
	p := s.ProductState()
	p.runKeysMu.Lock()
	delete(p.runKeys, runID)
	p.runKeysMu.Unlock()
}

// afterProviderFailureRouted is the settle hook's target (api.go,
// AfterProviderFailure). Without a chain it is the kernel's own
// afterProviderFailure.
func (s *Server) afterProviderFailureRouted(runID, intentID, status string, res executor.Result) {
	if s.ProductState().RouteFailure == nil {
		s.afterProviderFailure(runID, intentID, status, res)
		return
	}
	if status != model.RunFailed {
		return
	}
	s.offerToRoute(runID, res, "模型网关拒绝请求", "")
}

// commanderProviderFailure is a failed commander round's provider branch
// (commander.go). Without a chain it is the kernel's own code: an auth/quota
// failure warns and pauses.
func (s *Server) commanderProviderFailure(runID string, res executor.Result) {
	if s.ProductState().RouteFailure == nil {
		if class := s.providerFailureClass(runID, res); class.requiresOperator() {
			s.addProviderWarning(runID, fmt.Sprintf(
				"指挥官模型凭据不可用（%s）：项目已自动暂停，检查外部模型网关后手动继续", class))
			s.pauseForProviderFailure(class, "指挥官轮次失败")
		}
		return
	}
	s.offerToRoute(runID, res, "指挥官轮次失败",
		"指挥官模型凭据不可用（%s）：项目已自动暂停，检查外部模型网关后手动继续")
}

// offerToRoute is the one place both failure paths go through with a chain:
// classify, offer the failure to the chain manager, and pause only when the
// chain did not take it. A handled failure never replays: the run stays failed
// and the commander decides on retry, exactly as before; the manager is
// switching in the background.
func (s *Server) offerToRoute(runID string, res executor.Result, why, operatorNote string) {
	// A dropped AOP link is the shell's own transport dying, not the provider
	// saying no; its recovery belongs to autoresume's transport-death path.
	// Link-death output can carry local timeout words that would misread as
	// the provider timing out.
	if res.FailureClass == aop.FailureTransport {
		return
	}
	// The chain classifies with llmfail's table (it has the timeout class the
	// kernel's classifier lacks) over the same text the kernel reads: the
	// transport result plus the journal's structured error events, so its
	// cooldown decision is made from one source.
	msg := providerFailureText(res)
	if evidence := s.providerErrorEvidence(runID); evidence != "" {
		msg += "\n" + evidence
	}
	class := llmfail.Classify(msg)
	if class == llmfail.None {
		return
	}
	handled, routeReason := s.ProductState().RouteFailure(s.frozenRouteKey(runID), class.String(), msg)
	s.forgetRunKey(runID)
	if handled {
		// 默认理由是「正在切换账号」；链耗尽又不暂停的类别（限流/瞬时）接管
		// 但不会切，路由给的理由句如实说耗尽，照带不重写。
		note := fmt.Sprintf("模型网关拒绝（%s）；账号链已接管，正在切换账号，本 run 保持失败不重放", class)
		if routeReason != "" {
			note = fmt.Sprintf("模型网关拒绝（%s）；%s", class, routeReason)
		}
		s.addProviderWarning(runID, note)
		return
	}
	if class.Pauses() {
		if operatorNote != "" {
			s.addProviderWarning(runID, fmt.Sprintf(operatorNote, class))
		}
		if routeReason != "" {
			why = routeReason
		}
		s.PauseForGatewayFailure(class.String(), why)
	}
}

// PauseForGatewayFailure is the chain manager's pause entry: the chain is
// exhausted, so the project pauses exactly as the single-key path would have.
// class is the classifier's name ("auth"/"quota"/"timeout"); it only shapes
// the reason text.
func (s *Server) PauseForGatewayFailure(class, why string) {
	f, _ := llmfail.ByName(class)
	s.pauseForProviderFailure(kernelFailure(f), why)
}

// kernelFailure maps a chain class onto the kernel's own vocabulary; the
// kernel has no timeout class, so it reads like any other non-credential
// rejection there.
func kernelFailure(f llmfail.Failure) providerFailure {
	switch f {
	case llmfail.Auth:
		return providerFailureAuth
	case llmfail.Quota:
		return providerFailureQuota
	case llmfail.Rate:
		return providerFailureRate
	default:
		return providerFailureTransient
	}
}

// ClassifyProviderErrorText classifies a gateway error text with the chain's
// table, for callers that only have a string — the chain manager sees the
// node's ConfigError, not an executor result.
func ClassifyProviderErrorText(text string) llmfail.Failure {
	return llmfail.Classify(text)
}
