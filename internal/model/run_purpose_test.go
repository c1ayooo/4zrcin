package model

import "testing"

// 「支持运行」的四个目的串与判定收在运行模型里一个出处（run_purpose.go）。
// 复现的真实失败：接口层的 supportPurpose、任务书的 historyRunMax 与卡尔曼的
// AttemptLimit 原先各写一份同义的串与上限（审查发现 T1 的重复），任何一处改了
// 语义其余两处会各自漂移——报告/复核/复测/补写该不该算意图自己的运行，三面会
// 给出不同答案。边界：空串与指挥官/执行者会话的目的不是支持运行。
func TestSupportPurposeEnum(t *testing.T) {
	for _, purpose := range []string{"report", "verifier", "retest", "backfill"} {
		if !IsSupportPurpose(purpose) {
			t.Fatalf("IsSupportPurpose(%q) = false, want operator-side support work", purpose)
		}
	}
	for _, purpose := range []string{"", "commander", "executor", "local", "review"} {
		if IsSupportPurpose(purpose) {
			t.Fatalf("IsSupportPurpose(%q) = true, want the session's own runs", purpose)
		}
	}
}

// 历史尝试的上限是一个值：任务书的本意图历史与 board 的待派发行读同一个
// 「最新几次」的量。钉住数值本身，防止某一面把它悄悄调大。
func TestHistoryRunMaxValue(t *testing.T) {
	if HistoryRunMax != 6 {
		t.Fatalf("HistoryRunMax = %d, want 6", HistoryRunMax)
	}
}
