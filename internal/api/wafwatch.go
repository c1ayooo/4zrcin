package api

// 4z product file. WAF 识别的定点暂停（4zcontrol/wafpolicy 在外壳这一侧）。
// 日志每保全一条 HTTP 观察就把它交到这里：项目自己的 waf_policy 判定这次交互，
// 确认（封禁／挑战／限流）时只停这一个意图——登记一条带 waf 标记的人工等待，
// 按取消原因 waf 取消当前运行，意图落回 waiting。项目的暂停闸不动，其余意图
// 照常；操作员的「继续」回执是唯一的回来路径。没有指纹输入，不改道、不换出口。
// 判定本身在 internal/wafwatch。

import (
	"fmt"
	"log"
	"net/url"

	"github.com/c1ayooo/4zcontrol/wafpolicy"
	"github.com/c1ayooo/4zrcin/internal/aop/traffic"
	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/wafwatch"
)

// wafWatchFlow is the journal's one hook. Evidence lands first (the caller
// saves the capture before calling), then the project's policy judges the
// exchange; a confirmed verdict parks the intent, everything else keeps it
// running. A nil project, a nil policy or an invalid stored policy means no
// judging: nothing here may stop a run on a configuration it could not read.
func (s *Server) wafWatchFlow(run model.Run, flow *traffic.Flow) {
	if s.Project == nil || flow == nil || run.ID == "" {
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

// wafSlowdownFor is the outbound pacing this dispatch asks the node for (ms;
// 0 = none): the WAF slowdown rides only the operator-resumed turn after a
// confirmed stop. It is derived here from the ledger (a resolved WAF wait on
// the intent) and the project policy's interval — the shell presets no number,
// so an unset interval dispatches unpaced. The run records what it actually
// ran with, so the console can show the paced turn as what it is.
func (s *Server) wafSlowdownFor(in model.Intent, runID string) int {
	if s.Project == nil {
		return 0
	}
	cfg, err := s.Project.WafPolicyOf()
	if err != nil {
		// The judgment side already logs this on every captured flow; here the
		// consequence is one unpaced dispatch, which the policy's own state
		// asked for no less.
		return 0
	}
	ms, ok := wafwatch.SlowdownOf(in, cfg)
	if !ok {
		return 0
	}
	if _, err := s.Store.UpdateRun(runID, func(r *model.Run) { r.WafSlowdown = true }); err != nil {
		log.Printf("run %s：记录 WAF 减速失败：%v", runID, err)
	}
	return ms
}

// targetOf renders the flow's target for the operator-facing message: the
// host when the URL parses, the verbatim URL otherwise.
func targetOf(flow *traffic.Flow) string {
	raw := flow.GetRequest().GetUrl()
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Host
	}
	return raw
}

// pauseIntentForWAF registers the operator wait (Kind waf, structured reason)
// and cancels the run with the waf cause, under the dedup: an intent that
// already carries an unfinished WAF wait is left alone, so a burst of blocked
// requests produces one pause. A register that succeeds but cannot cancel (the
// run settled in between) resolves its own wait as unavailable — a phantom wait
// on a live run would block the operator's continue for nothing.
func (s *Server) pauseIntentForWAF(intentID, runID string, reason wafpolicy.Reason, target string) {
	ps := s.ProductState()
	ps.wafMu.Lock()
	defer ps.wafMu.Unlock()
	if in, ok := s.Store.GetIntent(intentID); ok && in.Wait != nil && in.Wait.Operator != nil &&
		in.Wait.Operator.Kind == model.OperatorWaitKindWAF && in.Wait.Operator.CompletedAt == nil {
		return
	}
	label := wafwatch.ReasonLabel(reason)
	request := fmt.Sprintf("%s：已确认目标 %s 的防护阻断了这次访问。这一个意图已停住，其余意图不受影响；确认风险解除后点「继续」恢复。", label, target)
	// 已结算的 WAF 停驻次数 = 本意图 CancelCause 为 waf 的 run 数（每次停驻取消
	// 一个 run，这个原因只在停驻处写，不另起状态）。重复命中在文案里点名轮次：
	// 「继续」后的循环每次至少烧一个 run，逐字相同的文案让操作员无从得知已经
	// 确认解除过一次又被打回来。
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
		Kind:    model.OperatorWaitKindWAF,
		Reason:  reason.String(),
		Request: request,
	})
	if err != nil {
		// The usual causes: the run settled between the event and here, or a
		// non-WAF wait already holds the intent. Neither is ours to overwrite.
		// Most of these are auxiliary runs (review/report/retest share the
		// intent but are never its current run), where not parking is by
		// design — but the fact that the target's WAF blocked this run is a
		// coverage gap the reviewer must see, so it lands on the run row (the
		// console's warning banner reads it, and the settle flush journals it)
		// instead of only the process log.
		text := fmt.Sprintf(
			"本轮出站访问命中 WAF 防护（%s：%s，目标 %s）。该轮不是意图的当前运行，按设计不暂停意图；复核与结论可能存在覆盖缺口。",
			label, reason.String(), target)
		log.Printf("[waf-watch] 意图 %s 登记暂停失败：%v", intentID, err)
		s.addRunWarning(runID, text)
		return
	}
	if err := s.CancelRunWithCause(runID, model.CancelCauseWAF, label+"：已停住这一个意图，等待操作员继续"); err != nil {
		log.Printf("[waf-watch] 意图 %s 的 run %s 取消失败，回滚等待：%v", intentID, runID, err)
		if resolveErr := s.Store.ResolveOperatorWait(intentID, registered.ID, "本轮已结束，暂停未生效", model.OperatorUnavailable); resolveErr != nil {
			log.Printf("[waf-watch] 意图 %s 回滚等待失败：%v", intentID, resolveErr)
		}
	}
}
