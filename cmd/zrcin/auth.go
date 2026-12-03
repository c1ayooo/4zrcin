package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/c1ayooo/4zrcin/internal/account"
	"github.com/c1ayooo/4zrcin/internal/api"
	"github.com/c1ayooo/4zrcin/internal/collab"
)

// Console authentication: one operator account (username + bcrypt password),
// one JWT session (bearer or signed cookie), a one-time setup page and a
// small login page. It exists because a control plane that can dispatch
// offensive work must not be reachable by anyone who finds the port; it is
// deliberately the smallest thing that is actually a gate (one users table,
// no password reset, no sessions store — the JWT is self-contained and
// expires). The account is created exactly once, through /setup while the
// store is empty; after that the setup page and the register endpoint close
// for good.
//
// Harness sessions (commander and executors) authenticate with their own
// one-run credential, not the operator's session: the same control plane, but
// only the battlefield surface exists for them — everything else (settings,
// projects, reports, review triggers, worker controls, imports, bundles, …)
// is absent (D109). The operator's credentials never enter the host
// environment those sessions run in, and neither does any other bearer: every
// session on a host shares that environment, so a credential placed there
// belongs to all of them.
type consoleAuth struct {
	// accounts is the operator account store; the login form and the
	// register/login endpoints verify against it. Non-nil outside of tests.
	accounts *account.Store
	// instanceSecret is the instance signing secret (<data>/jwt.key). The
	// console signing key derives from it and the epoch; the Hub access token
	// derives from it separately and must stay stable across revocations.
	instanceSecret []byte
	// epoch persists the console signing epoch. A password change bumps it,
	// which invalidates every console token minted under an older epoch.
	epoch *account.ConsoleEpoch
	// signer mints and verifies the session JWTs. Request goroutines read it on
	// every call while a password change may replace it, so the pointer is
	// atomic: the request path stays lock-free.
	signer atomic.Pointer[account.Signer]
	// rotateMu serializes epoch bumps with signer installs. Two concurrent
	// password changes must not leave the in-memory signer on an older epoch
	// than the file.
	rotateMu sync.Mutex
	// sessions resolves a harness session's per-run credential (the commander's
	// per-session identity; executors reach this gate when they read the shared
	// battlefield). Nil disables the session credential, as in the login-form
	// tests.
	sessions sessionResolver
	// limiter counts wrong guesses at the login form. It is deliberately a
	// separate bucket from bearer: a stale credential retried by a harness
	// session must not lock the human out of /login (both come from 127.0.0.1).
	limiter *loginLimiter
	// bearer counts failed bearer attempts. It bounds a retry loop without
	// spending the form's budget.
	bearer *loginLimiter
	// read resolves a review run's read-only credential. Nil when the resolver
	// has no read-only side (login-form tests), which only means no such
	// credential is accepted.
	read readOnlyResolver
}

// sessionResolver is the collab registry's read side. The gate only needs to
// map a bearer to the identity it was issued for; the project binding is
// enforced from Identity.ProjectID.
type sessionResolver interface {
	Resolve(string) (collab.Identity, bool)
}

// readOnlyResolver is the registry's read-only side. It is a separate interface
// so the two credential kinds cannot be confused: a bearer resolves to either an
// Identity (a session) or a ReadOnlyCredential (a support run), never to both.
type readOnlyResolver interface {
	ResolveReadOnly(string) (collab.ReadOnlyCredential, bool)
}

// consoleRole is what an authenticated credential may reach.
type consoleRole int

const (
	// roleOperator is the human console: everything, including reports/reviews.
	roleOperator consoleRole = iota
	// roleAgent is a harness session (commander or executor): the battlefield
	// surface only, so it focuses on the engagement instead of the operator's
	// controls.
	roleAgent
	// roleVerifier is a review run's read-only credential: the fact it must
	// re-prove, the evidence that fact cites, and the run events that say what
	// happened. It is deliberately not roleAgent — a reviewer that could speak as
	// a participant or browse the whole battlefield would become a second
	// direction instead of an independent second pair of eyes, and independence
	// here is "recompute from the originals", not "see everything".
	roleVerifier
)

const (
	consoleCookie = "zrcin_session"
	consoleTTL    = 12 * time.Hour

	// loginMaxFailures failures per IP inside loginWindow park that IP for the
	// rest of the window. A strong password cannot be guessed; this exists so
	// the try loop is not free: it costs CPU, fills the log, and turns a typo
	// into an oracle.
	loginMaxFailures = 8
	loginWindow      = 10 * time.Minute
)

// loginLimiter is the in-memory failure window for one console. A restart clears
// it, which is fine: the password remains the gate, this only bounds the attempts.
type loginLimiter struct {
	mu     sync.Mutex
	window time.Duration
	max    int
	fails  map[string][]time.Time
}

func newLoginLimiter(max int, window time.Duration) *loginLimiter {
	if max <= 0 {
		max = loginMaxFailures
	}
	if window <= 0 {
		window = loginWindow
	}
	return &loginLimiter{window: window, max: max, fails: make(map[string][]time.Time)}
}

// retryAfter reports how long the IP must wait. Zero means "not blocked". It
// also prunes the failures that have aged out, so no cleanup goroutine is needed.
func (l *loginLimiter) retryAfter(ip string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := now.Add(-l.window)
	kept := l.fails[ip][:0]
	for _, at := range l.fails[ip] {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	if len(kept) == 0 {
		delete(l.fails, ip)
		return 0
	}
	l.fails[ip] = kept
	if len(kept) < l.max {
		return 0
	}
	return kept[0].Add(l.window).Sub(now)
}

func (l *loginLimiter) fail(ip string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fails[ip] = append(l.fails[ip], now)
}

func (l *loginLimiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, ip)
}

// clientIP is the peer address. X-Forwarded-For is deliberately not trusted:
// behind a reverse proxy it would let any client pick its own bucket, and an
// operator who does run a proxy can still rate-limit there.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// throttled writes the 429 shared by the login form and the API gate. The
// Retry-After header keeps scripts honest without a second round trip.
func (a *consoleAuth) throttled(w http.ResponseWriter, retry time.Duration, wantsJSON bool) {
	seconds := int(retry.Seconds() + 0.5)
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	if wantsJSON {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"尝试过多，请稍后再试"}`))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusTooManyRequests)
	_, _ = w.Write([]byte(renderLogin("", `<div class="err">尝试过多，请稍后再试</div>`)))
}

// newConsoleAuth builds the gate. accounts may be nil only in tests that
// never reach the login/register endpoints; instanceSecret must be the
// instance signing secret (>= 32 bytes) and epoch its persisted signing epoch.
func newConsoleAuth(accounts *account.Store, instanceSecret []byte, epoch *account.ConsoleEpoch, sessions sessionResolver) *consoleAuth {
	if epoch == nil {
		log.Fatal("控制台会话纪元未初始化：拒绝以无法吊销会话的方式启动")
	}
	signer, err := account.NewSigner(account.ConsoleSigningKey(instanceSecret, epoch.Value()), consoleTTL)
	if err != nil {
		log.Fatalf("控制台 JWT 签发器：%v", err)
	}
	a := &consoleAuth{
		accounts:       accounts,
		instanceSecret: instanceSecret,
		epoch:          epoch,
		sessions:       sessions,
		limiter:        newLoginLimiter(loginMaxFailures, loginWindow),
		bearer:         newLoginLimiter(loginMaxFailures, loginWindow),
	}
	a.signer.Store(signer)
	if rd, ok := sessions.(readOnlyResolver); ok {
		a.read = rd
	}
	return a
}

// currentSigner is the request path's read side. The atomic load pairs with
// rotateSessionSigner's swap: a request either verifies under the old epoch or
// the new one, never under a half-installed key.
func (a *consoleAuth) currentSigner() *account.Signer {
	return a.signer.Load()
}

// rotateSessionSigner bumps the console signing epoch and installs the signer
// derived from it. Bump-then-swap runs under rotateMu so concurrent password
// changes cannot interleave; readers never take that lock.
func (a *consoleAuth) rotateSessionSigner() error {
	a.rotateMu.Lock()
	defer a.rotateMu.Unlock()
	epoch, err := a.epoch.Bump()
	if err != nil {
		return err
	}
	signer, err := account.NewSigner(account.ConsoleSigningKey(a.instanceSecret, epoch), consoleTTL)
	if err != nil {
		return err
	}
	a.signer.Store(signer)
	return nil
}

// issue signs a session for u and sets it as the console cookie. No Secure
// attribute on purpose: the console is routinely reached over plain http on
// loopback, where Secure would drop the cookie entirely.
func (a *consoleAuth) issue(w http.ResponseWriter, u *account.User) (string, time.Time) {
	value, expires, err := a.currentSigner().Sign(u)
	if err != nil {
		log.Printf("会话签发失败：%v", err)
		return "", time.Time{}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     consoleCookie,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(time.Until(expires).Seconds()),
	})
	return value, expires
}

// sessionScope is a harness credential's reach on the project mux: the project
// it is bound to, whether it is the commander's, and the resolved identity. Both
// roles may read the battlefield there (that visibility is the point of the
// fact-intent graph); only the commander writes on this surface — an executor
// acts through /agent/ with the same identity, where every handler can scope by
// intent.
//
// The identity is not decoration: the project mux registers the same handlers as
// the participant mux, and several of them narrow their read when an identity is
// present (another direction's run output/context, a browser binding without a
// lease, the live session of someone else's browser). Attaching it here is what
// keeps that narrowing true on both bases instead of only on /agent/.
type sessionScope struct {
	project   string
	commander bool
	identity  collab.Identity
}

// authorize checks the credential without touching any server state. The
// operator's credential is a session JWT (bearer or cookie) minted at login;
// a harness session's own per-run bearer is resolved through the collab
// registry and reaches the battlefield surface only (D109). The bearer form
// exists so scripts and curl do not have to log in through the HTML form.
func (a *consoleAuth) authorize(r *http.Request) (consoleRole, sessionScope, bool) {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		got := strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
		if _, err := a.currentSigner().Parse(got); err == nil {
			return roleOperator, sessionScope{}, true
		}
		if a.sessions != nil {
			if ident, ok := a.sessions.Resolve(got); ok {
				return roleAgent, sessionScope{
					project:   ident.ProjectID,
					commander: ident.ParticipantID == collab.CommanderID,
					identity:  ident,
				}, true
			}
		}
		if a.read != nil {
			if cred, ok := a.read.ResolveReadOnly(got); ok {
				return roleVerifier, sessionScope{project: cred.ProjectID}, true
			}
		}
	}
	// Only the operator's browser gets a cookie; harness sessions talk to the
	// API with their bearer token and cannot mint one.
	if c, err := r.Cookie(consoleCookie); err == nil {
		if _, err := a.currentSigner().Parse(c.Value); err == nil {
			return roleOperator, sessionScope{}, true
		}
	}
	return roleOperator, sessionScope{}, false
}

// pathProject is the project a /p/<id>/... path names, or "" for the
// instance-level routes. The gate uses it to bind a session credential to its
// own project: a commander's per-session token is one session's credential, not an
// instance-wide key, and a token for project A must not address project B.
func pathProject(path string) string {
	rest, ok := strings.CutPrefix(path, "/p/")
	if !ok {
		return ""
	}
	id, _, ok := strings.Cut(rest, "/")
	if !ok || id == "" {
		return ""
	}
	return id
}

// isCommanderInboxPath covers the operator request inbox and saved messages.
func isCommanderInboxPath(path string) bool {
	i := strings.Index(path, "/api/")
	if i < 0 {
		return false
	}
	seg, _, _ := strings.Cut(path[i+len("/api/"):], "/")
	return seg == "operator-requests" || seg == "instructions"
}

// isStatePath reports whether path addresses the commander note. The note sits
// on the project mux (one base, one token) but is not battlefield data: the gate
// serves it only to the commander identity.
func isStatePath(path string) bool {
	return strings.HasPrefix(path, "/p/") && strings.HasSuffix(path, "/api/state")
}

// isCommanderDeadlinePath reports whether path addresses the commander's own
// deadline. Like the note it is the commander's planning state rather than
// battlefield data: the gate serves it only to the commander identity.
func isCommanderDeadlinePath(path string) bool {
	return strings.HasPrefix(path, "/p/") && strings.HasSuffix(path, "/api/commander/deadline")
}

// hostEnv is the environment the local harness host starts with: the model's
// own variables, the Python UTF-8 defaults, and the path to the session shell
// init. No credential is placed here: every session on a host inherits this
// environment, so a token in it belongs to the executors too. The init script
// exports a per-session token/base from the caller's own case at shell start;
// the operator token is dropped from the child env as well (D109).
func hostEnv(modelEnv []string, sessionEnv string) []string {
	out := append([]string{}, modelEnv...)
	// The harness's benchmark contract is the harness's own benchmark role, not a
	// 4zrcin role: its identity, Authorization Context and Key Principles sections
	// describe a job this platform never dispatches, and the OKF reporting
	// interface duplicates the ledger's own finding path. 4zrcin must always keep
	// it out, while the rest of the exclusion list is a deployment setting:
	// inherited and operator-provided names are merged with the 4zrcin-owned
	// entry, never replaced by it.
	out = withExcludedTools(out, os.Getenv("CYBER_EXCLUDE_TOOLS"))
	if path := strings.TrimSpace(sessionEnv); path != "" {
		// Git Bash on Windows accepts forward slashes; a backslash path would be
		// read as escapes.
		path = filepath.ToSlash(path)
		out = append(out, "BASH_ENV="+path, "ENV="+path)
	}
	// Windows toolchains default to the ANSI code page (cp936 on the hosts this
	// console runs on): a Python remediation script that opens a UTF-8 JSON file
	// without an explicit encoding decodes as GBK and dies on the first Chinese
	// byte. Python's UTF-8 mode is the supported switch, and every harness
	// session inherits it, so a run does not rediscover this per command. An
	// explicit value from the operator's model env wins.
	out = withDefaultEnv(out, "PYTHONUTF8", "1")
	out = withDefaultEnv(out, "PYTHONIOENCODING", "utf-8")
	return out
}

// withExcludedTools writes one CYBER_EXCLUDE_TOOLS definition: inherited process
// value, caller-provided entries, then the 4zrcin-owned benchmark name, deduped
// case-insensitively. The benchmark contract is mandatory here; other names are
// the deployment's choice. Replacing the list wholesale silently dropped a
// deployment's extra exclusions, and an inherited list was overridden too.
func withExcludedTools(env []string, inherited string) []string {
	seen := map[string]bool{}
	var names []string
	add := func(raw string) {
		for _, part := range strings.Split(raw, ",") {
			name := strings.TrimSpace(part)
			key := strings.ToLower(name)
			if name == "" || seen[key] {
				continue
			}
			seen[key] = true
			names = append(names, name)
		}
	}
	add(inherited)
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(strings.TrimSpace(k), "CYBER_EXCLUDE_TOOLS") {
			add(v)
		}
	}
	add("benchmark")
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.EqualFold(strings.TrimSpace(k), "CYBER_EXCLUDE_TOOLS") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "CYBER_EXCLUDE_TOOLS="+strings.Join(names, ","))
}

// withDefaultEnv appends key=value unless the caller already set that key.
func withDefaultEnv(env []string, key, value string) []string {
	prefix := key + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			return env
		}
	}
	return append(env, prefix+value)
}

// Remote scans reconnect after a control-plane restart. Derive a separate Hub
// credential without persisting another shell secret in the shared data tree.
func hubAccessToken(consoleToken, dataDir string) string {
	mac := hmac.New(sha256.New, []byte(consoleToken))
	_, _ = mac.Write([]byte("zrcin/harness-hub/v1\x00" + filepath.Clean(dataDir)))
	return hex.EncodeToString(mac.Sum(nil))
}

// sessionWriteRoutes is the complete set of non-GET routes a harness session may
// reach on the project base, keyed by method and a normalized path ("*" is one
// path segment). It is an allowlist on purpose: a write handler added later stays
// 404 for sessions until someone lists it here, instead of becoming reachable
// because it was missing from an older denial list. Executor writes are absent by
// design — they go through /agent/, where each handler scopes them to the
// caller's own intent. The API handlers still re-check provenance where the
// route permits a commander to act for the operator (goals), so this is a
// visibility boundary, not the only check.
var sessionWriteRoutes = map[string]bool{
	"POST /api/instructions/*/ack": true, // acknowledge an instruction
	"POST /api/intents":            true, // open a direction
	"PATCH /api/intents/*":         true, // edit an undispatched direction's plan text
	"POST /api/intents/*/run":      true,
	"POST /api/intents/*/handoff":  true,
	"POST /api/intents/*/steer":    true,
	"POST /api/intents/*/say":      true,
	"POST /api/intents/*/park":     true,
	"POST /api/intents/*/cancel":   true,
	"POST /api/intents/*/retry":    true,
	"POST /api/intents/*/reopen":   true, // bring a parked direction back once its blocker is gone
	"POST /api/intents/*/settle":   true, // declare a stopped/failed direction done, on cited evidence
	"POST /api/intents/*/continue": true,
	"POST /api/intents/*/operator": true, // ask the operator for help; /complete stays operator-only
	"PUT /api/intents/*/context":   true, // adjust a direction's references
	"POST /api/context/ack":        true, // context-pressure receipt
	"POST /api/retrieval/index":    true,
	"POST /api/goals":              true, // only with an operator message (handler re-checks)
	"POST /api/goals/*/update":     true, // provenance re-checked by the handler
	"POST /api/goals/*/close":      true,
	"POST /api/goals/*/complete":   true,
	"POST /api/goals/*/reopen":     true,
	"POST /api/playbooks/nominate": true,
	"POST /api/messages":           true, // say / send to the operator or a peer
	"PUT /api/state":               true, // the commander's note
	"POST /api/project/standby":    true, // the commander's own stop request
	"POST /api/operator-requests":  true, // register a request; it is not a grant
	"PUT /api/operator-requests/*": true,
	// The commander's own time box. The handler requires a live commander round,
	// so the write is attributed to the round that asked for it.
	"PUT /api/commander/deadline":    true,
	"DELETE /api/commander/deadline": true,
}

func sessionWriteAllowed(method, path string) bool {
	return sessionWriteRoutes[method+" "+normalizeSessionPath(path)]
}

// goalWriteCarriesRunIdentity reports whether a write must reach its handler
// with the commander's run identity attached. Two families need it: goal
// definitions (update/close re-check operator provenance against the live
// round) and stamp writes (complete records MetByRun; reopen decides whether the
// session may withdraw the stamp at all). Without the identity the handlers see
// only "a session" and cannot tell the commander's judgement from the operator's.
func goalWriteCarriesRunIdentity(method, path string) bool {
	if method == http.MethodGet {
		return false
	}
	if strings.HasSuffix(path, "/api/goals") {
		return true
	}
	if !strings.Contains(path, "/api/goals/") {
		return false
	}
	return strings.HasSuffix(path, "/update") || strings.HasSuffix(path, "/close") ||
		strings.HasSuffix(path, "/complete") || strings.HasSuffix(path, "/reopen")
}

// normalizeSessionPath replaces the identifying segment of the write routes above
// with "*" so one entry covers every id. Other paths are returned unchanged: they
// cannot match an allowlist entry anyway.
func normalizeSessionPath(path string) string {
	i := strings.Index(path, "/api/")
	if i < 0 {
		return path
	}
	segs := strings.Split(strings.Trim(path[i:], "/"), "/") // api, ...
	if len(segs) < 2 {
		return path
	}
	switch segs[1] {
	case "instructions":
		if len(segs) == 4 && segs[3] == "ack" {
			segs[2] = "*"
		}
	case "intents":
		// A 3-segment path is the direction itself (PATCH text); a 4-segment
		// path is one of its actions. Both hide the id behind the same "*".
		if len(segs) == 3 || len(segs) == 4 {
			segs[2] = "*"
		}
	case "goals":
		if len(segs) == 4 {
			segs[2] = "*"
		}
	case "messages":
		if len(segs) == 4 && segs[3] == "retract" {
			segs[2] = "*"
		}
	case "operator-requests":
		if len(segs) == 3 {
			segs[2] = "*"
		}
	}
	return "/" + strings.Join(segs, "/")
}

// agentRouteHidden reports whether a route is absent from the agent's API view.
// A harness session (commander or executor) sees only the battlefield: board,
// intents, facts, evidence, goals, playbooks, runs, messages, participants,
// retrieval/context, the knowledge base and the model tiers it may pick.
// Everything else — settings, projects, reports, review triggers, worker controls, imports,
// bundles, fleet/version, the decider/project switches — is operator-only and
// returns 404, so the agent neither sees it nor learns it exists (D109).
//
// The commander note is a deliberate exception: /api/state is hidden here by
// default, and the gate serves it only to the commander's per-session identity
// (wrap → isStatePath). An executor gets the same 404 it would for a missing
// route, so the note is not part of its read surface.
//
// 404, not 403: a refusal would confirm that a hidden surface exists, which is
// exactly the learning the boundary prevents (D102). This is a surface boundary
// for a trusted internal session, not a sandbox (D78).
//
// Scope: this answers "which segments of the project face (/p/<id>/api/...) stay
// visible to an agent identity" — a negative list, hidden by default. It is not
// the participant route table: what exists under /agent/<p>/api is
// internal/api/agent.go registerAgent, and how that face is mounted and
// authenticated is cmd/zrcin/hub.go serveAgent. The two sets differ on purpose:
// The project board is only on this surface.
func agentRouteHidden(path string) bool {
	// World publication/export is instance content management. Project sessions
	// nominate through their own authenticated API, not the operator's routes.
	if strings.HasPrefix(path, "/api/kb/") {
		return true
	}
	i := strings.Index(path, "/api/")
	if i < 0 {
		return false
	}
	rest := path[i+len("/api/"):]
	// Manual world-knowledge nomination and experience archiving are operator curation.
	if parts := strings.Split(rest, "/"); len(parts) == 3 && parts[0] == "playbooks" && (parts[2] == "kb-candidate" || parts[2] == "archive") {
		return true
	}
	if strings.HasSuffix(rest, "/operator/complete") {
		return true
	}
	// The commander's own global stop request is the one project switch a harness
	// session may reach: a round that judges continuing is wrong must be able to
	// stop the campaign, not just park a direction and wait to be woken for it.
	// It is a pause the operator alone can undo (/api/project/pause, resume and
	// append-goal stay hidden). This gate only admits the path: the handler still
	// requires a commander attribution (X-Zrcin-Actor / participant identity) and a
	// live commander round, and that is a declarative boundary for a trusted
	// internal session, not a sandbox (D78).
	if rest == "project/standby" {
		return false
	}
	seg := rest
	if strings.HasPrefix(rest, "traffic/") {
		return rest != "traffic/flows" && rest != "traffic/flow"
	}
	if j := strings.IndexByte(rest, '/'); j >= 0 {
		seg = rest[:j]
	}
	switch seg {
	case "instructions":
		return false // Read and ACK are available; operator writes are gated by method below.
	case "changes", "context", "experience", "focus", "resources", "communication":
		return false
	case "graph":
		return rest != "graph" // Full-project export remains an operator action.
	case "retrieval":
		return rest != "retrieval/status" && rest != "retrieval/index"
	case "shells":
		// The webshell ledger is a session-face capability (docs/webshell.md): a session
		// reads shells, takes one shell's connection material and reports what it
		// observed under /agent/. The operator's face carries registration and
		// the node-run operations, which a session never writes.
		return false
	case "board", "intents", "facts", "evidence", "goals", "playbooks",
		"runs", "messages", "participants", "kb", "access", "artifacts", "operator-requests", "actions":
		// state is absent by default: it is the commander's private memory, and
		// the gate serves it only to the commander identity (wrap → isStatePath).
		// An executor sees the same 404 it would for a missing route.
		// A fact carries its review history inside the fact body (readable), but
		// starting a review is an operator click: hide only the trigger routes.
		if seg != "facts" {
			return false
		}
		if rest == "facts/verify-pending" {
			return true
		}
		parts := strings.Split(rest, "/")
		return len(parts) == 3 && (parts[2] == "verify" || parts[2] == "review")
	default:
		return true
	}
}

// verifierReadAllowed is the complete read surface of a review run: the fact it
// must re-prove, the evidence that fact cites, and the events of a run. An
// allowlist for the same reason sessionWriteRoutes is one — a route added later
// stays absent from this role until someone names it here on purpose, while a
// denial list would let every new read route through.
//
// Deliberately absent, each for a stated reason:
//   - /api/reviews: another reviewer's verdict. Seeing it turns independent
//     recomputation into agreement, which is the one thing this role exists to
//     prevent.
//   - /api/board, /api/intents, /api/goals: the direction's situation, i.e. what
//     the party under review believes. A reviewer that reads it starts looking
//     for new evidence instead of re-proving the claim it was handed.
//   - /api/messages, /agent/: speaking, in any direction.
//   - every non-GET: a review is a verdict, and the verdict is written to
//     review.json in its own work dir, not to the ledger.
func verifierReadAllowed(method, path string) bool {
	if method != http.MethodGet {
		return false
	}
	// Only the project base. Instance routes are the operator's, and requiring the
	// prefix keeps a future instance-level route from becoming readable just
	// because it happens to share a name with one of these.
	if !strings.HasPrefix(path, "/p/") {
		return false
	}
	i := strings.Index(path, "/api/")
	if i < 0 {
		return false
	}
	parts := strings.Split(strings.Trim(path[i+len("/api/"):], "/"), "/")
	if len(parts) == 0 {
		return false
	}
	switch parts[0] {
	case "facts":
		// The list is what makes "read the fact by id" possible without guessing
		// ids; the fact body carries its review history. "verify-pending" is the
		// operator's review trigger (POST only) and not a fact id: letting its
		// path shape through would answer 405, which confirms the route exists —
		// the one signal this role must never receive.
		if len(parts) == 2 && parts[1] == "verify-pending" {
			return false
		}
		return len(parts) == 1 || len(parts) == 2 ||
			(len(parts) == 3 && parts[2] == "history")
	case "evidence":
		return len(parts) == 1 || len(parts) == 2
	case "runs":
		return len(parts) == 3 && parts[2] == "events"
	}
	return false
}

// wrap gates every route except the login page, its assets and the liveness
// probe. API clients get a 401 they can read; browsers get the login form.
func (a *consoleAuth) wrap(next http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", a.loginPage)
	mux.HandleFunc("POST /login", a.loginSubmit)
	// First-boot initialization: the operator account is created here once,
	// with a confirm-password field. After the first success this page closes
	// for good and /login is the only entrance.
	mux.HandleFunc("GET /setup", a.setupPage)
	mux.HandleFunc("POST /setup", a.setupSubmit)
	mux.HandleFunc("GET /logout", a.logout)
	// The JSON face of the same gate: register is first-boot only, login is
	// the script/curl path to a bearer JWT. Both live outside the catch-all
	// below, which would otherwise demand a session before answering.
	mux.HandleFunc("POST /api/auth/register", a.registerAPI)
	mux.HandleFunc("POST /api/auth/login", a.loginAPI)
	// Account management is operator-only and lives behind the session check:
	// a harness or reviewer credential sees the same absence as every other
	// operator surface (404, D109).
	mux.Handle("POST /api/auth/account", a.operatorOnly(a.accountUpdate))
	// /healthz belongs to the instance, not to the login gate: a probe must not
	// depend on whether a token happens to be configured.
	mux.Handle("/healthz", next)
	mux.Handle("/static/", next)
	// Participant calls authenticate with a per-run collab token, not the
	// operator's console token. The hub validates that token and the project
	// binding before any handler runs; passing the path through here is not an
	// authentication decision.
	mux.Handle("/agent/", next)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if role, scope, ok := a.authorize(r); ok {
			ip := clientIP(r)
			a.limiter.reset(ip)
			a.bearer.reset(ip)
			if role == roleVerifier {
				// A review credential is a read surface and nothing else, on the
				// project that issued it. Everything outside verifierReadAllowed is
				// absent (404), not forbidden (403): a refusal would confirm that
				// /api/reviews or a write endpoint exists, and the whole point of
				// this role is that a reviewer cannot see them to be tempted
				// (D102/D109).
				if named := pathProject(r.URL.Path); named != "" && named != scope.project {
					http.NotFound(w, r)
					return
				}
				if !verifierReadAllowed(r.Method, r.URL.Path) {
					http.NotFound(w, r)
					return
				}
				// No identity rides the request: the handlers narrow a read by
				// direction when one is present, and a reviewer reads originals
				// (the fact, its evidence, what a run actually did) rather than
				// speaking for the direction that declared them.
				//
				// The surface marker does ride it: report/verifier runs stay absent
				// from every session's view, and a reviewer must not read the
				// previous review's journal either — seeing another reviewer's
				// reasoning is the one thing this role is built to prevent.
				r = r.WithContext(api.WithReviewerSurface(r.Context()))
				next.ServeHTTP(w, r)
				return
			}
			if role == roleAgent {
				// A session credential is scoped to one project. A commander
				// holds the token of its own project only, so a URL naming
				// another project is as absent as a route it may not see.
				if named := pathProject(r.URL.Path); scope.project != "" && named != "" && named != scope.project {
					http.NotFound(w, r)
					return
				}
				if !scope.commander && isCommanderInboxPath(r.URL.Path) {
					http.NotFound(w, r)
					return
				}
				// Visibility is a property of the surface, not a per-handler
				// afterthought: reads are the battlefield by default (minus the
				// hidden operator surfaces), while every write is denied unless the
				// route is named in sessionWriteAllowed. A write endpoint added
				// later is therefore invisible to a session until someone lists it
				// here on purpose — the previous negative conditions let every new
				// route through because it was not in an old denial list.
				if r.Method == http.MethodGet {
					hidden := agentRouteHidden(r.URL.Path)
					if isStatePath(r.URL.Path) || isCommanderDeadlinePath(r.URL.Path) {
						hidden = !scope.commander
					}
					if hidden {
						http.NotFound(w, r)
						return
					}
				} else if !scope.commander || !sessionWriteAllowed(r.Method, r.URL.Path) {
					// Executors never write on this base: their writes go through
					// /agent/, where the handler scopes them to the caller's intent.
					// Operator-only surfaces stay absent rather than forbidden (403
					// would confirm they exist, D102/D109).
					http.NotFound(w, r)
					return
				}
				// Writes through the project mux record their author from
				// X-Zrcin-Actor, so the commander's attribution is stamped from the
				// credential instead of relying on the model to volunteer a header
				// it can forget — a say without the header used to land as
				// `operator`. Executors never write here, so they are not stamped.
				// The header stays a claim about the speaker, not a second
				// permission (D86); the surface boundary above is unchanged.
				if scope.commander {
					r.Header.Set("X-Zrcin-Actor", collab.CommanderID)
					// The commander identity is attached only to the writes whose
					// handler needs the authenticated run: the note receipt, the
					// goal-definition provenance check, and sending to the operator
					// inbox. Other project reads stay unscoped: the commander
					// coordinates all directions rather than acting for one executor.
					goalDefinition := goalWriteCarriesRunIdentity(r.Method, r.URL.Path)
					if isStatePath(r.URL.Path) || goalDefinition || r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/api/messages") {
						r = r.WithContext(api.WithIdentity(r.Context(), scope.identity))
					}
				} else if scope.identity.IntentID != "" {
					// An executor's identity rides the request so the handlers
					// that scope a read by direction keep doing so on this base.
					// Without it, /p/<id>/api/runs/{other}/output, /context,
					// /events and the browser material endpoint all fail open:
					// they only narrow when identityOf succeeds. The commander is
					// deliberately not stamped — it coordinates the whole
					// project and has no single intent to be scoped to.
					r = r.WithContext(api.WithIdentity(r.Context(), scope.identity))
				}
				// The project mux's request still needs the session marker: the
				// API handlers use it to keep operator-side support runs and the
				// review queue out of every harness session's view.
				r = r.WithContext(api.WithAgentSurface(r.Context()))
			}
			next.ServeHTTP(w, r)
			return
		}
		// A wrong bearer is a retry loop, not a password guess at the form, so it
		// is throttled in its own bucket. A cookie that fails the signature is
		// not a guess an attacker can profit from — forging one needs the
		// instance secret — and counting it meant a secret rotation or an
		// expired session locked the operator out of /login for the rest of the
		// window, because every console request carries the stale cookie.
		if attempt := strings.HasPrefix(strings.ToLower(r.Header.Get("Authorization")), "bearer "); attempt {
			ip := clientIP(r)
			if retry := a.bearer.retryAfter(ip, time.Now()); retry > 0 {
				a.throttled(w, retry, wantsJSON(r))
				return
			}
			a.bearer.fail(ip, time.Now())
		}
		if wantsJSON(r) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			msg := "未登录或会话已过期：POST /api/auth/login 获取 JWT（或经 /login 表单登录）"
			// A harness session's credential can be replaced between rounds. A
			// generic "please log in" would send the model hunting for a cookie it
			// cannot have; name the variable it already owns instead.
			if strings.HasPrefix(strings.ToLower(r.Header.Get("Authorization")), "bearer ") {
				msg = "Bearer 无效或已过期：用 -H \"$ZRCIN_AUTH\" 重试（脚本里可用 -H \"$(cat .zrcin/auth)\"）；操作员请 POST /api/auth/login"
			}
			_, _ = w.Write([]byte(`{"error":"` + msg + `"}`))
			return
		}
		target := "/login"
		if r.Method == http.MethodGet && r.URL.Path != "/" {
			target += "?next=" + urlEscape(r.URL.RequestURI())
		}
		http.Redirect(w, r, target, http.StatusFound)
	})
	return mux
}

func wantsJSON(r *http.Request) bool {
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.Contains(r.URL.Path, "/api/") {
		return true
	}
	return strings.Contains(r.Header.Get("Accept"), "application/json")
}

// needsSetup reports whether the instance has no operator account yet — the
// only state in which /setup is open. A store error counts as "no": failing
// closed keeps /login working (Verify reports its own error) instead of
// bouncing the operator into a page that may refuse to serve.
func (a *consoleAuth) needsSetup() bool {
	if a.accounts == nil {
		return false
	}
	exists, err := a.accounts.Has()
	return err == nil && !exists
}

func (a *consoleAuth) loginPage(w http.ResponseWriter, r *http.Request) {
	// Before initialization there is nothing to log in to: a plain login form
	// would only fail (or, in the first design, silently register). Point the
	// operator at the setup page instead.
	if a.needsSetup() {
		target := "/setup"
		if next := safeNext(r.URL.Query().Get("next")); next != "/" {
			target += "?next=" + urlEscape(next)
		}
		http.Redirect(w, r, target, http.StatusFound)
		return
	}
	next := safeNext(r.URL.Query().Get("next"))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(renderLogin(next, "")))
}

// authRequest is the JSON body of /api/auth/register and /api/auth/login.
type authRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// writeAuthErr is the envelope every auth endpoint answers with: a stable
// reason code next to the human message, HTTP status carrying the semantics.
func writeAuthErr(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(map[string]string{"code": code, "error": msg})
}

func writeAuthOK(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(map[string]any{"code": "OK", "data": data})
}

// decodeAuth reads and caps the request body of both JSON endpoints. A body
// bigger than a few KiB was not a login; the unauthenticated surface pays for
// nothing larger.
func decodeAuth(w http.ResponseWriter, r *http.Request) (authRequest, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	var req authRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAuthErr(w, http.StatusBadRequest, "BAD_REQUEST", "参数缺失或格式错误")
		return req, false
	}
	if req.Username == "" || req.Password == "" {
		writeAuthErr(w, http.StatusBadRequest, "BAD_REQUEST", "username 与 password 均不能为空")
		return req, false
	}
	return req, true
}

// mapAccountError renders the account store's failures as the auth envelope.
// Unknown username and wrong password land on the same code: the response
// never says which one was true (username enumeration).
func mapAccountError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, account.ErrUsernameTaken):
		writeAuthErr(w, http.StatusConflict, "USERNAME_TAKEN", "用户名已存在")
	case errors.Is(err, account.ErrInvalidUsername):
		writeAuthErr(w, http.StatusBadRequest, "INVALID_USERNAME", err.Error())
	case errors.Is(err, account.ErrWeakPassword):
		writeAuthErr(w, http.StatusBadRequest, "WEAK_PASSWORD", err.Error())
	case errors.Is(err, account.ErrAuthFailed):
		writeAuthErr(w, http.StatusUnauthorized, "USER_OR_PASSWORD_WRONG", "用户名或密码错误")
	default:
		log.Printf("账号存储错误：%v", err)
		writeAuthErr(w, http.StatusInternalServerError, "INTERNAL", "内部错误")
	}
}

// registerAPI is POST /api/auth/register: first-boot initialization only. Once
// one account exists the endpoint closes with 403 for every future request —
// the design's "注册一次，之后关闭".
func (a *consoleAuth) registerAPI(w http.ResponseWriter, r *http.Request) {
	if a.accounts == nil {
		writeAuthErr(w, http.StatusInternalServerError, "INTERNAL", "账号存储未初始化")
		return
	}
	req, ok := decodeAuth(w, r)
	if !ok {
		return
	}
	exists, err := a.accounts.Has()
	if err != nil {
		mapAccountError(w, err)
		return
	}
	if exists {
		writeAuthErr(w, http.StatusForbidden, "REGISTRATION_CLOSED", "系统已完成初始化，不允许再次注册")
		return
	}
	u, err := a.accounts.Create(req.Username, req.Password)
	if err != nil {
		mapAccountError(w, err)
		return
	}
	// The unique index is the race backstop behind Has(); its failure surfaces
	// as ErrUsernameTaken above.
	writeAuthOK(w, http.StatusCreated, map[string]any{
		"uid":        u.ID,
		"username":   u.Username,
		"created_at": u.CreatedAt,
	})
}

// loginAPI is POST /api/auth/login: verify the pair, mint the session JWT.
// Browsers also get the session cookie; scripts take the token field.
func (a *consoleAuth) loginAPI(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if retry := a.limiter.retryAfter(ip, time.Now()); retry > 0 {
		a.throttled(w, retry, true)
		return
	}
	if a.accounts == nil {
		writeAuthErr(w, http.StatusInternalServerError, "INTERNAL", "账号存储未初始化")
		return
	}
	req, ok := decodeAuth(w, r)
	if !ok {
		return
	}
	u, err := a.accounts.Verify(req.Username, req.Password)
	if err != nil {
		a.limiter.fail(ip, time.Now())
		mapAccountError(w, err)
		return
	}
	a.limiter.reset(ip)
	token, expires := a.issue(w, u)
	writeAuthOK(w, http.StatusOK, map[string]any{
		"token":      token,
		"expires_at": expires.Unix(),
		"user":       map[string]any{"uid": u.ID, "username": u.Username},
	})
}

// setupPage is GET /setup: the one-time initialization form. Once an account
// exists the page is gone — a redirect to /login, not a 404, so a bookmarked
// /setup lands somewhere sane.
func (a *consoleAuth) setupPage(w http.ResponseWriter, r *http.Request) {
	if !a.needsSetup() {
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	next := safeNext(r.URL.Query().Get("next"))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(renderSetup(next, "")))
}

// setupSubmit is POST /setup: create the operator account and sign the
// browser in. The confirm-password field catches typos before they become a
// locked-out operator. The unique index is the race backstop: two concurrent
// setups cannot both win, and the loser is sent to /login like everyone else.
func (a *consoleAuth) setupSubmit(w http.ResponseWriter, r *http.Request) {
	if !a.needsSetup() {
		http.Redirect(w, r, "/login", http.StatusFound)
		return
	}
	// Three short strings; a bigger body was not filled in by a browser. Cap
	// before ParseForm so the stdlib's 10 MiB allowance is not this
	// unauthenticated endpoint's budget.
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "表单读不出来", http.StatusBadRequest)
		return
	}
	next := safeNext(r.FormValue("next"))
	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")
	confirm := r.FormValue("confirm")
	fail := func(msg string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(renderSetup(next, `<div class="err">`+html.EscapeString(msg)+`</div>`)))
	}
	if password != confirm {
		fail("两次输入的密码不一致")
		return
	}
	u, err := a.accounts.Create(username, password)
	if err != nil {
		// USERNAME_TAKEN here means another request won the one registration
		// slot: initialization is closed, not invalid.
		if errors.Is(err, account.ErrUsernameTaken) {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		fail(initErrorText(err))
		return
	}
	a.issue(w, u)
	http.Redirect(w, r, next, http.StatusFound)
}

func (a *consoleAuth) loginSubmit(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if retry := a.limiter.retryAfter(ip, time.Now()); retry > 0 {
		a.throttled(w, retry, false)
		return
	}
	// A login pair is two short strings; a form bigger than a few KiB was not
	// filled in by a browser. Cap before ParseForm so its 10 MiB stdlib
	// allowance is not this unauthenticated endpoint's budget.
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "表单读不出来", http.StatusBadRequest)
		return
	}
	next := safeNext(r.FormValue("next"))
	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")
	if a.accounts == nil {
		http.Error(w, "账号存储未初始化", http.StatusInternalServerError)
		return
	}
	// Not initialized yet: there is nothing to verify against, and the login
	// form must never register (that is /setup's one-time job). A stale tab or
	// a mistyped bookmark lands on the initialization page instead of a 401.
	if a.needsSetup() {
		target := "/setup"
		if next != "/" {
			target += "?next=" + urlEscape(next)
		}
		http.Redirect(w, r, target, http.StatusFound)
		return
	}
	u, err := a.accounts.Verify(username, password)
	if err != nil {
		a.limiter.fail(ip, time.Now())
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(renderLogin(next, `<div class="err">用户名或密码错误</div>`)))
		return
	}
	a.limiter.reset(ip)
	a.issue(w, u)
	// A one-shot signal for the post-login welcome transition. The console sets
	// Referrer-Policy: no-referrer, so the landing page cannot infer from
	// document.referrer that a login just happened; the SPA consumes and removes
	// this param once (web/src/lib/welcome.ts).
	http.Redirect(w, r, welcomeTarget(next), http.StatusFound)
}

// initErrorText renders a first-boot registration failure for the HTML form.
func initErrorText(err error) string {
	switch {
	case errors.Is(err, account.ErrInvalidUsername):
		return "用户名需为 3–32 位字母、数字、下划线或连字符"
	case errors.Is(err, account.ErrWeakPassword):
		return "密码至少 8 位，且需同时包含字母和数字"
	default:
		log.Printf("初始化账号失败：%v", err)
		return "初始化失败，请重试"
	}
}

// operatorOnly gates a handler to the operator session: anonymous, harness
// and reviewer credentials all get 404 — the route is operator-only, and its
// existence is not something a probing model should learn (D109).
func (a *consoleAuth) operatorOnly(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if role, _, ok := a.authorize(r); !ok || role != roleOperator {
			http.NotFound(w, r)
			return
		}
		next(w, r)
	})
}

// sessionClaims re-reads the JWT that authorized the request, for handlers
// that need the session's identity (the account updater stamps its writes
// with the row id from the token).
func (a *consoleAuth) sessionClaims(r *http.Request) (account.Claims, bool) {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		if claims, err := a.currentSigner().Parse(strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))); err == nil {
			return claims, true
		}
	}
	if c, err := r.Cookie(consoleCookie); err == nil {
		if claims, err := a.currentSigner().Parse(c.Value); err == nil {
			return claims, true
		}
	}
	return account.Claims{}, false
}

// accountUpdate is POST /api/auth/account: the operator's self-service
// account management. The current password is required for every change, so
// a borrowed-but-active session cannot silently take over the account.
// username and newPassword are each optional; at least one must be given.
// A password change bumps the console signing epoch, which revokes every
// token issued before it (other devices return to the login page) while the
// changing session continues on a freshly signed token; a rename alone does
// not revoke anything. Success re-issues the session (fresh claims, fresh
// cookie) and returns the new bearer token alongside, mirroring the login
// response.
func (a *consoleAuth) accountUpdate(w http.ResponseWriter, r *http.Request) {
	if a.accounts == nil {
		writeAuthErr(w, http.StatusInternalServerError, "INTERNAL", "账号存储未初始化")
		return
	}
	claims, ok := a.sessionClaims(r)
	if !ok {
		writeAuthErr(w, http.StatusUnauthorized, "USER_OR_PASSWORD_WRONG", "会话无效，请重新登录")
		return
	}
	var req struct {
		CurrentPassword string `json:"currentPassword"`
		Username        string `json:"username"`
		NewPassword     string `json:"newPassword"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAuthErr(w, http.StatusBadRequest, "BAD_REQUEST", "参数缺失或格式错误")
		return
	}
	if req.Username == "" && req.NewPassword == "" {
		writeAuthErr(w, http.StatusBadRequest, "BAD_REQUEST", "username 与 newPassword 至少填写一项")
		return
	}
	// The current-password check is the gate on the gate: whoever holds the
	// browser must still prove the secret before rewriting it.
	if _, err := a.accounts.Verify(claims.Username, req.CurrentPassword); err != nil {
		writeAuthErr(w, http.StatusUnauthorized, "USER_OR_PASSWORD_WRONG", "当前密码错误")
		return
	}
	username := claims.Username
	if req.Username != "" && req.Username != username {
		renamed, err := a.accounts.UpdateUsername(claims.UID, req.Username)
		if err != nil {
			mapAccountError(w, err)
			return
		}
		username = renamed
	}
	if req.NewPassword != "" {
		if err := a.accounts.UpdatePassword(claims.UID, req.NewPassword); err != nil {
			mapAccountError(w, err)
			return
		}
		// The password is now changed: revoke every console token minted under
		// the old epoch. A failed epoch write is reported as a failure naming
		// the file — silently keeping the old key would leave other devices
		// logged in, and swapping in a key a restart cannot reproduce would
		// sign everyone out with no explanation.
		if err := a.rotateSessionSigner(); err != nil {
			log.Printf("改密后吊销会话失败：%v", err)
			writeAuthErr(w, http.StatusInternalServerError, "SESSION_EPOCH_FAILED",
				"密码已更新，但会话签名纪元写入失败，其它设备上的旧会话仍然有效："+err.Error())
			return
		}
	}
	// Fresh claims: the username in the token must match the row, or the next
	// account change would verify against a name the store no longer knows.
	token, expires := a.issue(w, &account.User{ID: claims.UID, Username: username})
	writeAuthOK(w, http.StatusOK, map[string]any{
		"token":      token,
		"expires_at": expires.Unix(),
		"user":       map[string]any{"uid": claims.UID, "username": username},
	})
}

func (a *consoleAuth) logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: consoleCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	http.Redirect(w, r, "/login", http.StatusFound)
}

// safeNext accepts only an absolute path on this console. Anything else (an
// absolute URL, a scheme-relative //host, a control byte that could split the
// Location header) becomes "/". The value is still HTML-escaped at render time:
// this check is about the redirect, not about the form.
func safeNext(next string) string {
	if next == "" || strings.HasPrefix(next, "//") {
		return "/"
	}
	if strings.ContainsAny(next, "\\\r\n\x00") {
		return "/"
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(u.Path, "/") {
		return "/"
	}
	return next
}

func urlEscape(s string) string {
	return strings.NewReplacer("%", "%25", " ", "%20", "?", "%3F", "&", "%26", "#", "%23").Replace(s)
}

// welcomeTarget appends a one-shot welcome=1 to a post-login redirect. next is
// already safeNext-checked (an absolute path on this console), but it may carry
// its own query or hash (?view=, ?tab=, #…): parsing keeps all of them intact.
func welcomeTarget(next string) string {
	u, err := url.Parse(next)
	if err != nil {
		return "/?welcome=1"
	}
	q := u.Query()
	q.Set("welcome", "1")
	u.RawQuery = q.Encode()
	return u.String()
}

// withSecurityHeaders wraps the whole console, including the gate: a 401, a 429
// and the login page get the same headers as the app. No CSP: the login page and
// the SPA both rely on inline styles, and a policy loose enough for them would
// not buy much.
func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "geolocation=(), microphone=(), camera=()")
		next.ServeHTTP(w, r)
	})
}

// withConsoleAuth wraps the hub. There is no "open" mode: a control plane that
// dispatches offensive work is never unauthenticated. accounts is the operator
// account store and secret the instance's signing key; sessions is the collab
// registry, whose per-session identities are the harness-session credentials
// the project mux accepts.
func withConsoleAuth(next http.Handler, auth *consoleAuth) http.Handler {
	if auth == nil {
		log.Fatal("控制台认证未初始化：拒绝以未授权方式启动")
	}
	log.Printf("控制台登录：已启用（账号密码 + JWT，会话 %s）", consoleTTL)
	return auth.wrap(next)
}

// ensureInstanceSecret resolves the instance's signing secret, generating and
// persisting one on first start. The file is the source a restart reads, so
// sessions survive a restart without a new registration. A legacy
// console.token is adopted as the secret when present: its only role was
// entropy, and reusing it keeps the derived Hub credential stable across the
// upgrade.
func ensureInstanceSecret(dataDir string) (secret, path string, generated bool, err error) {
	for _, p := range []string{
		filepath.Join(dataDir, "jwt.key"),
		filepath.Join(dataDir, "console.token"), // legacy: entropy carries over
	} {
		if b, err := os.ReadFile(p); err == nil {
			if v := strings.TrimSpace(string(b)); len(v) >= 32 {
				return v, p, false, nil
			}
		}
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", false, err
	}
	secret = hex.EncodeToString(buf)
	path = filepath.Join(dataDir, "jwt.key")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", "", false, err
	}
	if err := os.WriteFile(path, []byte(secret+"\n"), 0o600); err != nil {
		return "", "", false, err
	}
	return secret, path, true, nil
}

// authCSS 是登录与初始化页共用的内联样式。取值全部来自控制台唯一调色板
// （web/src/app.css 的 dark token），登录页固定暗色：控制台默认 dark，且
// 服务端页面读不到操作员的 localStorage 主题选择。页面自身不引入第二套变量
// 体系，只允许照抄值；动效仅 Logo 入场与 120ms 颜色过渡（后者与控制台一致）。
const authCSS = `:root{
--background:#121418;--surface-2:#1b1e24;--border:#2a2f37;--hairline:#23272e;--input:#333944;
--ink-1:#e6e8ec;--ink-2:#a7b0bf;--ink-3:#8a94a6;
--primary:#f28a7d;--primary-solid:#e06a5b;--primary-solid-hover:#e97a6b}
*{box-sizing:border-box}
html,body{height:100%}
body{margin:0;min-height:100dvh;display:grid;place-items:center;padding:16px 0;
/* 中性色调渐隐：中心略亮于边缘，避免纯色大面留白；不引入任何装饰色 */
background:radial-gradient(720px 480px at 50% 38%,color-mix(in oklab,var(--surface-2) 55%,transparent),transparent 70%),var(--background);
color:var(--ink-1);
font:14px/1.55 "Inter","MiSans","PingFang SC","Microsoft YaHei","Noto Sans SC",system-ui,sans-serif}
.stage{position:relative;width:376px;max-width:calc(100vw - 32px)}
.card{position:relative;border:1px solid var(--border);border-radius:14px;background:var(--surface-2);
padding:28px 28px 26px;box-shadow:0 1px 2px rgb(0 0 0/.3),0 12px 40px rgb(0 0 0/.35)}
/* 品牌切角角标：与控制台侧栏品牌区同一套几何语言 */
.notch{position:absolute;left:-1px;top:-1px;width:22px;height:22px;background:var(--primary);
border-radius:14px 0 0 0;clip-path:polygon(0 0,100% 0,100% calc(100% - 8px),calc(100% - 8px) 100%,0 100%)}
.head{display:flex;align-items:center;gap:12px;padding-bottom:18px;border-bottom:1px solid var(--hairline);margin-bottom:20px}
.head img{height:30px;width:auto;display:block;animation:brand-in 640ms cubic-bezier(.22,1,.36,1) both}
.eyebrow{font-size:11px;line-height:16px;font-weight:500;letter-spacing:.08em;color:var(--ink-3)}
@keyframes brand-in{from{opacity:0;transform:translateY(-6px) scale(.97)}to{opacity:1;transform:none}}
@media (prefers-reduced-motion:reduce){.head img{animation:none}}
.field{margin-bottom:16px}
label{display:block;font-size:11px;line-height:16px;font-weight:500;letter-spacing:.03em;color:var(--ink-3);margin-bottom:7px}
input{width:100%;height:36px;padding:0 12px;border-radius:8px;border:1px solid var(--input);
background:var(--background);color:var(--ink-1);font:inherit;outline:none;
transition:border-color 120ms ease,box-shadow 120ms ease}
input::placeholder{color:var(--ink-3)}
input:focus{border-color:var(--primary);box-shadow:0 0 0 2px color-mix(in oklab,var(--primary) 35%,transparent)}
button{margin-top:20px;width:100%;height:36px;border:0;border-radius:8px;background:var(--primary-solid);
color:#17191e;font:inherit;font-size:13px;font-weight:600;letter-spacing:.02em;cursor:pointer;
transition:background-color 120ms ease}
button:hover{background:var(--primary-solid-hover)}
button:focus-visible{outline:2px solid var(--primary);outline-offset:2px}
.err{margin-top:14px;border:1px solid color-mix(in oklab,#e5484d 30%,transparent);
background:color-mix(in oklab,#e5484d 10%,transparent);border-radius:8px;padding:8px 10px;
color:#e5484d;font-size:12px;line-height:18px}
.hint{margin-top:16px;padding-top:14px;border-top:1px solid var(--hairline);
font-size:11px;line-height:18px;color:var(--ink-3)}
.foot{margin:14px 0 0;text-align:center;font-size:11px;letter-spacing:.04em;color:var(--ink-3)}
@media (max-width:480px){.card{padding:22px 20px 20px}.foot{margin-top:12px}}`

const loginHTML = `<!doctype html>
<html lang="zh-CN" class="dark"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="theme-color" content="#121418">
<title>4zrcin · 登录</title>
<link rel="icon" type="image/svg+xml" href="/static/zrcin-favicon.svg">
<style>` + authCSS + `</style></head><body>
<main class="stage">
<form class="card" method="post" action="/login">
  <span class="notch" aria-hidden="true"></span>
  <header class="head">
    <img src="/static/zrcin-wordmark.svg" width="50" height="30" alt="4zrcin">
    <span class="eyebrow">控制台</span>
  </header>
  <input type="hidden" name="next" value="{{next}}">
  <div class="field">
    <label for="username">用户名</label>
    <input id="username" name="username" type="text" autofocus autocomplete="username"
           placeholder="管理员用户名" required>
  </div>
  <div class="field">
    <label for="password">密码</label>
    <input id="password" name="password" type="password" autocomplete="current-password"
           placeholder="登录密码" required>
  </div>
  <button type="submit">进入</button>
  {{err}}
</form>
<p class="foot">4zrcin · 授权安全测试平台</p>
</main></body></html>`

// setupHTML is the first-boot initialization page. It exists only while the
// account store is empty; every route serves it exactly once in the instance's
// life, which is why it can ask for the password twice.
const setupHTML = `<!doctype html>
<html lang="zh-CN" class="dark"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="theme-color" content="#121418">
<title>4zrcin · 初始化</title>
<link rel="icon" type="image/svg+xml" href="/static/zrcin-favicon.svg">
<style>` + authCSS + `</style></head><body>
<main class="stage">
<form class="card" method="post" action="/setup">
  <span class="notch" aria-hidden="true"></span>
  <header class="head">
    <img src="/static/zrcin-wordmark.svg" width="50" height="30" alt="4zrcin">
    <span class="eyebrow">初始化</span>
  </header>
  <input type="hidden" name="next" value="{{next}}">
  <div class="field">
    <label for="username">用户名</label>
    <input id="username" name="username" type="text" autofocus autocomplete="username"
           placeholder="3–32 位字母、数字、下划线或连字符" required>
  </div>
  <div class="field">
    <label for="password">密码</label>
    <input id="password" name="password" type="password" autocomplete="new-password"
           placeholder="至少 8 位，含字母和数字" required>
  </div>
  <div class="field">
    <label for="confirm">确认密码</label>
    <input id="confirm" name="confirm" type="password" autocomplete="new-password"
           placeholder="再输入一次相同密码" required>
  </div>
  <button type="submit">创建并进入</button>
  {{err}}
  <div class="hint">此页面仅出现一次：提交后管理员账号即固定，本页永久关闭。</div>
</form>
<p class="foot">4zrcin · 授权安全测试平台</p>
</main></body></html>`

// renderLogin and renderSetup fill the placeholders; formatting the pages with
// Printf would mean escaping every percent in the CSS, which is how the first
// version broke.
//
// next is operator input from the URL/form and lands inside a value="…"
// attribute, so it is HTML-escaped. Without this a crafted /login?next= URL ran
// script on the console origin, where the session cookie already lives.
func renderLogin(next, errBlock string) string {
	return renderPage(loginHTML, next, errBlock)
}

func renderSetup(next, errBlock string) string {
	return renderPage(setupHTML, next, errBlock)
}

func renderPage(page, next, errBlock string) string {
	return strings.NewReplacer(
		"{{next}}", html.EscapeString(next),
		"{{err}}", errBlock,
	).Replace(page)
}
