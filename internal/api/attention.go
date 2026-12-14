package api

import "net/http"

// The durable journal owns the demand, Wake only schedules a cheap check. Local
// task callbacks do not buy a commander round or reset its debounce window.
func (s *Server) wakeCommanderIfNeeded(reason string) {
	if s.Decider == nil || s.Store == nil {
		return
	}
	a := s.Store.CommanderAttention()
	if a.More || reason == "watchdog" {
		s.Decider.Wake(reason)
		return
	}
	for _, r := range a.Reasons {
		if r.Code != "context_unacknowledged" {
			s.Decider.Wake(reason)
			return
		}
	}
}

// wakeAfterOperatorWrite schedules the round that follows an operator's edit of
// a goal definition or a project document. It is deliberately not forced: the
// durable journal owns the demand (goal_changed / document_changed), so the
// round's own gates decide what the edit is worth. Closing or stamping the last
// open goal then settles the project without a model round, where a forced wake
// bought one on a finished engagement. A write made by the live commander round
// (a goal change citing operator_message_id) is that round's own action, not new
// input, so it stays with the ordinary event-driven rounds.
func (s *Server) wakeAfterOperatorWrite(r *http.Request, reason string) {
	if s.Decider == nil || harnessSession(r) {
		return
	}
	s.Decider.Wake(reason)
}
