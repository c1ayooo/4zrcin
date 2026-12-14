package model

import "time"

const (
	ActionStarted         = "started"
	ActionCompleted       = "completed"
	ActionUnknown         = "unknown"
	CancelCauseActionWait = "action_wait"
	WaitReasonActions     = "actions_settled"
)

// ExternalAction is execution history, never a security verdict or a fact.
// Completed means a result was recorded; it does not mean the action succeeded.
type ExternalAction struct {
	ID         string `json:"id"`
	IntentID   string `json:"intent_id"`
	RunID      string `json:"run_id"`
	Generation int    `json:"generation"`
	Key        string `json:"idempotency_key"`
	Name       string `json:"name"`
	Reference  string `json:"reference,omitempty"`
	// EntityRef is the recorded entity identity this action acts on: the same
	// vocabulary the intent uses for interest_entity_refs and a fact uses for
	// entity_ref (for example "host:10.0.185.16"). It is written by the caller
	// when it registers the action, before the external operation runs; the
	// harness never derives it from the action's name or reference text.
	//
	// It is the only join key between an action and the facts that describe the
	// asset's state, so the board can answer "did anyone record what this action
	// changed". Empty means the caller did not record one: the association is
	// unknown, and the board must say so rather than guess an entity. It is not
	// an authorization scope and it never blocks the action.
	EntityRef     string    `json:"entity_ref,omitempty"`
	State         string    `json:"state"`
	Version       int       `json:"version"`
	Result        string    `json:"result,omitempty"`
	ResultRef     string    `json:"result_ref,omitempty"`
	ResolvedByRun string    `json:"resolved_by_run,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}
