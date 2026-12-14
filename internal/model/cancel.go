package model

// CancelStopsIntent answers "does this cancel cause mean somebody decided to
// stop this direction?" Those runs settle as parked. model_stall is
// deliberately absent: it is a liveness stop, not a decision, and settles to
// pending with watchdog as the stop actor. Settlement and crash recovery share
// this rule.
func CancelStopsIntent(cause string) bool {
	switch cause {
	case CancelCauseOperator, CancelCausePark, CancelCauseWorkerKill:
		return true
	default:
		return false
	}
}
