package api

import "sync"

// In-process reservations for explicit preparation windows. A retry, continue
// or handoff builds its prompt and stops the old run before StartIntentRun
// commits the claim; between those points the direction must not look like free
// work to the scheduler, auto-resume or redispatch. The reservation is a
// process-memory claim, not ledger state: it dies with the process, and an
// interrupted handoff is settled by store.RecoverHandoffs at boot.
//
// Explicit run/retry/continue/handoff entries never read it: a caller that
// decided to run the direction may run it.

// intentReservations holds the intent ids currently being prepared, counted so
// two concurrent preparations of one direction keep it reserved until both
// release. The mutex guards the map only; the callers own their window.
type intentReservations struct {
	mu  sync.Mutex
	ids map[string]int
}

func (r *intentReservations) reserve(id string) func() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ids == nil {
		r.ids = map[string]int{}
	}
	r.ids[id]++
	return func() { r.release(id) }
}

func (r *intentReservations) release(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n := r.ids[id]; n <= 1 {
		delete(r.ids, id)
	} else {
		r.ids[id] = n - 1
	}
}

func (r *intentReservations) reserved(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ids[id] > 0
}

func (r *intentReservations) clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ids = map[string]int{}
}

// reserveIntent claims the preparation window for one direction and returns the
// release func. The caller must release on every path — the claim commit makes
// the reservation obsolete, and a rolled-back preparation must not leave the
// direction invisible to the scheduler.
func (s *Server) reserveIntent(id string) func() {
	return s.reserved.reserve(id)
}

// intentReserved reports whether some explicit preparation owns the direction.
func (s *Server) intentReserved(id string) bool {
	return s.reserved.reserved(id)
}

// clearIntentReservations drops every reservation: shutdown and project delete
// seal admission separately, so no preparation can outlive them.
func (s *Server) clearIntentReservations() {
	s.reserved.clear()
}
