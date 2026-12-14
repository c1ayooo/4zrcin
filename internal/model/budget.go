package model

// Per-intent-run budget causes. They use the same cancel vocabulary as every
// other control-plane stop, so the run row and the journal agree; neither is in
// CancelStopsIntent: a budget stop hands the direction back to the commander as
// pending, it does not decide to park it.
const (
	// CancelCauseKalmanStop is the optional numeric stop line: the run is both
	// unproductive and confident enough that another round is not worth its cost.
	CancelCauseKalmanStop = "run_kalman_stop"
	// CancelCauseRunTokenBudget is the cumulative token ceiling for one run.
	CancelCauseRunTokenBudget = "run_token_budget"
	// CancelCauseRunContextBudget is the live context-size ceiling for one run.
	CancelCauseRunContextBudget = "run_context_budget"
	// CancelCauseRunNoProgress stops a run that has burned the configured token
	// window without declaring a new fact. It hands the direction back to the
	// commander, like the budget causes.
	CancelCauseRunNoProgress = "run_no_progress"
)
