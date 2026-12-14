package lifecycle

// 4z product file. The cancel scope of a run-window boundary (docs/4zcontrol.md):
// the runs that execute against the target stop, while report and review runs
// keep going — they call the model and read the ledger, they do not touch the
// target, and killing a half-written report at the boundary would only cost the
// operator a regeneration.

// CancelOutboundWithCause stops every intent run and every retest run, and
// records the structured cause on each so the owner settles with it. A retest
// is told apart from a report run by its run row: both register as purpose
// runs (internal/verifier/retest.go). The store is read outside the registry
// lock, so a store path that calls back into this service cannot deadlock.
func (s *Service) CancelOutboundWithCause(cause, reason string) int {
	s.mu.Lock()
	ids := make([]string, 0, len(s.cancels)+len(s.purposeRuns))
	for id := range s.cancels {
		ids = append(ids, id)
	}
	purposeIDs := make([]string, 0, len(s.purposeRuns))
	for id := range s.purposeRuns {
		purposeIDs = append(purposeIDs, id)
	}
	s.mu.Unlock()
	if s.o.Store != nil {
		for _, id := range purposeIDs {
			if run, ok := s.o.Store.GetRun(id); ok && run.Purpose == "retest" {
				ids = append(ids, id)
			}
		}
	}
	for _, id := range ids {
		_ = s.cancelWithCause(id, cause, reason)
	}
	return len(ids)
}
