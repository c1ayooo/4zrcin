package model

// 4z: 「支持运行」的判定与「本意图历史」的上限收在运行模型这一个出处。接口层
// （internal/api 的 supportPurpose）、执行者任务书（historyRunMax）与卡尔曼的
// 历史尝试（kalman.AttemptLimit）原先各写一份同义的串与上限，会各自漂移；
// 三面各留一行调用。

// IsSupportPurpose reports whether a run is operator-side support work: report
// writing, verification, retest and backfill. Commander and executor sessions
// only do the test itself, so these runs are invisible on their API surface and
// never read as a direction's own attempt or history.
func IsSupportPurpose(purpose string) bool {
	return purpose == "report" || purpose == "verifier" || purpose == "retest" || purpose == "backfill"
}

// HistoryRunMax bounds the attempt history one direction carries in a read.
// The task book's own-history index and the board's attempt rows keep the same
// newest-few glance: the newest few are what a reader actually checks against,
// and the rest stays readable by run id.
const HistoryRunMax = 6
