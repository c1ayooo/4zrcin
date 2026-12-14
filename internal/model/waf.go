package model

// 4z product file. The control plane's own mark on an operator wait, and the
// cancel cause of the run it stopped (internal/api/wafwatch.go).

// OperatorWaitKindWAF marks the wait the WAF stop registered: a captured
// response confirmed a block, a challenge or a rate limit under the project's
// waf_policy, and the one intent behind it waits for the operator's 继续.
// Every other wait (an executor's human request, the console's own) carries no
// kind. The store accepts only empty or this value, and the executor's request
// entry strips both marks from the body, so a model cannot forge the badge.
const OperatorWaitKindWAF = "waf"

// CancelCauseWAF is the intent-scoped WAF stop: the control plane judged a
// captured response a confirmed WAF block/challenge/rate-limit and parked this
// one intent behind an operator wait. It is not a project pause — the pause
// gate stays off and other intents keep running — and the operator's 继续
// receipt is the only way back: the intent returns to pending and dispatches
// like any other. Only the WAF stop writes it, so counting the intent's runs
// with this cause is the number of times it was stopped here.
const CancelCauseWAF = "waf"
