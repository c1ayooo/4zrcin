package api

// 复测的两个入口：发起（202 排队）与读取台账（历史与状态）。校验在同步半
// 段给出明确错误：404 是 id 不存在，409 是资格不符、复核/复测互斥或台账里
// 已有进行中的复测——每一种都是操作员能行动的事实，不是泛化的「失败」。
// 复测编排（互斥、运行、结论落账）在 internal/verifier（与复核共享同一把
// 运行互斥与同一套只读凭据/围栏钩子）。

import (
	"errors"
	"net/http"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/verifier"
)

// startFactRetest handles POST /api/facts/{id}/retest.
func (s *Server) startFactRetest(w http.ResponseWriter, r *http.Request) {
	if s.Verifier == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "复测未启用"})
		return
	}
	if s.deleting.Load() {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "项目正在删除：不能发起复测"})
		return
	}
	// 复测是对外执行，受运行窗口与模型故障暂停约束；判定只有一个，见
	// retestPauseRefusal。
	state := s.projectState()
	if code, msg := retestPauseRefusal(state); code != "" {
		body := map[string]any{"error": msg, "code": code}
		if state.RunWindowNextStart != "" {
			body["run_window_next_start"] = state.RunWindowNextStart
		}
		if state.ModelFaultClass != "" {
			body["model_fault_class"] = state.ModelFaultClass
		}
		writeJSON(w, http.StatusConflict, body)
		return
	}
	id := r.PathValue("id")
	err := s.Verifier.StartRetest(s.Ctx, id, nil)
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, map[string]any{"queued": true, "fact_id": id})
	case errors.Is(err, verifier.ErrFactNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
	case retestConflict(err):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
	default:
		// 编排自己能扛的失败都扛了；走到这里的错误没有已知的操作员动作。
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
	}
}

// listFactRetests handles GET /api/facts/{id}/retests: the fact's retest
// history, newest first. A fact with no retests answers an empty list, not an
// error — the console renders the button either way.
func (s *Server) listFactRetests(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	// 没有历史的事实回答空数组：界面按 id 打开详情前先有事实，这里的 404
	// 不会给操作员任何新信息。
	writeJSON(w, http.StatusOK, map[string]any{"retests": s.Store.Retests(id)})
}

// retestConflict 报告一个错误是不是复测入口该回 409 的那类：资格、互斥、
// 双发、跨节点不共享目录，都是操作员能行动的拒绝，不是 5xx。
func retestConflict(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, verifier.ErrBusy) || errors.Is(err, verifier.ErrRetestInProgress) ||
		errors.Is(err, verifier.ErrNotEligible) {
		return true
	}
	var separate *executor.SeparateCaseErr
	if errors.As(err, &separate) {
		return true
	}
	return false
}

// retestPauseRefusal is the one judgement behind both retest gates. A retest
// is outbound execution, so a closed run window or a model-fault pause refuses
// it: the window is the project's authorised execution time, and under a model
// fault the retest would call the model that just failed. Every other pause is
// the operator's own explicit act and does not refuse. The start endpoint
// answers the refusal as 409; the run re-checks it after registering with the
// lifecycle (verifier.RetestGate).
func retestPauseRefusal(state projectState) (code, msg string) {
	switch state.Kind {
	case pauseKindRunWindow:
		return "retest_window_closed", "运行窗口已关闭：复测是对外执行，到启动时间后自动恢复再发起（下次开启 " + state.RunWindowNextStart + "）"
	case pauseKindProviderFault:
		return "retest_provider_fault", "模型故障暂停（" + state.ModelFaultClass + "）：修复模型配置或凭据后再发起复测"
	}
	return "", ""
}

// RetestGate is the verifier's second check: the same refusal, as an error.
func (s *Server) RetestGate() error {
	if _, msg := retestPauseRefusal(s.projectState()); msg != "" {
		return errors.New(msg)
	}
	return nil
}
