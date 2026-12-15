package api

// 4z: 卡尔曼支线工单 04 的任务书接线。本意图历史行的「结束类别与产出」和派生
// 事实行的「前提可靠性标注」都在这里渲染；prompt.go（内核文件）只留一行调用。
// 文案只用账本既有的说法（事实、线索、观察、覆盖、更正），标注要短：只写会
// 改变判断的东西；观察时间本身已在事实行上，这里不重复年龄。

import (
	"fmt"
	"strings"

	"github.com/c1ayooo/4zrcin/internal/kalman"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// runOutcomeText renders one settled run's outcome category and output for the
// own-history index. A run without a settlement record keeps the history row
// bare: absence is never rendered as a zero-output claim. The category renders
// as its Chinese phrase (kalman.CategoryLabel, the one mapping) so the row
// reads as one sentence; the wire keeps the identifier.
func runOutcomeText(r model.Run) string {
	cat := kalman.Category(r)
	if cat == "" {
		return ""
	}
	return fmt.Sprintf("；结束类别 %s：事实 %d 条、线索 %d 条", kalman.CategoryLabel(cat), r.Settle.Facts, r.Settle.Notes)
}

// premiseReliabilityLine renders one mounted fact's reliability annotation as
// one short line. Only what changes the reader's judgement is written: how many
// consistent observations the cell holds (a single observation never reads as
// confirmed), whether the result is a negative conclusion, how often the
// assertion was corrected. Unattributable material yields no cell and nothing
// to say, so no line — a missing note is not a verdict.
func premiseReliabilityLine(note kalman.PremiseNote) string {
	var parts []string
	if note.Cell != "" {
		switch {
		case note.Observations <= 1:
			parts = append(parts, "覆盖格单次观察")
		case note.Consistent:
			parts = append(parts, fmt.Sprintf("覆盖格 %d 次观察一致", note.Observations))
		default:
			parts = append(parts, fmt.Sprintf("覆盖格 %d 次观察不一致", note.Observations))
		}
	}
	if note.Negative {
		parts = append(parts, "否定结论")
	}
	if note.Corrections > 0 {
		parts = append(parts, fmt.Sprintf("更正 %d 次", note.Corrections))
	}
	if len(parts) == 0 {
		return ""
	}
	return "前提可靠性：" + strings.Join(parts, " · ") + "\n"
}
