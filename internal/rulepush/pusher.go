// Package rulepush carries a new rule library revision to every node.
//
// The order is fixed: content first, then trigger. Content is the node face
// (nodesync Coordinator.PushRules: the node fetches the archive, checks its
// .revision and swaps the library directory). The trigger is one shared
// configuration push over the Hub's ConfigService (UpdateConfig) with the
// revision and a fresh nonce: the Hub broadcasts it to every connected scan;
// a scan whose only change is the rule section reloads its engines in place
// (cyber-harness pkg/config/rules.go, FORK.md patch 46) and keeps its
// sessions. A node that was offline gets its content when it comes back, and
// the trigger is sent again; the nonce differs on every push because the Hub
// does not broadcast an unchanged document.
//
// Each node's last outcome (content ok / failed / pending, reload ok /
// failed / pending) is kept for the console and the log; a failure is never
// hidden behind a success on another node.
package rulepush

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"sort"
	"sync"
	"time"

	"github.com/c1ayooo/4zrcin/internal/aop"
	"github.com/c1ayooo/4zrcin/internal/nodesync"
	"github.com/c1ayooo/4zrcin/internal/rules"
)

// Outcome states of one node's sync. Content pending means the node has not
// taken the revision yet (offline, or the wait ran out and the next
// reconcile retries); reload pending means the content is on the node and
// the broadcast's verdict has not been read yet.
const (
	StateOK      = "ok"
	StateFailed  = "failed"
	StatePending = "pending"
)

// NodeOutcome is what happened at one node for the latest revision.
type NodeOutcome struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Revision  string    `json:"revision"`
	Content   string    `json:"content"`
	Reload    string    `json:"reload"`
	Error     string    `json:"error,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Status is the pusher's view for the console: the revision it is on, when
// it last triggered, and each node's outcome.
type Status struct {
	Revision     string        `json:"revision"`
	TriggeredAt  time.Time     `json:"triggered_at,omitempty"`
	TriggerError string        `json:"trigger_error,omitempty"`
	Nodes        []NodeOutcome `json:"nodes"`
}

// Pusher sends the rule library's revision to the nodes and records what
// each node answered.
type Pusher struct {
	Rules    *rules.Store
	Registry *nodesync.Registry
	Coord    *nodesync.Coordinator
	Queue    *nodesync.Queue
	// Host returns the Hub's management endpoint and token for config pushes
	// and the agent list. Empty means the local host is not available right
	// now; the trigger is retried on the next reconcile.
	Host func() (endpoint, token string)
	Logf func(string, ...any)

	// ContentWait bounds one node's content delivery; ReloadWait bounds the
	// wait for the reload verdict after a trigger; OnlineWithin is how
	// recently a node must have polled for commands to be called online;
	// ReconcileEvery is how often offline nodes are looked at again.
	ContentWait    time.Duration
	ReloadWait     time.Duration
	OnlineWithin   time.Duration
	ReconcileEvery time.Duration
	Poll           time.Duration

	syncMu sync.Mutex // one Sync at a time
	wake   chan struct{}

	mu          sync.Mutex
	revision    string
	needTrigger bool
	triggeredAt time.Time
	triggerErr  string
	pending     map[string]bool // content ok, waiting for the reload verdict
	outcomes    map[string]*NodeOutcome
}

// New builds a pusher over one instance's pieces. Caller sets the timing
// fields if the defaults are not wanted, then registers OnChange with the
// rules store and runs Run in a goroutine.
func New(lib *rules.Store, reg *nodesync.Registry, coord *nodesync.Coordinator, q *nodesync.Queue, host func() (string, string), logf func(string, ...any)) *Pusher {
	if logf == nil {
		logf = log.Printf
	}
	return &Pusher{
		Rules: lib, Registry: reg, Coord: coord, Queue: q, Host: host, Logf: logf,
		ContentWait: 5 * time.Minute, ReloadWait: 12 * time.Second, OnlineWithin: 90 * time.Second,
		ReconcileEvery: 15 * time.Second, Poll: 250 * time.Millisecond,
		wake:     make(chan struct{}, 1),
		pending:  map[string]bool{},
		outcomes: map[string]*NodeOutcome{},
	}
}

// OnChange is the rules store's change callback: wake the loop. It never
// blocks the store write.
func (p *Pusher) OnChange(string) {
	if p == nil {
		return
	}
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Run syncs whenever the library changed or on the reconcile ticker, until
// ctx ends.
func (p *Pusher) Run(ctx context.Context) {
	if p == nil || p.Rules == nil {
		return
	}
	// Start at the library's current revision: the scans that are running
	// already loaded it, so a process start is not a change.
	if rev, err := p.Rules.Revision(); err == nil {
		p.mu.Lock()
		if p.revision == "" {
			p.revision = rev
		}
		p.mu.Unlock()
	}
	every := p.ReconcileEvery
	if every <= 0 {
		every = 15 * time.Second
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.wake:
			p.Sync(ctx)
		case <-t.C:
			p.Sync(ctx)
		}
	}
}

func (p *Pusher) logf(format string, args ...any) {
	if p.Logf != nil {
		p.Logf(format, args...)
	}
}

// Sync runs one round: bring online nodes to the library's current revision,
// trigger a reload if anything new needs one, and read the reload verdicts.
func (p *Pusher) Sync(ctx context.Context) {
	if p == nil || p.Rules == nil {
		return
	}
	p.syncMu.Lock()
	defer p.syncMu.Unlock()
	rev, err := p.Rules.Revision()
	if err != nil || rev == "" {
		if err != nil {
			p.logf("rulepush: 读取规则版本失败：%v", err)
		}
		return
	}
	p.mu.Lock()
	if p.revision != rev {
		if p.revision != "" {
			p.needTrigger = true
			p.pending = map[string]bool{}
			p.triggeredAt = time.Time{}
			p.triggerErr = ""
		}
		p.revision = rev
	}
	p.mu.Unlock()

	// Content first: every online node that does not have the revision yet
	// takes it before any trigger is sent.
	nodes := []*nodesync.Node{}
	if p.Registry != nil {
		nodes = p.Registry.List()
	}
	var wg sync.WaitGroup
	for _, n := range nodes {
		if p.hasContent(n, rev) {
			continue
		}
		if !p.online(n.ID) {
			p.setOutcome(n, NodeOutcome{Revision: rev, Content: StatePending, Reload: StatePending, Error: "节点不在线，重连后补发"})
			continue
		}
		wg.Add(1)
		go func(n *nodesync.Node) {
			defer wg.Done()
			p.pushContent(ctx, n, rev)
		}(n)
	}
	wg.Wait()

	// Then the trigger, once per thing that needs one.
	p.mu.Lock()
	need := p.needTrigger
	p.mu.Unlock()
	if need {
		p.trigger(ctx, rev)
	}
	p.pollReload(ctx)
}

// hasContent says whether the node already has rev: either this pusher
// delivered it, or the node's heartbeat reports it.
func (p *Pusher) hasContent(n *nodesync.Node, rev string) bool {
	p.mu.Lock()
	out := p.outcomes[n.ID]
	ok := out != nil && out.Revision == rev && out.Content == StateOK
	p.mu.Unlock()
	return ok || n.RulesRevision == rev
}

// online says whether the node has asked for commands recently.
func (p *Pusher) online(id string) bool {
	if p.Queue == nil {
		return false
	}
	within := p.OnlineWithin
	if within <= 0 {
		within = 90 * time.Second
	}
	seen := p.Queue.Seen(id)
	return !seen.IsZero() && time.Since(seen) <= within
}

func (p *Pusher) pushContent(ctx context.Context, n *nodesync.Node, rev string) {
	wait := p.ContentWait
	if wait <= 0 {
		wait = 5 * time.Minute
	}
	cctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	if err := p.Coord.PushRules(cctx, n.ID, rev); err != nil {
		p.setOutcome(n, NodeOutcome{Revision: rev, Content: StateFailed, Reload: StatePending, Error: err.Error()})
		p.logf("rulepush: 节点 %s 规则内容到 %s 失败：%v", n.ID, short(rev), err)
		return
	}
	p.setOutcome(n, NodeOutcome{Revision: rev, Content: StateOK, Reload: StatePending})
	p.mu.Lock()
	p.needTrigger = true
	p.mu.Unlock()
	p.logf("rulepush: 节点 %s 规则内容已到 %s", n.ID, short(rev))
}

// trigger pushes the rule section once, with a fresh nonce, and queues the
// nodes whose content is at rev for a reload verdict.
func (p *Pusher) trigger(ctx context.Context, rev string) {
	if p.Host == nil {
		p.setTriggerError(errors.New("没有可用的宿主管理端点"))
		return
	}
	endpoint, token := p.Host()
	if endpoint == "" || token == "" {
		p.setTriggerError(errors.New("本机宿主不在线，触发下次重试"))
		return
	}
	nonce := newNonce()
	document := map[string]any{"extensions": map[string]any{
		"rules": map[string]any{"rules_revision": rev, "rules_nonce": nonce},
	}}
	tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if _, err := aop.New(endpoint, token).UpdateConfig(tctx, document); err != nil {
		p.setTriggerError(fmt.Errorf("宿主拒绝规则触发：%w", err))
		p.logf("rulepush: 触发重载 %s 失败：%v", short(rev), err)
		return
	}
	p.mu.Lock()
	p.needTrigger = false
	p.triggeredAt = time.Now().UTC()
	p.triggerErr = ""
	p.pending = map[string]bool{}
	for id, out := range p.outcomes {
		if out.Revision == rev && out.Content == StateOK {
			p.pending[id] = true
			out.Reload = StatePending
			out.Error = ""
		}
	}
	p.mu.Unlock()
	p.logf("rulepush: 已触发节点重载 %s（%d 个节点在等结果）", short(rev), func() int {
		p.mu.Lock()
		defer p.mu.Unlock()
		return len(p.pending)
	}())
	p.pollReload(ctx)
}

func (p *Pusher) setTriggerError(err error) {
	p.mu.Lock()
	p.triggerErr = err.Error()
	p.mu.Unlock()
	p.logf("rulepush: %v", err)
}

// pollReload reads the Hub's agent list and records each pending node's
// verdict. A node that is absent from the list, or still connected with no
// config error, is read as ok only after the wait has passed: the verdict
// is the node's ConfigError, and a node that has not yet received the
// broadcast has not reported anything either.
func (p *Pusher) pollReload(ctx context.Context) {
	p.mu.Lock()
	ids := make([]string, 0, len(p.pending))
	for id := range p.pending {
		ids = append(ids, id)
	}
	p.mu.Unlock()
	if len(ids) == 0 || p.Host == nil {
		return
	}
	endpoint, token := p.Host()
	if endpoint == "" || token == "" {
		return
	}
	wait := p.ReloadWait
	if wait <= 0 {
		wait = 12 * time.Second
	}
	poll := p.Poll
	if poll <= 0 {
		poll = 250 * time.Millisecond
	}
	deadline := time.Now().Add(wait)
	client := aop.New(endpoint, token)
	// nodes that simply are not connected to the Hub: absence is only a
	// verdict once the deadline passes.
	absent := map[string]bool{}
	for {
		wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		agents, err := client.Agents(wctx)
		cancel()
		if err == nil {
			p.mu.Lock()
			for _, id := range ids {
				if _, done := p.pending[id]; !done {
					continue
				}
				ag, found := aop.Find(agents, id)
				switch {
				case !found:
					absent[id] = true
				case ag.ConfigError != "":
					p.finishReload(id, StateFailed, ag.ConfigError)
				default:
					p.finishReload(id, StateOK, "")
				}
			}
			p.mu.Unlock()
		}
		p.mu.Lock()
		left := 0
		for _, id := range ids {
			if _, done := p.pending[id]; done {
				left++
			}
		}
		p.mu.Unlock()
		if left == 0 || time.Now().After(deadline) {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(poll):
		}
	}
	// Whatever is still pending: a node absent from the Hub list has not
	// reported; leave it pending for the next reconcile, and name why.
	p.mu.Lock()
	for _, id := range ids {
		if _, done := p.pending[id]; !done {
			continue
		}
		out := p.outcomes[id]
		if out == nil {
			delete(p.pending, id)
			continue
		}
		if absent[id] {
			out.Reload = StatePending
			out.Error = "节点没有连到 Hub，重载结果未确认"
		}
	}
	p.mu.Unlock()
}

// finishReload records a verdict. Caller holds p.mu.
func (p *Pusher) finishReload(id, state, reason string) {
	out := p.outcomes[id]
	delete(p.pending, id)
	if out == nil {
		return
	}
	out.Reload = state
	out.Error = reason
	out.UpdatedAt = time.Now().UTC()
	if state == StateFailed {
		p.logf("rulepush: 节点 %s 重载失败：%s", id, reason)
	} else {
		p.logf("rulepush: 节点 %s 已重载规则 %s", id, short(out.Revision))
	}
}

func (p *Pusher) setOutcome(n *nodesync.Node, out NodeOutcome) {
	out.ID, out.Name = n.ID, n.Name
	out.UpdatedAt = time.Now().UTC()
	p.mu.Lock()
	p.outcomes[n.ID] = &out
	p.mu.Unlock()
}

// Status returns the pusher's current view. The node list is ordered by
// node id so the console does not flicker.
func (p *Pusher) Status() Status {
	if p == nil {
		return Status{}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	st := Status{Revision: p.revision, TriggeredAt: p.triggeredAt, TriggerError: p.triggerErr}
	for _, out := range p.outcomes {
		cp := *out
		if p.pending[out.ID] {
			cp.Reload = StatePending
		}
		st.Nodes = append(st.Nodes, cp)
	}
	sort.Slice(st.Nodes, func(i, j int) bool { return st.Nodes[i].ID < st.Nodes[j].ID })
	return st
}

func newNonce() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

func short(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}
