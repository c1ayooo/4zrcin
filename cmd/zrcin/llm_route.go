package main

// The route manager owns online account switching for the operator's LLM
// account chain (settings.Route). One goroutine executes every
// switch, serially; failure hooks and API handlers only enqueue work.
//
// The engine does zero work for this feature beyond what a settings save
// already does: PushRuntimeConfig / PushRuntimeConfigWatch commit the shared
// llm document and broadcast a reload; each scan node probes the new key
// before replacing its provider and reports a ConfigError when the probe
// fails. There is no restart fallback here — ever. A push the node rejects
// leaves disk untouched; a host that cannot be reached leaves the switch
// pending for the next tick. A switch the node takes is saved first and only
// then staged as the next launch's connection: the launch documents are
// projected from the saved settings, so a crash restart comes up on the key the
// node actually took.
//
// Confirmation has two shapes. A vendor change (provider or model string
// differs) waits for the agent to report the new binding — positive evidence.
// A key-only switch cannot be confirmed positively (agent status carries no
// config revision; a successful key swap looks identical to no swap), so it
// waits host.RejectWindow for the node to report a rejection and is presented
// as "节点未报告拒绝", never as a confirmed binding.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/host"
	"github.com/c1ayooo/4zrcin/internal/llmroute"
	"github.com/c1ayooo/4zrcin/internal/modelclient"
	"github.com/c1ayooo/4zrcin/internal/settings"
)

// routePusher is the manager's only door to the running host. Production
// routes it through the local host's management endpoint; tests inject a fake.
type routePusher interface {
	// Push projects m onto the running connection. rejectWindow > 0 selects
	// the key-only confirmation (quiet window); 0 selects binding confirmation.
	Push(ctx context.Context, m settings.Model, rejectWindow time.Duration) error
	// Stage records the saved connection as the next launch's. It is called
	// after the switch is on disk and projects the launch documents from the
	// store, so it takes no model: a value that never reached disk cannot be
	// staged.
	Stage() error
	// AgentErrors snapshots the node's reported ConfigErrors (node id → text).
	AgentErrors(ctx context.Context) (map[string]string, error)
}

// routeManager serialises every switch on one goroutine.
type routeManager struct {
	store   *settings.Store
	pusher  routePusher
	tracker *llmroute.Tracker
	// classify maps a rejection text (node ConfigError, probe failure) to a
	// failure class. Injected by the hub wiring from the api classifier — the
	// needle table has exactly one home.
	classify func(text string) llmroute.Failure
	// onApply runs after a confirmed switch is on disk: refresh the projects'
	// context budgets and the commander's model label.
	onApply func(settings.Model)
	// onPause is invoked when the chain exhausts while a pausable failure
	// (auth/quota/timeout) started the walk: the shell pauses as the
	// synchronous-exhaustion path would have. nil in tests.
	onPause func(class, reason string)

	// rejectWindow is the key-only confirmation window; a variable so tests
	// can shorten it without sleeping.
	rejectWindow time.Duration

	// precondition names why online switching is unavailable, or empty when it
	// is. Computed once at construction; it depends on the boot shape, not on
	// runtime state (host reachability is handled per push).
	precondition string

	mu sync.Mutex
	// owedPause is the class ("auth"/"quota"/"timeout") of the most recent
	// route-handled failure that pauses on exhaustion: HandleFailure owed a
	// pause if the candidate walk it started ends with nothing selectable
	// (chainExhausted reports it and clears it). A successful switch spends
	// the debt — the chain recovered, so a later exhaustion is a new event
	// whose own class decides. Empty = no debt.
	owedPause string
	applied   string // key id believed to run on the node (confirmed or adopted)
	dormant   string // why auto-switching is suspended; empty = active
	// readopt is the operator's explicit takeover of an off-chain running
	// connection. It stays set until a chain key is actually applied, so an
	// unreachable host parks the switch and the next tick retries instead of
	// silently going dormant again.
	readopt    bool
	pending    string // key id waiting for a retryable push
	lastErr    string
	lastSwitch string
	nodeErrors map[string]string

	jobs chan func()
}

const routeTickInterval = 30 * time.Second

// newRouteManager computes the boot-shape precondition and starts the worker.
// pusher nil selects the production adapter; classify and onApply may be nil
// in tests; now feeds the cooldown tracker (nil = wall clock).
func newRouteManager(ctx context.Context, st *settings.Store, cfg hubConfig, pusher routePusher, classify func(string) llmroute.Failure, onApply func(settings.Model), onPause func(class, reason string), now func() time.Time) *routeManager {
	if pusher == nil {
		pusher = routePushAdapter{h: cfg, st: st}
	}
	m := &routeManager{
		store:        st,
		pusher:       pusher,
		tracker:      llmroute.NewTracker(now),
		classify:     classify,
		onApply:      onApply,
		onPause:      onPause,
		rejectWindow: host.RejectWindow,
		nodeErrors:   map[string]string{},
		precondition: routePrecondition(cfg),
		jobs:         make(chan func(), 64),
	}
	// Adopt the connection the node is actually running, if it is one of the
	// chain's keys: the harness file survived the restart, so the route
	// resumes where it left off. A connection no chain key matches puts the
	// route asleep (an operator edit the shell must not overwrite).
	if r, ok := st.Route(); ok {
		if id := matchEffectiveKey(r, st.Effective()); id != "" {
			m.applied = id
		} else {
			m.dormant = routeDormantReason
		}
	}
	go m.run(ctx)
	go m.tick(ctx)
	return m
}

const routeDormantReason = "当前生效的模型连接不在路由链上；确认后点「重新采用」接管"

// routePrecondition names the boot shapes where a pushed key could not take
// effect or could not be confirmed. Every zrcin host is a managed child, so
// the only such shape is --no-local-node: without a local agent there is
// nothing to confirm a switch with. Host reachability is handled per push.
func routePrecondition(cfg hubConfig) string {
	if cfg.LocalHost == nil {
		return "本机没有受管宿主（--no-local-node），没有可确认的节点"
	}
	return ""
}

// routePushAdapter pushes through the local host's management endpoint, the
// same door a settings save uses — never the restart path.
type routePushAdapter struct {
	h  hubConfig
	st *settings.Store
}

func (a routePushAdapter) local() *host.Host { return a.h.LocalHost }

func (a routePushAdapter) Push(ctx context.Context, m settings.Model, rejectWindow time.Duration) error {
	local := a.local()
	if local == nil || !local.Status().Online {
		return errors.New("本机宿主不在线")
	}
	// Snapshot the node's current ConfigError before pushing: the status has
	// no revision, so during confirmation an identical error is the previous
	// candidate's leftover, not a verdict on this key.
	prevError := ""
	if agents, agErr := aop.New(local.Endpoint(), local.Token()).Agents(ctx); agErr == nil {
		if ag, ok := aop.Find(agents, local.Agent()); ok {
			prevError = ag.ConfigError
		}
	}
	var err error
	if rejectWindow > 0 {
		err = host.PushRuntimeConfigWatch(ctx, local.Endpoint(), local.Token(), m.ConnectConfig(), local.Agent(), rejectWindow, prevError)
	} else {
		err = host.PushRuntimeConfigVerdict(ctx, local.Endpoint(), local.Token(), m.ConnectConfig(), local.Agent(), m.Provider, m.Model, host.HotApplyTimeout)
	}
	return err
}

// Stage records the saved connection as the next launch's, the way a settings
// save does: the three harness documents are projected from the store — which
// already holds the switch — and the supervisor reads them if the host crashes
// before its next restart. It takes no model on purpose: what goes into the
// next launch is what is on disk, never a value a caller believes it saved.
func (a routePushAdapter) Stage() error {
	if a.st == nil {
		return errors.New("没有设置存储，备不好下次启动的配置")
	}
	m := a.st.Effective()
	hubArgs, scanArgs, auditArgs, err := runtimeHarnessArgs(a.st, a.h.DataDir, m)
	if err != nil {
		return err
	}
	a.h.stageLaunch(m, a.h.launchEnv(a.h.SessionEnv, a.st.OtelEnvList()), hubArgs, scanArgs, auditArgs)
	return nil
}

func (a routePushAdapter) AgentErrors(ctx context.Context) (map[string]string, error) {
	local := a.local()
	if local == nil || !local.Status().Online {
		return nil, errors.New("本机宿主不在线")
	}
	agents, err := aop.New(local.Endpoint(), local.Token()).Agents(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, ag := range agents {
		if ag.ConfigError != "" {
			out[ag.ID] = ag.ConfigError
		}
	}
	return out, nil
}

// run executes every job on one goroutine: pushes are serial by construction.
func (m *routeManager) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-m.jobs:
			job()
		}
	}
}

// tick re-checks the world on a fixed cadence: late rejections, cooldown
// expiries, pending pushes.
func (m *routeManager) tick(ctx context.Context) {
	tick := time.NewTicker(routeTickInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			m.Enqueue(func() { m.tickOnce() })
		}
	}
}

// Enqueue schedules work on the manager goroutine; never blocks its caller.
func (m *routeManager) Enqueue(job func()) {
	select {
	case m.jobs <- job:
	default:
		log.Printf("llm_route: 队列已满，丢弃一次切换请求（下一拍巡检会重算）")
	}
}

// waitIdle is the test seam: a marker job that runs after everything enqueued
// before it, so tests assert outcomes without sleeping.
func (m *routeManager) waitIdle() <-chan struct{} {
	done := make(chan struct{})
	m.Enqueue(func() { close(done) })
	return done
}

// Trigger schedules a reconcile (select + maybe switch).
func (m *routeManager) Trigger(reason string) {
	m.Enqueue(func() { m.reconcile(reason) })
}

// active reports whether the route owns the running connection right now.
func (m *routeManager) active() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.precondition == "" && m.dormant == "" && m.applied != ""
}

// strictPinned reports whether the operator pinned a key with strict_pin on:
// the selection is exclusive — failures cool the pinned key but the shell
// keeps today's behaviour (credential rejection pauses; rate never switched
// anyway) instead of walking to the next account.
func (m *routeManager) strictPinned(r settings.Route) bool {
	return r.StrictPin && r.Pinned != ""
}

// HandleFailure is the synchronous half of the failure hook (run settle path):
// attribute the failure, then either own it (candidates exist, or the class
// never pauses anyway) or hand it back to the shell's pause path. It never
// pushes — reconcile does, on the manager goroutine.
func (m *routeManager) HandleFailure(keyID string, f llmroute.Failure, msg string) bool {
	if keyID == "" {
		keyID = m.appliedKey()
	}
	if keyID == "" || !m.active() {
		return false // no route in charge: the shell keeps today's behaviour
	}
	r, ok := m.store.Route()
	if !ok {
		return false
	}
	m.tracker.RecordFailure(r, keyID, f, msg)
	// Strict pin: record the cooldown (the pin recovers through it) but hand
	// the failure straight back — no walk, no async pause callback.
	if m.strictPinned(r) {
		return false
	}
	if _, ok := m.tracker.Select(r); ok {
		m.mu.Lock()
		switch f {
		case llmroute.FailureAuth:
			m.owedPause = "auth"
		case llmroute.FailureQuota:
			m.owedPause = "quota"
		case llmroute.FailureTimeout:
			m.owedPause = "timeout"
		}
		m.mu.Unlock()
		m.Trigger("run failure: switch away from " + keyID)
		return true // owned; do not pause
	}
	// Exhausted. Auth/quota/timeout pause the project exactly as the
	// single-key path does (timeout cools the connection while switching, but
	// a timing-out vendor must not keep a running project cycling on it);
	// rate and connection failures never paused and still don't.
	return f == llmroute.FailureRate || f == llmroute.FailureConnection
}

// exhaustedActive reports whether the route is in charge and its chain has no
// selectable key right now — the case where HandleFailure handed a pause back
// and the shell deserves the truthful reason.
func (m *routeManager) exhaustedActive() bool {
	if !m.active() {
		return false
	}
	r, ok := m.store.Route()
	if !ok {
		return false
	}
	_, selectable := m.tracker.Select(r)
	return !selectable
}

// handleRoutedFailure is the RouteFailure hook's body (hub wiring): the
// HandleFailure verdict plus the truthful reason. Handled normally means
// "switching". Handled while exhausted means the class never pauses (rate,
// connection) and the connection stays put — the reason says so instead of
// promising a switch that will not happen. Not handled while exhausted hands
// the pause back with the chain's own reason.
func (m *routeManager) handleRoutedFailure(keyID, class, msg string) (bool, string) {
	f := llmroute.FailureFromClass(class)
	handled := m.HandleFailure(keyID, f, msg)
	if !handled && (f == llmroute.FailureAuth || f == llmroute.FailureQuota || f == llmroute.FailureTimeout) && m.exhaustedActive() {
		return false, "账号链上全部可用账号均不可用"
	}
	if handled && m.exhaustedActive() {
		return true, fmt.Sprintf("账号链已耗尽（%s 按口径不暂停）：连接保持现状，run 保持失败不重放", class)
	}
	return handled, ""
}

// CurrentKey is the key the node is believed to be running.
func (m *routeManager) CurrentKey() string {
	return m.appliedKey()
}

// ResetCooldowns is the operator's "recover now"; a cleared key may be
// selected again immediately, which can switch back to it.
func (m *routeManager) ResetCooldowns(keyID, connectionID string) {
	if r, ok := m.store.Route(); ok {
		m.tracker.Reset(r, keyID, connectionID)
	}
	m.Trigger("manual reset")
}

// Readopt clears dormancy and takes over: the next reconcile projects and
// pushes the selected key, overwriting whatever the operator changed on the
// harness side. It is an explicit operator action, never automatic.
func (m *routeManager) Readopt() {
	m.Enqueue(func() {
		m.mu.Lock()
		m.dormant = ""
		m.readopt = true
		m.mu.Unlock()
		m.reconcile("operator readopt")
	})
}

// RouteUpdated runs after a PUT /api/llm-route: the chain may have new keys, a
// new pin, or a new order. Dormancy is re-derived inside reconcile.
func (m *routeManager) RouteUpdated() {
	m.Trigger("route updated")
}

// tickOnce polls the node's rejections and reconciles. A late ConfigError —
// one that arrived after the quiet window said yes — is corrected here: cool
// the applied key and switch; if the Hub's stored config ended up naming a key
// the node rejected, reconcile's compensation push restores agreement.
func (m *routeManager) tickOnce() {
	if errs, err := m.pusher.AgentErrors(context.Background()); err == nil {
		m.mu.Lock()
		m.nodeErrors = errs
		applied := m.applied
		m.mu.Unlock()
		if len(errs) > 0 && applied != "" && m.active() {
			text := firstErrorText(errs)
			if !host.ProbeFailure(text) {
				// The engine never ran the check for this key: not a verdict,
				// keep serving on it and let the next tick reconcile.
				log.Printf("llm_route: 节点报告引擎侧配置错误，不对在用号记账：%s", errText(text))
				m.reconcile("tick")
				return
			}
			class := llmroute.FailureConnection
			if m.classify != nil {
				class = m.classify(text)
			}
			log.Printf("llm_route: 节点在切换确认后报告拒绝，按被拒处理：%s", errText(text))
			if !m.HandleFailure(applied, class, text) {
				m.reconcile("late rejection")
			}
			return
		}
	}
	m.reconcile("tick")
}

func firstErrorText(errs map[string]string) string {
	for _, v := range errs {
		return v
	}
	return ""
}

// reconcile is the one decision the manager makes: match the running
// connection to the chain, select, and switch when they differ.
func (m *routeManager) reconcile(reason string) {
	r, ok := m.store.Route()
	if !ok {
		m.mu.Lock()
		m.applied, m.dormant, m.readopt = "", "", false
		m.mu.Unlock()
		return
	}
	if m.precondition != "" {
		return // manageable and saveable; never pushed
	}
	eff := m.store.Effective()
	matched := matchEffectiveKey(r, eff)
	m.mu.Lock()
	readopt := m.readopt
	if matched != "" {
		// The node already runs a chain key: the takeover is satisfied.
		m.readopt = false
	}
	m.mu.Unlock()
	// An off-chain effective connection suspends the route instead of grabbing
	// the operator's out-of-band edit. Readopt is the one exception: the
	// operator explicitly confirmed that the chain may take over, so the
	// reconcile proceeds even though the running connection matches nothing.
	if matched == "" && !readopt {
		m.setDormant(routeDormantReason) // no-op when it already was
		return
	}
	m.setDormant("")

	// The running connection belongs to `matched`: that key is what the node
	// actually has, whatever we believed before.
	m.mu.Lock()
	m.applied = matched
	m.mu.Unlock()

	strict := m.strictPinned(r)
	target, ok := m.tracker.Select(r)
	if !ok {
		if strict {
			// Strict pin: stay on it even while cooling; no walk, no pause
			// callback (HandleFailure already handed the pause back).
			m.compensate(r, reason)
			return
		}
		m.chainExhausted(r, reason)
		return
	}
	if strict && target != r.Pinned {
		// The pinned key is cooling: stay on the applied connection until its
		// own cooldown ends and Select names the pin again.
		return
	}
	// Walk candidates: a node rejection records the failure and moves to the
	// next one; a successful or parked push ends the pass here.
	for i := 0; i <= len(r.Keys); i++ {
		m.mu.Lock()
		if p := m.pending; p == "" || p == target {
			m.pending = ""
		}
		m.mu.Unlock()
		if target == m.appliedKey() {
			return
		}
		if !m.switchTo(r, target, reason) {
			return
		}
		next, ok := m.tracker.Select(r)
		if !ok {
			m.chainExhausted(r, reason)
			return
		}
		target = next
	}
}

// switchTo pushes the target projection. On a node rejection it records the
// failure and returns true so the caller keeps walking candidates; on an
// unreachable host it parks the switch for the next tick and returns false.
func (m *routeManager) switchTo(r settings.Route, target, reason string) bool {
	t, ok := r.Key(target)
	if !ok {
		return false
	}
	want, err := r.Project(target)
	if err != nil {
		log.Printf("llm_route: 目标 %s 无法投影：%v", t.Label, err)
		return false
	}
	cur := m.store.Effective()
	window := time.Duration(0) // vendor change: confirm on the reported binding
	if sameBinding(cur, want) {
		window = m.rejectWindow // key-only switch: no positive evidence exists
	}
	from := m.labelOf(r, m.appliedKey())
	pushCtx, cancel := context.WithTimeout(context.Background(), host.HotApplyTimeout+m.rejectWindow+5*time.Second)
	err = m.pusher.Push(pushCtx, want, window)
	cancel()
	if err != nil {
		// Only the node's own probe verdict cools a key. A NodeRejection whose
		// text is anything else is the engine declining the check (state
		// changed mid-probe, controller gone, context cancelled) — the same
		// parking an unreachable host gets. A timeout without a node error
		// names no candidate either.
		var rejected *host.NodeRejection
		if errors.As(err, &rejected) && host.ProbeFailure(rejected.Text) {
			class := llmroute.FailureConnection
			if m.classify != nil {
				class = m.classify(rejected.Text)
			}
			m.tracker.RecordFailure(r, target, class, errText(rejected.Text))
			log.Printf("llm_route: %s → %s 被节点拒绝：%s", from, t.Label, errText(rejected.Text))
			return true // try the next candidate
		}
		m.mu.Lock()
		m.pending = target
		m.lastErr = errText(err.Error())
		m.mu.Unlock()
		log.Printf("llm_route: 切换到 %s 待应用（宿主暂不可达或未确认）：%s", t.Label, errText(err.Error()))
		return false
	}
	m.mu.Lock()
	previous := m.applied
	m.applied = target
	m.pending = ""
	m.lastErr = ""
	m.readopt = false // the takeover landed; later off-chain edits must go dormant again
	m.owedPause = ""  // the walk this failure started found a home: the debt is spent
	m.lastSwitch = fmt.Sprintf("%s → %s（%s）", m.labelOf(r, previous), t.Label, reason)
	m.mu.Unlock()
	// Node accepted: only now does the connection reach the files, so a crash
	// restart comes up on a key the node actually took. The next launch is
	// staged after the save for the same reason: its documents are projected
	// from the store, and a save that failed leaves the previous connection on
	// disk — staging then would name a key the files do not hold.
	if err := m.store.Save(settings.File{Model: want}); err != nil {
		log.Printf("llm_route: 切换已应用但落盘失败：%v", err)
	} else if err := m.pusher.Stage(); err != nil {
		log.Printf("llm_route: 切换已应用并落盘，但下次启动的配置没能按它备好：%v", err)
	}
	if m.onApply != nil {
		m.onApply(want)
	}
	log.Printf("llm_route: %s → %s（%s）", from, t.Label, reason)
	return false
}

// chainExhausted is the one exhaustion exit: keep serving with the running
// key and re-push it so the Hub's stored config names a key the node accepted
// (the Hub commits unconditionally, so a rejected candidate may be what its
// store holds right now). When the walk ran out while handling a pausable
// failure (auth/quota/timeout), the shell owes the same pause the
// synchronous-exhaustion path takes.
func (m *routeManager) chainExhausted(r settings.Route, reason string) {
	m.compensate(r, reason)
	m.mu.Lock()
	owes := m.owedPause
	m.owedPause = ""
	m.mu.Unlock()
	if owes != "" && m.onPause != nil {
		// The class that owed the pause is the one that started the walk:
		// reporting it verbatim keeps the badge and the notification on the
		// failure the operator must repair (a quota exhaustion must not read
		// as auth).
		m.onPause(owes, "账号链上全部可用账号均不可用")
	}
}

// compensate re-pushes the running projection after the chain exhausted.
func (m *routeManager) compensate(r settings.Route, reason string) {
	applied := m.appliedKey()
	if applied == "" {
		return
	}
	want, err := r.Project(applied)
	if err != nil {
		return
	}
	pushCtx, cancel := context.WithTimeout(context.Background(), host.HotApplyTimeout)
	err = m.pusher.Push(pushCtx, want, 0)
	cancel()
	if err != nil {
		log.Printf("llm_route: 补偿推送失败（节点在跑的连接与宿主存储可能不一致）：%s", errText(err.Error()))
		return
	}
	log.Printf("llm_route: 全部候选不可用，已把仍在运行的连接重新推送给宿主（%s）", reason)
}

// labelOf renders a key id for logs; unknown ids stay raw.
func (m *routeManager) labelOf(r settings.Route, keyID string) string {
	if keyID == "" {
		return "(未接管)"
	}
	if k, ok := r.Key(keyID); ok {
		return k.Label
	}
	return keyID
}

func (m *routeManager) appliedKey() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.applied
}

func (m *routeManager) setDormant(reason string) {
	m.mu.Lock()
	if m.dormant == reason {
		m.mu.Unlock()
		return
	}
	m.dormant = reason
	m.mu.Unlock()
	if reason != "" {
		log.Printf("llm_route: 路由休眠：%s", reason)
	}
}

// RouteRunState is what GET /api/llm-route reports about the manager.
type RouteRunState struct {
	AppliedKey   string                       `json:"applied_key,omitempty"`
	Dormant      string                       `json:"dormant,omitempty"`
	PendingKey   string                       `json:"pending_key,omitempty"`
	LastError    string                       `json:"last_error,omitempty"`
	LastSwitch   string                       `json:"last_switch,omitempty"`
	Precondition string                       `json:"precondition,omitempty"`
	NodeErrors   map[string]string            `json:"node_errors,omitempty"`
	Tracker      map[string]llmroute.KeyState `json:"tracker,omitempty"`
}

// Status is the read projection the route API serves.
func (m *routeManager) Status() RouteRunState {
	m.mu.Lock()
	defer m.mu.Unlock()
	errs := make(map[string]string, len(m.nodeErrors))
	for k, v := range m.nodeErrors {
		errs[k] = v
	}
	return RouteRunState{
		AppliedKey:   m.applied,
		Dormant:      m.dormant,
		PendingKey:   m.pending,
		LastError:    m.lastErr,
		LastSwitch:   m.lastSwitch,
		Precondition: m.precondition,
		NodeErrors:   errs,
		Tracker:      m.tracker.Snapshot(),
	}
}

// matchEffectiveKey finds the usable chain key whose projection equals the
// effective connection, or "". Comparison covers the six projected fields; the
// base URLs are normalised the way every saved model is.
func matchEffectiveKey(r settings.Route, eff settings.Model) string {
	want := eff
	want.BaseURL = modelclient.NormalizeOpenCodeBase(eff.BaseURL)
	for _, id := range r.UsableKeyIDs() {
		got, err := r.Project(id)
		if err != nil {
			continue
		}
		got.BaseURL = modelclient.NormalizeOpenCodeBase(got.BaseURL)
		if got == want {
			return id
		}
	}
	return ""
}

// sameBinding compares the fields a node's agent status can report. Windows
// and caps are CLI-explicit on the Hub and never change online.
func sameBinding(a, b settings.Model) bool {
	return strings.EqualFold(strings.TrimSpace(a.Provider), strings.TrimSpace(b.Provider)) &&
		strings.TrimSpace(a.Model) == strings.TrimSpace(b.Model)
}

func errText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 240 {
		return s[:240] + "…"
	}
	return s
}
