package model

// 4z product file: the ledger row of a post-fix retest (4zreport/retest).
//
// 复测状态名沿用模块仓 4zreport/retest 的封闭枚举外部名。Retest 是外壳自有的
// 存储形状（带 json tag）：状态机运算在模块的值对象上（Start/Conclude），这里
// 只存取与互转。AssertionVersion 是发起时的断言版本——结论永远绑定它，即使
// 断言后来变了（那一刻改记 AssertionChanged）。它不是事实状态，不进漏洞处置。

import "time"

// RetestStatus 是复测状态名的类型别名（concludeRetest 的入参形状）。
type RetestStatus = string

const (
	RetestInProgress   = "in_progress"
	RetestReproduced   = "reproduced"
	RetestFixed        = "fixed"
	RetestInconclusive = "inconclusive"
)

// Retest 是修复后复测的台账记录。
type Retest struct {
	ID               string     `json:"id"`
	FactID           string     `json:"fact_id"`
	AssertionVersion uint64     `json:"assertion_version"`
	Status           string     `json:"status"`
	StartedAt        time.Time  `json:"started_at"`
	FinishedAt       *time.Time `json:"finished_at,omitempty"`
	RunID            string     `json:"run_id,omitempty"`
	Note             string     `json:"note,omitempty"`
	AssertionChanged bool       `json:"assertion_changed,omitempty"`
}
