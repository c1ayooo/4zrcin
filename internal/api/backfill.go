package api

// 按证据补写的发起入口。校验在同步半段给出明确错误：404 是 id 不存在，409
// 是资格不符或复核/复测/补写互斥——每一种都是操作员能行动的事实。补写是
// 只读运行（不碰目标），不受运行窗口与模型故障暂停约束（与复核同一语义，
// 与复测不同）；编排、互斥与落账在 internal/verifier。

import (
	"errors"
	"net/http"

	"github.com/c1ayooo/4zrcin/internal/executor"
	"github.com/c1ayooo/4zrcin/internal/verifier"
)

// startFactBackfill handles POST /api/facts/{id}/backfill.
func (s *Server) startFactBackfill(w http.ResponseWriter, r *http.Request) {
	if s.Verifier == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "补写未启用"})
		return
	}
	if s.deleting.Load() {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "项目正在删除：不能发起补写"})
		return
	}
	id := r.PathValue("id")
	err := s.Verifier.StartBackfill(s.Ctx, id, nil)
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, map[string]any{"queued": true, "fact_id": id})
	case errors.Is(err, verifier.ErrFactNotFound):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
	case backfillConflict(err):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
	default:
		// 编排自己能扛的失败都扛了；走到这里的错误没有已知的操作员动作。
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
	}
}

// backfillConflict 报告一个错误是不是补写入口该回 409 的那类：资格、互斥、
// 跨节点不共享目录，都是操作员能行动的拒绝，不是 5xx。发起后断言漂移的
// ErrBackfillStale 发生在后台落账时，202 已经答出——它不会出现在这里。
func backfillConflict(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, verifier.ErrBusy) || errors.Is(err, verifier.ErrNotEligible) ||
		errors.Is(err, verifier.ErrBackfillNotEligible) {
		return true
	}
	var separate *executor.SeparateCaseErr
	if errors.As(err, &separate) {
		return true
	}
	return false
}
