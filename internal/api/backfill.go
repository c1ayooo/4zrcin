package api

// 4z product file. 按证据补写的发起入口。校验在同步半段给出明确错误：404 是
// id 不存在，409 是资格不符或复核/复测/补写互斥——每一种都是操作员能行动的
// 事实。补写是只读运行（不碰目标），不受运行窗口与项目暂停约束（与复核同一
// 语义，与复测不同）；正在删除的项目没有可落账的账本，发起被拒。编排、互斥
// 与落账在 internal/verifier。

import (
	"errors"
	"net/http"

	"github.com/c1ayooo/4zrcin/internal/verifier"
)

// startFactBackfill handles POST /api/facts/{id}/backfill.
func (s *Server) startFactBackfill(w http.ResponseWriter, r *http.Request) {
	if s.Verifier == nil {
		writeErr(w, http.StatusServiceUnavailable, "补写未启用")
		return
	}
	if s.deleting.Load() {
		writeErr(w, http.StatusConflict, "项目正在删除：不能发起补写")
		return
	}
	id := r.PathValue("id")
	err := s.Verifier.StartBackfill(s.Ctx, id, nil)
	switch {
	case err == nil:
		writeJSON(w, http.StatusAccepted, map[string]any{"queued": true, "fact_id": id})
	case errors.Is(err, verifier.ErrFactNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case backfillConflict(err):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		// 编排自己能扛的失败都扛了；走到这里的错误没有已知的操作员动作。
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

// backfillConflict 报告一个错误是不是补写入口该回 409 的那类：资格、互斥，
// 都是操作员能行动的拒绝，不是 5xx。发起后断言漂移的 ErrBackfillStale 发生
// 在后台落账时，202 已经答出——它不会出现在这里。
func backfillConflict(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, verifier.ErrBusy) || errors.Is(err, verifier.ErrBackfillNotEligible)
}
