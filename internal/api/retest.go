package api

// 4z product file. 复测的两个入口：发起（202 排队）与读取台账（历史与状态）。
// 校验在同步半段给出明确错误：404 是 id 不存在，409 是项目暂停、资格不符、
// 复核/复测互斥或台账里已有进行中的复测——每一种都是操作员能行动的事实，不是
// 泛化的「失败」。复测编排（互斥、运行、结论落账）在 internal/verifier/retest.go。

import (
	"errors"
	"net/http"

	"github.com/c1ayooo/4zrcin/internal/verifier"
)

// startFactRetest handles POST /api/facts/{id}/retest.
func (s *Server) startFactRetest(w http.ResponseWriter, r *http.Request) {
	if s.Verifier == nil {
		writeErr(w, http.StatusServiceUnavailable, "复测未启用")
		return
	}
	// 复测要调模型也要打目标：项目暂停期间不发起，与内核对其它对外动作同一条
	// 规则。运行一侧在登记处还有同一道判定（lifecycle 的 purpose 登记），这里
	// 只是让拒绝在发起时就可见，而不是 202 之后立刻按取消收口。
	if s.deleting.Load() || s.paused.Load() {
		writeErr(w, http.StatusConflict, retestPauseRefusal(s.projectState()))
		return
	}
	id := r.PathValue("id")
	err := s.Verifier.StartRetest(s.Ctx, id, nil)
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, map[string]any{"queued": true, "fact_id": id})
	case errors.Is(err, verifier.ErrFactNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case retestConflict(err):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		// 编排自己能扛的失败都扛了；走到这里的错误没有已知的操作员动作。
		writeErr(w, http.StatusInternalServerError, err.Error())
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

// retestPauseRefusal is the refusal sentence for a paused project. Outside the
// run window it names when the window reopens — the one fact the operator needs
// to decide between waiting and resuming by hand; every other pause keeps the
// generic sentence.
func retestPauseRefusal(state projectState) string {
	if state.Kind == pauseKindRunWindow && state.RunWindowNextStart != "" {
		return "运行窗口已关闭：复测是对外执行，到启动时间后自动恢复再发起（下次开启 " + state.RunWindowNextStart + "）"
	}
	return "项目已暂停或正在删除：不能发起复测"
}

// retestConflict 报告一个错误是不是复测入口该回 409 的那类：资格、互斥、
// 双发，都是操作员能行动的拒绝，不是 5xx。
func retestConflict(err error) bool {
	return errors.Is(err, verifier.ErrBusy) || errors.Is(err, verifier.ErrRetestInProgress) ||
		errors.Is(err, verifier.ErrNotEligible)
}
