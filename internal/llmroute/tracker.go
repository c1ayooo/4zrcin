// Package llmroute is the account-chain selector: given the operator's route
// (settings.Route) and the failure history, it answers which key the runtime
// connection should use right now. Pure decision logic — no I/O, no engine
// calls; the switch manager owns pushing and confirming.
//
// One rule decides everything: a run that failed on a gateway error cools its
// key immediately. The engine already retried inside the run (up to 9 attempts
// with backoff for 429/5xx/network; auth and quota fail on the first attempt),
// so a failed run means the retries are exhausted — counting further would
// only delay the switch. Auth/quota/rate cool that one key; provider timeouts,
// network and 5xx cool every usable key of the connection (the endpoint is
// down, all keys of that vendor would fail the same way).
package llmroute

import (
	"sync"
	"time"

	"github.com/c1ayooo/4zrcin/internal/settings"
)

// Failure classes, mirroring the shell's gateway-error classifier. The class
// decides what cools: the key, or the connection.
type Failure int

const (
	FailureNone Failure = iota
	// FailureAuth: the provider rejected the credential (401/403, invalid key).
	FailureAuth
	// FailureQuota: the credential is valid but out of quota/balance.
	FailureQuota
	// FailureRate: throttled (429, rate limit, overloaded).
	FailureRate
	// FailureTimeout: the provider timed the request out. A timing-out vendor
	// endpoint fails on every key of the connection, so this cools the whole
	// connection — but unlike Rate it also exhausts into a project pause when
	// no key is selectable (cmd/zrcin/llm_route.go HandleFailure).
	FailureTimeout
	// FailureConnection: network / 5xx / anything transport-level. The key is
	// fine; the endpoint is not.
	FailureConnection
)

// FailureFromClass maps the gateway classifier's class name ("auth" / "quota"
// / "rate" / "timeout" / "transient", providerFailure.String) onto the failure
// kind. One table for the two hub-wiring sites that turn a class string into a
// Failure.
func FailureFromClass(class string) Failure {
	switch class {
	case "auth":
		return FailureAuth
	case "quota":
		return FailureQuota
	case "rate":
		return FailureRate
	case "timeout":
		return FailureTimeout
	}
	return FailureConnection
}

// KeyScoped reports whether this class is one key's problem (true) or the
// connection's (false).
func (f Failure) KeyScoped() bool {
	return f == FailureAuth || f == FailureQuota || f == FailureRate
}

// ladder is the cooldown step, indexed by the key's trip count: the 1st trip
// cools for a minute, the 2nd for five, everything after for half an hour. A
// spent account usually recovers on the provider's own daily/monthly reset,
// so probing it again sooner is waste.
var ladder = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute}

// keyState is one key's cooldown bookkeeping.
type keyState struct {
	trips       int       // total cooldowns; indexes the ladder
	openUntil   time.Time // zero / past = usable
	lastErr     string
	lastAt      time.Time
	connectionF bool // last trip came from a connection-scoped failure
}

// Tracker holds the cooldown state of every key of the current route. All
// state is in memory and dies with the process by design: the route file keeps
// the declared chain, so after a restart the first failure re-cools a bad key.
type Tracker struct {
	mu     sync.Mutex
	now    func() time.Time
	states map[string]*keyState
}

// NewTracker builds an empty tracker. now is injectable for tests.
func NewTracker(now func() time.Time) *Tracker {
	if now == nil {
		now = time.Now
	}
	return &Tracker{now: now, states: map[string]*keyState{}}
}

// Select returns the key id to use: the pinned key (if usable and not
// cooling) first, else the first usable chain key that is not cooling.
// ok=false means every usable key is cooling.
func (t *Tracker) Select(r settings.Route) (string, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	usable := r.UsableKeyIDs()
	if len(usable) == 0 {
		return "", false
	}
	open := func(id string) bool {
		st := t.states[id]
		return st != nil && t.now().Before(st.openUntil)
	}
	if r.Pinned != "" && !open(r.Pinned) {
		for _, id := range usable {
			if id == r.Pinned {
				return r.Pinned, true
			}
		}
	}
	for _, id := range usable {
		if !open(id) {
			return id, true
		}
	}
	return "", false
}

// Open reports whether the key is inside its cooldown window.
func (t *Tracker) Open(keyID string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	st := t.states[keyID]
	return st != nil && t.now().Before(st.openUntil)
}

// RecordFailure attributes one failed run. Key-scoped classes cool that key;
// connection-scoped cool every usable key of the connection. The attributed
// key's own trip count steps the ladder; the connection peers get the same
// window without a trip of their own (they never got tried — their own first
// failure will step their ladder).
func (t *Tracker) RecordFailure(r settings.Route, keyID string, f Failure, errMsg string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	st := t.states[keyID]
	if st == nil {
		st = &keyState{}
		t.states[keyID] = st
	}
	st.trips++
	st.lastErr = errMsg
	st.lastAt = now
	st.openUntil = now.Add(coolFor(st.trips))
	if f.KeyScoped() {
		return
	}
	// Connection-scoped: cool the whole vendor.
	k, ok := r.Key(keyID)
	if !ok {
		return
	}
	for _, id := range r.UsableKeyIDs() {
		peer, ok := r.Key(id)
		if !ok || peer.ConnectionID != k.ConnectionID || id == keyID {
			continue
		}
		pst := t.states[id]
		if pst == nil {
			pst = &keyState{}
			t.states[id] = pst
		}
		pst.lastErr = errMsg
		pst.lastAt = now
		if now.Before(pst.openUntil) && pst.openUntil.After(now.Add(coolFor(1))) {
			continue // already cooling longer than this window
		}
		pst.openUntil = now.Add(coolFor(1))
		pst.connectionF = true
	}
}

// RecordSuccess clears a key's state: a run completed on it, so it is good
// again (the provider's own reset happened, or the earlier failure was noise
// from a peer on the same endpoint).
func (t *Tracker) RecordSuccess(keyID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.states, keyID)
}

// Reset clears cooldowns: one key (keyID != ""), one connection
// (connectionID != ""), or everything. It is the operator's "recover now".
func (t *Tracker) Reset(r settings.Route, keyID, connectionID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case keyID != "":
		delete(t.states, keyID)
	case connectionID != "":
		for _, id := range r.UsableKeyIDs() {
			if k, ok := r.Key(id); ok && k.ConnectionID == connectionID {
				delete(t.states, id)
			}
		}
	default:
		t.states = map[string]*keyState{}
	}
}

// KeyState is the API view of one key's bookkeeping.
type KeyState struct {
	Trips         int       `json:"trips"`
	CooldownUntil time.Time `json:"cooldown_until,omitempty"`
	LastError     string    `json:"last_error,omitempty"`
	LastAt        time.Time `json:"last_at,omitempty"`
}

// Snapshot copies the state of every tracked key.
func (t *Tracker) Snapshot() map[string]KeyState {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make(map[string]KeyState, len(t.states))
	for id, st := range t.states {
		out[id] = KeyState{
			Trips:         st.trips,
			CooldownUntil: st.openUntil,
			LastError:     st.lastErr,
			LastAt:        st.lastAt,
		}
	}
	return out
}

// coolFor is the window for the trips-th trip (1-based); the last rung repeats.
func coolFor(trips int) time.Duration {
	if trips-1 < len(ladder) {
		return ladder[trips-1]
	}
	return ladder[len(ladder)-1]
}
