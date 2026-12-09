package api

// The shell side of the WAF stop: the journal hands every saved capture here,
// the project's own policy judges it, and a confirmed verdict parks the one
// intent behind an operator wait. The pause gate stays off — other intents
// keep running — and the operator's 继续 receipt is the only way back.
// There is no fingerprint input. The outbound slowdown (the second phase)
// is wired in dispatch: see internal/wafwatch.SlowdownOf. Nothing here
// reroutes traffic.

import (
	"fmt"
	"log"
	"net/url"
	"sync"
	"time"

	"github.com/c1ayooo/4zcontrol/wafpolicy"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/wafwatch"
	"github.com/chainreactors/cyber/aop/traffic"
)

// wafMu serializes pause decisions: two flows of one intent arriving back to
// back must not race past the dedup check into two registrations.
var wafMu sync.Mutex

// wafWatchFlow is the journal's one hook. Evidence lands first (the caller
// saves the capture before calling), then the project's policy judges the
// exchange; a confirmed verdict parks the intent, everything else keeps it
// running. A nil project or a nil policy means configured-off: no judging,
// no pauses.
func (s *Server) wafWatchFlow(run *model.Run, flow *traffic.Flow) {
	if s.Project == nil || flow == nil || run == nil {
		return
	}
	cfg, err := s.Project.WafPolicyOf()
	if err != nil {
		log.Printf("[waf-watch] 项目 %s 的 waf_policy 配置无效，本条不判定：%v", s.Project.ID, err)
		return
	}
	pause, reason, err := wafwatch.Judge(cfg, flow)
	if err != nil {
		log.Printf("[waf-watch] 项目 %s 判定失败：%v", s.Project.ID, err)
		return
	}
	if !pause {
		return
	}
	s.pauseIntentForWAF(run.IntentID, run.ID, reason, targetOf(flow))
}

// targetOf renders the flow's target for the operator-facing message: the
// host when it parses, the verbatim URL otherwise.
func targetOf(flow *traffic.Flow) string {
	raw := flow.GetRequest().GetUrl()
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return raw
}

// pauseIntentForWAF registers the operator wait (Kind=waf, structured reason)
// and cancels the run with the waf cause, under the dedup: an intent that
// already carries an unfinished WAF wait is left alone, so a burst of blocked
// requests produces one pause. A register that succeeds but cannot cancel
// (the run settled in between) resolves its own wait as unavailable — a
// phantom wait on a live run would block the operator's continue for nothing.
func (s *Server) pauseIntentForWAF(intentID, runID string, reason wafpolicy.Reason, target string) {
	wafMu.Lock()
	defer wafMu.Unlock()
	if in, ok := s.Store.GetIntent(intentID); ok && in.Wait != nil && in.Wait.Operator != nil &&
		in.Wait.Operator.Kind == "waf" && in.Wait.Operator.CompletedAt == nil {
		return
	}
	label := wafwatch.ReasonLabel(reason)
	request := fmt.Sprintf("%s：已确认目标 %s 的防护阻断了这次访问。这一个意图已停住，其余意图不受影响；确认风险解除后点「继续」恢复。", label, target)
	// W4：已结算的 WAF 停驻次数 = 本意图 CancelCause 为 waf 的 run 数（每次
	// 停驻取消一个 run，CancelCauseWAF 只在这里写，不另起状态）。重复命中
	// 在文案里点名轮次——「继续」后的循环每次至少烧一个 run，逐字相同的
	// 文案让操作员无从得知已经确认解除过一次又被打回来。
	round := 0
	for _, r := range s.Store.Runs() {
		if r.IntentID == intentID && r.CancelCause == model.CancelCauseWAF {
			round++
		}
	}
	if round > 0 {
		request += fmt.Sprintf("注意：本意图已因同一目标第 %d 次被 WAF 停住（含本次）。", round+1)
	}
	registered, err := s.Store.RegisterOperatorWait(intentID, runID, model.OperatorWait{
		Kind:    "waf",
		Reason:  reason.String(),
		Request: request,
	})
	if err != nil {
		// The usual causes: the run settled between the event and here, or a
		// non-WAF wait already holds the intent. Neither is ours to overwrite.
		// Most of these are auxiliary runs (review/report/retest share the
		// intent but are never the current run), where not parking is by
		// design — but the fact that the target's WAF blocked this run is a
		// coverage gap the reviewer must see, so it lands in the run's own
		// journal and warning list instead of only the process log.
		text := fmt.Sprintf(
			"本轮出站访问命中 WAF 防护（%s：%s，目标 %s）。该轮不是意图的当前运行，按设计不暂停意图；复核与结论可能存在覆盖缺口。",
			label, reason.String(), target)
		log.Printf("[waf-watch] 意图 %s 登记暂停失败：%v", intentID, err)
		s.addProviderWarning(runID, text)
		s.appendEventLogged(runID, "waf_watch",
			runWarningEvent{Kind: "warning", At: time.Now(), Text: text})
		return
	}
	if err := s.CancelRunWithCause(runID, model.CancelCauseWAF, label+"：已停住这一个意图，等待操作员继续"); err != nil {
		log.Printf("[waf-watch] 意图 %s 的 run %s 取消失败，回滚等待：%v", intentID, runID, err)
		if resolveErr := s.Store.ResolveOperatorWait(intentID, registered.ID, "本轮已结束，暂停未生效", model.OperatorUnavailable); resolveErr != nil {
			log.Printf("[waf-watch] 意图 %s 回滚等待失败：%v", intentID, resolveErr)
		}
	}
}
