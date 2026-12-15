package board

// 4z: 产品自己的决策轮序列接线（序列的追加与求和在 internal/store/rounds.go）。
// 本文件只持有从 Memory 取序列的拷贝逻辑，让内核的 BuildFromDB 保持一行调用，
// 做法 sessionFrontier 同。

import (
	"github.com/c1ayooo/4zrcin/internal/store"
)

// roundSeries copies the decision-round series off the ledger memory. A ledger
// that has counted no round carries no series: nil, not an empty list — and
// the copy is defensive, so the console's view and the frozen clone never
// share a slice.
func roundSeries(mem *store.Memory) []store.RoundCell {
	if mem == nil || len(mem.RoundSeries) == 0 {
		return nil
	}
	return append([]store.RoundCell(nil), mem.RoundSeries...)
}
