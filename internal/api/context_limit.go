package api

// One automatic recovery for a harness-reported context limit (D152, revised).
//
// 4zrcin does not predict the model window. The harness refuses a request that
// cannot fit (context_window_exhausted) and compacts once on an overflow before
// failing. When that structured failure reaches dispatch, the one useful action
// is a fresh attempt with a smaller brief: hard constraints and the handoff
// contract stay, optional summaries/indexes become stable ids and API pointers.
// It happens at most once per failed run, and never for a resume/wake whose
// session history is the thing that overflowed (harness compaction owns that).

import (
	"log"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// contextLimitMarkers are provider/harness contract strings, not model output:
// the harness's own error, and the stable wording of the providers it fronts.
// They are read only after a run has already failed, and only to choose between
// "retry smaller" and "leave the failure alone".
var contextLimitMarkers = []string{
	"context_window_exhausted",
	"context_length_exceeded",
	"maximum context length",
	"prompt is too long",
	"input is too long",
	"exceeds the context window",
	"exceeded the context window",
	"input length and",
	"context overflow",
	"too many tokens",
	"上下文长度",
	"上下文窗口",
}

// contextLimitFailure reports whether this failed turn was the model/window
// refusing the request size. It never fires for a successful or canceled run.
func contextLimitFailure(res executor.Result, runErr error, reason, journalEvidence string) bool {
	failed := runErr != nil || res.ExitCode != 0 || res.IsError ||
		strings.EqualFold(strings.TrimSpace(res.StopReason), "error")
	if !failed {
		return false
	}
	text := strings.ToLower(strings.Join([]string{
		res.Output, res.StopReason, reason, journalEvidence,
	}, "\n"))
	for _, marker := range contextLimitMarkers {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func (s *Server) armSlimRetry(intentID string) {
	s.slimRetryMu.Lock()
	defer s.slimRetryMu.Unlock()
	if s.slimRetryFor == nil {
		s.slimRetryFor = map[string]bool{}
	}
	s.slimRetryFor[intentID] = true
}

// takeSlimRetry consumes the flag: exactly one dispatch builds the degraded
// brief. A second context failure is left to the operator/commander.
func (s *Server) takeSlimRetry(intentID string) bool {
	s.slimRetryMu.Lock()
	defer s.slimRetryMu.Unlock()
	if !s.slimRetryFor[intentID] {
		return false
	}
	delete(s.slimRetryFor, intentID)
	return true
}

func (s *Server) clearSlimRetry(intentID string) {
	s.slimRetryMu.Lock()
	delete(s.slimRetryFor, intentID)
	s.slimRetryMu.Unlock()
}

// retryWithSlimPrompt is the one automatic retry after a harness-reported
// context limit. It mirrors fallbackToFreshSession: record the reason on the
// failed run, requeue unconfirmed messages (the new session has no history),
// and start a fresh dispatch whose brief omits optional summaries. It only acts
// while the failed run still owns the direction — pending, no stop actor, this
// run's failure on the row — so a concurrent retry/handoff cannot be clobbered.
// The preparation window is held by an in-memory reservation: the row itself is
// not pre-written, and the claim clears the failure reason.
func (s *Server) retryWithSlimPrompt(oldRunID, intentID, reason string) {
	cur, ok := s.Store.GetIntent(intentID)
	if !ok || cur.Status != model.StatusPending || cur.StoppedBy != "" || cur.StoppedReason == "" || cur.RunID != oldRunID {
		return // a newer run already took the direction, or the row is not a bare failure
	}
	const warning = "harness 报告上下文超限：已自动改用精简任务书重试一次（可选摘要转 id/API 指针，硬约束与「事实写入」规则保留）"
	if _, err := s.Store.UpdateRun(oldRunID, func(r *model.Run) {
		appendRunWarning(r, warning)
	}); err != nil {
		log.Printf("run %s: 记录上下文精简重试警告失败：%v", oldRunID, err)
	}
	if err := s.appendEvent(oldRunID, map[string]any{
		"kind": "context_slim_retry", "at": time.Now(), "intent_id": intentID,
		"from_run": oldRunID, "reason": clipRunes(reason, 300),
	}); err != nil {
		log.Printf("run %s: 记录上下文精简重试事件失败：%v", oldRunID, err)
	}
	// A fresh session has no conversation memory: saved IOA mail is still in
	// IOA and its native inbox carries it on the retry, so no ledger requeue is
	// needed.
	release := s.reserveIntent(intentID)
	defer release()
	s.armSlimRetry(intentID)
	runID, err := s.startRunWith(intentID, "", "", false, false)
	if err != nil {
		s.clearSlimRetry(intentID)
		log.Printf("上下文精简重试 %s: 新会话启动失败：%v", intentID, err)
		return
	}
	log.Printf("run %s: 上下文超限，已用精简任务书重试 run %s", oldRunID, runID)
}
