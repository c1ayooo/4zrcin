package contract

import (
	"fmt"

	"github.com/c1ayooo/4zrcin/internal/model"
)

// WritingLimitsText 把展示槽位的长度上限渲染成给写模型的一句话事实。数字
// 来自 model 的一份定义（补写与声明两处的机器检查共用它），这里只负责把
// 数字说给模型——不写它就拿不到，措辞管不住长度才加的机器计数，所以句子
// 说的是事实（上限是多少、按什么数、机器会查），不是又一套写作建议。
func WritingLimitsText() string {
	return fmt.Sprintf(
		"展示槽位的长度上限按字符数计，机器检查只数字数：标题 %d、摘要 %d、`impact` %d、`harms`/`fixes` 每条 %d、`severity_note` %d、步骤标题 %d、步骤上下文 %d。",
		model.WritingLimitTitle, model.WritingLimitSummary, model.WritingLimitImpact,
		model.WritingLimitHarm, model.WritingLimitSeverityNote,
		model.WritingLimitStepTitle, model.WritingLimitStepContext)
}
