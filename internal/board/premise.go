package board

// 4z: 产品自己的前提可靠性投影接线（标注与翻转清单的算法在 internal/kalman/premise.go）。
// 本文件只持有会话投影的剥除逻辑，让内核的 ForSession 保持一行调用。

import "github.com/c1ayooo/4zrcin/internal/kalman"

// sessionFrontier copies the frontier rows and strips the premise annotations
// and the attempt history for an executor's session view. It copies before
// stripping, so the console's view is never mutated: the annotations, the flip
// list and the attempt timeline are the commander's and operator's reading
// material, and a ranked or time-ordered shortlist would read as a work queue
// to an executor (the same boundary as the hot-fact supply list).
func sessionFrontier(frontier []FrontierItem) []FrontierItem {
	if len(frontier) == 0 {
		return frontier
	}
	out := append([]FrontierItem(nil), frontier...)
	for i := range out {
		out[i].Premise = nil
		out[i].Attempts = nil // 4z: 历史尝试同理只给指挥官与操作员（kalman/output.go）
	}
	return out
}

// PromptPremiseLimit bounds the premise annotations one frontier row carries in
// the commander round prompt (the hot-facts precedent: the console keeps the
// full NoteLimit rows, the prompt projection clips). 判断一条待派发方向「信它的
// 前提多少、要不要先复现」读的是单次/一致、否定结论、更正这几个信号，一个方向
// 挂载顺序里的前几条就够下这个判断；其余标注控制台看全量。前沿本身上限 20 行，
// 每行 4 条，最坏 80 条标注仍然有界，而 8 条/行的嵌套核验与复测会把已经是成本
// 大头的指挥官轮次再抬一截。截断只影响轮次输入：决策摘要只哈希计数与 id，
// 标注本来就不进。
const PromptPremiseLimit = 4

// promptFrontier copies the frontier rows and clips each row's premise
// annotations to PromptPremiseLimit, without mutating the console's view.
func promptFrontier(frontier []FrontierItem) []FrontierItem {
	if len(frontier) == 0 {
		return frontier
	}
	out := append([]FrontierItem(nil), frontier...)
	for i := range out {
		if len(out[i].Premise) > PromptPremiseLimit {
			out[i].Premise = append([]kalman.PremiseNote(nil), out[i].Premise[:PromptPremiseLimit]...)
		}
	}
	return out
}
