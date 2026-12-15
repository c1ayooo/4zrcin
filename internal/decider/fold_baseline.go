package decider

// 4z 工单 11 的自有实现：续轮折叠基线的生命周期。机制在 internal/board/fold.go
// （Shown/Fold）；内核文件 runner.go 只留一行调用与一个字段。

import "github.com/c1ayooo/4zrcin/internal/board"

// foldBaseline 返回指挥官的折叠比较基线，惰性初始化。只在 Run 的 goroutine 上
// 访问（runMu 串行），不需要锁。进程重启后是新值：基线为空，第一轮给完整 board，
// 是安全的方向。
func (r *Runner) foldBaseline() *board.Shown {
	if r.shown == nil {
		r.shown = &board.Shown{}
	}
	return r.shown
}

// settleFoldBaseline 在轮次结束处收口基线：这一轮正常结束（roundFinishedInput）
// 才提交本轮展示的行，否则丢弃——提示词可能根本没到模型手里，下一轮仍按上一个
// 确实看到的 board 比较。harness 压缩的 Reset 在它之后的分支里调用，把刚提交的
// 那份再清掉；计划内换会话的 Reset 在下一轮开头调用，那一轮的全文重新建立基线，
// 再下一轮就恢复折叠。暂存为空时 Commit 不动已提交基线（board.Shown 保证），
// 所以同一轮里 Reset 与它的先后顺序不敏感。
func (r *Runner) settleFoldBaseline(finished bool) {
	if finished {
		r.foldBaseline().Commit()
		return
	}
	r.foldBaseline().Rollback()
}
