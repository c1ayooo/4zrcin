package api

import (
	"testing"

	"github.com/c1ayooo/4zrcin/internal/kalman"
	"github.com/c1ayooo/4zrcin/internal/model"
)

// 接口层、卡尔曼与运行模型三面的「支持运行」判定与历史上限必须同一个出处
// （internal/model/run_purpose.go）。复现的真实失败：supportPurpose 与
// isSupportPurpose 逐字镜像、historyRunMax 与 AttemptLimit 各写一份（审查发现
// T1），一处改了语义其余两处各自漂移——支持运行该不该算意图的运行/尝试，接口
// 面与 board 面会给出不同答案。
func TestSupportPurposeSingleDefinition(t *testing.T) {
	for _, purpose := range []string{"report", "verifier", "retest", "backfill", "", "commander", "executor", "local"} {
		if supportPurpose(purpose) != model.IsSupportPurpose(purpose) {
			t.Fatalf("supportPurpose(%q) disagrees with model.IsSupportPurpose", purpose)
		}
	}
	if historyRunMax != model.HistoryRunMax {
		t.Fatalf("task book history bound %d != model.HistoryRunMax %d", historyRunMax, model.HistoryRunMax)
	}
	if kalman.AttemptLimit != model.HistoryRunMax {
		t.Fatalf("board attempt bound %d != model.HistoryRunMax %d", kalman.AttemptLimit, model.HistoryRunMax)
	}
}
