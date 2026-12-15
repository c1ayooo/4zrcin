package decider

// 4z: 卡尔曼支线工单 04——失败运行的产出概况并入注意力原因。原因本身在账本包
// 里拼（store.CommanderAttentionAt），而账本包不能引用产品包 kalman
// （kalman→coverage→store，引回 store 就成环），所以并接放在决策轮这一侧：
// r.attention() 拿到账本读出的原因后、它进入轮次输入（提示词的「本轮需要全局
// 判断的原因」小节与决策记录）之前，给失败意图的原因补上产出概况。已结束意图、
// 旧行与失败无产出的情形在 kalman.FailedRunOutput 里保持缺席，这里不拼句子。

import (
	"github.com/c1ayooo/4zrcin/internal/kalman"
	"github.com/c1ayooo/4zrcin/internal/store"
)

// withFailedRunOutput appends the failed attempt's output profile to the
// attention reasons of directions whose latest settled attempt failed with
// output. The reasons slice is a fresh read-side copy the caller got from the
// store, so mutating it in place touches no durable state. The read-time
// indexes (runs, coverage cells, premises) are built once for the whole batch:
// one commander round can carry several failed directions, and building the
// whole-ledger coverage per reason made the read cost grow with the row count.
func withFailedRunOutput(db store.DB, batch store.AttentionBatch) store.AttentionBatch {
	ix := kalman.OutputIndexForDB(db)
	for i := range batch.Reasons {
		r := &batch.Reasons[i]
		if r.Code != "unowned_result" || r.IntentID == "" {
			continue
		}
		out := ix.FailedRunOutput(r.IntentID)
		if out == nil {
			continue
		}
		r.Detail += "。" + out.Summary()
	}
	return batch
}
