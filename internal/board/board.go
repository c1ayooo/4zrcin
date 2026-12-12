// Package board builds the decider's fixed-shape view of the engagement.
//
// The board's output is bounded: counts plus a bounded top-N. Depth comes
// from explicit queries (see /api/facts, /api/evidence), never from stuffing
// the whole graph into a prompt. This is what replaces Tessera's hot/cold
// projection budgets.
package board

import (
	"net"
	"sort"
	"strings"
	"time"

	"github.com/c1ayooo/4zrcin/internal/model"
	"github.com/c1ayooo/4zrcin/internal/store"
)

type View struct {
	ContentHash string `json:"-"`
	// Supervision retains all live intent pulses before the presentation top-N.
	Supervision []RunPulse `json:"-"`
	GeneratedAt time.Time  `json:"generated_at"`
	// Revision is the ledger's durable-write counter. It is not part of the
	// console's board (json:"-"), only of the wake-up digest: counts cannot see
	// a fact's title/doc/summary being rewritten, or a row edited after it fell
	// out of the top-N, so the digest asks the store "has anything been written"
	// instead of inferring it from the shape (D79). See store.Revision.
	Revision uint64    `json:"-"`
	Intents  Counts    `json:"intents"`
	Facts    FactStats `json:"facts"`
	Evidence int       `json:"evidence"`
	Runs     RunCounts `json:"runs"`
	Goals    GoalStats `json:"goals"`
	Open     []Item    `json:"open_intents"`
	// Stopped are pending directions that carry stop fields: someone stopped
	// them, or their last run failed. They stay visible (the work still
	// exists) but the scheduler skips them until an explicit run/retry/
	// continue clears the stop.
	Stopped []Item `json:"stopped_intents,omitempty"`
	// Waiting are directions whose turn yielded for an external result or a
	// human action. They are not
	// in Open (nothing should dispatch them) but the commander still needs to
	// see what the project is blocked on.
	Waiting     []Item `json:"waiting_intents,omitempty"`
	Running     []Item `json:"running_intents"`
	RecentFacts []Item `json:"recent_facts"`
	// Done is titles only: the decider needs to know what has already been
	// covered, not the details of it.
	Done []string `json:"done_intents"`
	// Frontier is the graph as memory: each open direction names the facts it is
	// built on and which of them no longer stand. Blocked_on is an annotation
	// for the decider's judgement, not a dispatch refusal.
	Frontier []FrontierItem `json:"frontier,omitempty"`
	// HotFacts is the supply side of the swarm read model: facts ranked by
	// attention, unconsumed first. It is a planning hint for the commander, not
	// a queue — nothing starts because a fact is on this list (docs/07 §3.4).
	HotFacts []FactHeat `json:"hot_facts,omitempty"`
	// Ports is what the ledger observed: which hosts hold a service fact on a
	// given port. It is an aggregate, not a family judgment — two hosts on the
	// same port are not necessarily one product, and one product may sit on
	// several ports. Deciding that is the decider's job, from facts (D54).
	Ports []PortGroup `json:"ports,omitempty"`
	// Coverage is the known-host map: which hosts the ledger has seen, how many
	// services, when, and whether any open/running direction mentions them. It
	// is derived from facts, not from the scope text: the program does not
	// parse scope (D59), it only shows what was actually observed.
	Coverage []CoverageItem `json:"coverage,omitempty"`
	// Playbooks is the size of the project's knowledge table, never its text.
	// It is not a fact count: a playbook is not a finding, is never verified
	// and never enters a report (D70). Candidates are shown because the
	// commander is the only one who can dedupe or promote them.
	Playbooks PlaybookStats `json:"playbooks"`
	// Redispatch counts starts beyond a direction's first attempt: retries,
	// wake/steer resumes and post-handoff generations. It is "the taskbook was
	// sent again" made observable, and unlike a bare run count it does not
	// inflate on purpose runs (verifier/report), which never claim an intent.
	Redispatch RedispatchStats `json:"redispatch"`
	// IngestPending lists recent intent runs whose handoff settlement did not
	// commit. It is separate from the run's own outcome: a done run can still
	// owe facts/evidence, and the operator needs the declaration IDs and byte
	// spans to repair the batch without rerunning the executor.
	IngestPending []IngestPendingItem `json:"ingest_pending,omitempty"`
	// PromptDigest is set only on the commander round prompt's copy of the view
	// (ForPrompt). It labels the lists above as bounded top-N digests and gives
	// the complete enumeration entries, so a model cannot read a 20-row list as
	// the whole ledger. Build leaves it nil: the API/console board keeps its
	// exact existing shape.
	PromptDigest *PromptDigest `json:"prompt_digest,omitempty"`
}

// IngestPendingItem is one run with an incomplete handoff settlement.
type IngestPendingItem struct {
	Run      string    `json:"run"`
	IntentID string    `json:"intent_id,omitempty"`
	At       time.Time `json:"at"`
	// Status is settled/partial/unavailable from the run's own settlement.
	Status string `json:"status"`
	// Persisted/Declared count declarations (facts + playbooks), not evidence
	// objects: the board's X/Y must not exceed 1:1 because one fact preserved
	// two files.
	// Persisted is the number of persisted declarations; Pending locates the rest.
	Persisted int                        `json:"persisted"`
	Declared  int                        `json:"declared"`
	Pending   []model.PendingDeclaration `json:"pending,omitempty"`
	Reasons   []string                   `json:"reasons,omitempty"`
}

// RedispatchStats is how much re-dispatch a project has paid for. Directions
// counts intents that needed at least one re-dispatch; Total sums the extra
// attempts across them (Attempts-1, since the first attempt is not a resend).
type RedispatchStats struct {
	Total      int `json:"total"`
	Directions int `json:"directions"`
}

// PlaybookStats is how much reusable knowledge the project has accumulated.
// Confirmed counts the derived label (sources verified and evidenced), not the
// writer's declaration, so it always matches the playbook list's rows.
type PlaybookStats struct {
	Archived   int `json:"archived,omitempty"`
	Total      int `json:"total"`
	Confirmed  int `json:"confirmed"`
	Candidates int `json:"candidates"`
	Retired    int `json:"retired,omitempty"`
}

// FrontierItem is one open direction plus how its mounted facts stand.
type FrontierItem struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Status is pending: the frontier is the queued working view, and a
	// direction carrying stop fields is shown with Ready false — it needs an
	// explicit run/retry, not the auto-dispatcher.
	Status string `json:"status,omitempty"`
	// Ready only says the direction itself can start: it carries no stop
	// fields. It says nothing about the facts the direction is built on;
	// Blocked_on names those, and dispatch does not refuse on them.
	Ready   bool     `json:"ready"`
	Blocked []string `json:"blocked_on,omitempty"`
	// Prerequisites is how many from_fact_ids the direction names. NoPremise
	// marks a direction that was created without any recorded premise: legal for
	// a first authorized reconnaissance, but the commander should see it instead
	// of discovering later that the graph has no causal edge there.
	Prerequisites int  `json:"prerequisites"`
	NoPremise     bool `json:"no_premise,omitempty"`
	// PremiseChanged lists premises whose claim version differs from the
	// snapshot taken when the direction was created. It is a judgement input
	// ("re-read that fact before relying on it"), never an automatic block.
	PremiseChanged []string `json:"premise_changed,omitempty"`
	// Independent is true when this direction can start beside whatever is
	// already running: it is ready, no mounted fact is missing or withdrawn,
	// and none of its premises comes from a direction that is still running.
	// It is the "what can I start in parallel now" flag for the commander, not
	// an admission rule — dispatch still runs its ordinary checks.
	Independent bool `json:"independent,omitempty"`
	// Descendants is the number of open descendant directions. It makes a
	// parent direction's real weight visible without pulling the whole tree.
	// LastStop and Declared summarise the previous attempt: what the harness
	// said (completed / canceled / error) and how many facts it declared. They
	// are what the evidence ladder keys on — not the attempt count.
	LastStop string `json:"last_stop,omitempty"`
	Declared int    `json:"last_declared,omitempty"`
	// EvalPass / EvalReason / EvalRounds / EvalMaxRounds are the last verdict
	// the previous run received, copied from model.Run so the commander sees the
	// acceptance gap without a second run-API call. EvalPass stays a pointer:
	// nil means "no verdict" (no eval, or the harness never reported eval_end),
	// never "failed".
	EvalPass      *bool  `json:"eval_pass,omitempty"`
	EvalReason    string `json:"eval_reason,omitempty"`
	EvalRounds    int    `json:"eval_rounds,omitempty"`
	EvalMaxRounds int    `json:"eval_max_rounds,omitempty"`
	// Acceptance is the intent's acceptance manifest with each member's
	// current ledger-derived status. It is a judgement signal, not a gate.
	Acceptance *model.Acceptance `json:"acceptance,omitempty"`
	// Heat is the read-time attention weight of this direction: how hot its
	// mounted facts are, whether new facts woke it, and what penalties the
	// ledger shows. It orders the frontier; it is never an admission rule, and
	// a cold direction stays dispatchable by explicit choice (docs/07 §3).
	Heat *Heat `json:"heat,omitempty"`
	// WokenBy names facts recorded after this direction was created that
	// landed on its declared interest or a shared entity. It is "new
	// information, re-read before starting", not a block.
	WokenBy []string `json:"woken_by,omitempty"`
	// SharedPremise names other open directions built on the same from-facts.
	// Duplicate-looking work is visible here so the commander can merge or
	// re-aim it; dispatch does not refuse it.
	SharedPremise []string `json:"shared_premise,omitempty"`
}

// PortGroup is one port and the hosts that have a service fact on it. The
// members are the service titles, kept as the raw observation.
type PortGroup struct {
	Port    string   `json:"port"`
	Hosts   []string `json:"hosts"`
	Members []string `json:"members"`
}

// CoverageItem is one host the ledger has observed. Open/Running are derived
// from intent text mentioning the host, not from a target assignment: the
// program does not decide what a run is aimed at (D58/D59).
type CoverageItem struct {
	Host     string    `json:"host"`
	Services int       `json:"services,omitempty"`
	LastSeen time.Time `json:"last_seen"`
	// LastIntent is the intent that produced the most recent fact for this host.
	LastIntent string `json:"last_intent,omitempty"`
	// Open means a pending direction mentions it; Running means a live run
	// does. Neither is a lease.
	Open    bool `json:"open,omitempty"`
	Running bool `json:"running,omitempty"`
}

type Counts struct {
	Total   int `json:"total"`
	Pending int `json:"pending"`
	// Stopped counts pending directions that carry stop fields: someone
	// stopped them, or their last run failed. They wait for a decision, so
	// they are a subset of Pending, not separate work.
	Stopped int `json:"stopped,omitempty"`
	Running int `json:"running"`
	Waiting int `json:"waiting,omitempty"`
	Done    int `json:"done"`
	Parked  int `json:"parked"`
}

type FactStats struct {
	Total        int `json:"total"`
	WithEvidence int `json:"with_evidence"`
	// WithRefs counts facts that cited something the ledger cannot open (a url,
	// an artifact, a file that is gone). They are not evidence, but the
	// distinction matters to the decider: "cited but unbacked" is a candidate
	// for one capture run, "no citation at all" usually is not (D44).
	WithRefs int `json:"with_refs,omitempty"`
	// Withdrawn counts rows that were withdrawn: audit material, not work. It is
	// part of the digest so the decider sees that the usable fact base shrank.
	Withdrawn int            `json:"withdrawn,omitempty"`
	Notes     int            `json:"notes"`
	ByKind    map[string]int `json:"by_kind"`
	ByOrigin  map[string]int `json:"by_origin"`
}

type RunCounts struct {
	Total    int `json:"total"`
	Running  int `json:"running"`
	Done     int `json:"done"`
	Failed   int `json:"failed"`
	Canceled int `json:"canceled"`
}

// GoalStats keeps unmet goals visible: the decider's first question is "is the
// goal satisfied", and answering it needs the goal id it may name in a
// `complete`, not just a count.
type GoalStats struct {
	NeedsReview []GoalItem `json:"needs_review,omitempty"`
	Total       int        `json:"total"`
	Closed      int        `json:"closed,omitempty"`
	Met         int        `json:"met"`
	Open        []GoalItem `json:"open"`
}

// GoalItem is one unmet goal: the id is what a complete action names, Start is
// where the operator said this goal begins, and Statement is the falsifiable
// end state the model must judge against observations.
type GoalItem struct {
	ChangedFacts []string `json:"changed_facts,omitempty"`
	ID           string   `json:"id"`
	Statement    string   `json:"statement"`
	Start        string   `json:"start,omitempty"`
	// Legacy quantified criterion from older consoles; new goals have no
	// quantified target, but existing ledgers still carry one.
	Quantified string `json:"quantified_target,omitempty"`
}

// Item is the L1/L2 projection row: identity, label, gist. Never a full doc.
type Item struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Summary string `json:"summary,omitempty"`
	// Status is the intent state for direction items; fact items leave it empty
	// (a fact has no state beyond its withdrawal flag).
	Status string `json:"status,omitempty"`
	// Withdrawn marks a fact row the author or operator retracted. Withdrawn
	// facts are audit material and are not listed; the field exists for the rows
	// that keep a display state after projection.
	Withdrawn bool   `json:"withdrawn,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Origin    string `json:"origin,omitempty"`
	// SourceRef is the fact's stable external identity (an audit finding, or an
	// IOA event projected from a subagent record). The console uses the "ioa:"
	// prefix to mark facts whose session lives outside the ledger.
	SourceRef string `json:"source_ref,omitempty"`
	Evidence  int    `json:"evidence,omitempty"`
	// Refs is how many citations this fact made that have no bytes. It is not
	// folded into Evidence: the two answer different questions (D44).
	Refs      int       `json:"refs,omitempty"`
	Attempts  int       `json:"attempts,omitempty"`
	IntentID  string    `json:"intent_id,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	// Profile/Tier are read-only history from the retired model-profile layer:
	// a running direction may report the binding an old run froze, and a
	// not-yet-started one may report the profile it asked for. New directions
	// never set either (the external gateway owns routing), so they are always
	// empty here (omitempty).
	Profile string `json:"profile,omitempty"`
	Tier    string `json:"tier,omitempty"`
	// Pulse is attached to running intents only: how long the run has been
	// quiet tells the decider whether it is thinking or stuck (D56).
	Pulse *RunPulse `json:"pulse,omitempty"`
}

// RunPulse is the live heartbeat of one run. IdleSeconds is measured from the
// last executor event (or the run start when there has been none yet).
type RunPulse struct {
	Run           string     `json:"run"`
	StartedAt     time.Time  `json:"started_at"`
	LastEventAt   *time.Time `json:"last_event_at,omitempty"`
	IdleSeconds   int        `json:"idle_seconds"`
	Events        int        `json:"events"`
	DeclaredFacts int        `json:"declared_facts,omitempty"`
	ToolFailures  int        `json:"tool_failures,omitempty"`
	// ContextTokens is the last model call's context size; ContextWindow is the
	// configured budget. Together they are the only honest live "progress" a run
	// has: the harness exposes no completion percentage.
	ContextTokens int `json:"context_tokens,omitempty"`
	ContextWindow int `json:"context_window,omitempty"`
	// State is the last harness status payload (compaction / context budget);
	// empty until the harness reports one.
	State string `json:"state,omitempty"`
	// LastKind / LastTool / LastText are the most recent meaningful event: the
	// one-line glance at what the run is doing. Without them the decider only
	// knows that a run moved, not whether it is exploiting or stuck in a
	// retry loop; the full tail is the run_events tool (D57).
	LastKind string `json:"last_kind,omitempty"`
	LastTool string `json:"last_tool,omitempty"`
	LastText string `json:"last_text,omitempty"`
	// OpenTools is how many tool calls the run has started without a result.
	// A long bash command emits only its start event, so IdleSeconds grows
	// while the run is working: this is the signal that explains the silence
	// without making the reader infer it from target-side file mtimes.
	OpenTools int `json:"open_tools,omitempty"`
}

func pulseOf(r model.Run) *RunPulse {
	last := r.StartedAt
	if r.LastEventAt != nil {
		last = *r.LastEventAt
	}
	idle := int(time.Since(last).Seconds())
	if idle < 0 {
		idle = 0
	}
	return &RunPulse{
		Run:           r.ID,
		StartedAt:     r.StartedAt,
		LastEventAt:   r.LastEventAt,
		IdleSeconds:   idle,
		Events:        r.Events,
		DeclaredFacts: r.DeclaredFacts,
		ToolFailures:  r.ToolFailures,
		ContextTokens: r.ContextTokens,
		ContextWindow: r.ContextWindow,
		State:         r.LastState,
		LastKind:      r.LastEventKind,
		LastTool:      r.LastEventTool,
		LastText:      r.LastEventText,
		OpenTools:     len(r.OpenToolCalls),
	}
}

// HasIdleRun reports whether a running intent has been quiet for at least d.
// It is why a stalled decider still wakes up: silence from a live run is a
// signal, unlike an unchanged board with nothing running.
func (v View) HasIdleRun(d time.Duration) bool {
	for _, it := range v.Running {
		if it.Pulse != nil && time.Duration(it.Pulse.IdleSeconds)*time.Second >= d {
			return true
		}
	}
	return false
}

// PromptSummaryRunes is the one-line budget for a free-text summary in the
// commander's round prompt. The ledger's summaries are model-written and can be
// pages long; the prompt carries the gist, and the full text stays behind the
// fact/intent API (docs/17 §3.1: title → summary → doc, the doc never rides a
// prompt). The commander sees a compact board and reads details on demand.
const PromptSummaryRunes = 240

// ForPrompt returns the summary-layer copy of the view for the commander's round
// prompt: same shape, counts and ids, but the prose fields are clipped. The API
// and the console keep serving the untouched View, so what the operator reads is
// still complete; slots are copied per item so the input view is not mutated.
func ForPrompt(v View) View {
	out := ForSession(v)
	out.Open = promptItems(v.Open)
	out.Stopped = promptItems(v.Stopped)
	out.Waiting = promptItems(v.Waiting)
	out.Running = promptItems(v.Running)
	out.Frontier = promptFrontier(v.Frontier)
	out.HotFacts = promptHotFacts(v.HotFacts, PromptHotFactsCap)
	// Coverage is stripped for sessions, but the commander is the one who plans
	// against it: a host the ledger has seen with no open/running direction is
	// the closest thing to a blind spot the program can show (it does not parse
	// scope, D59). Restore a bounded, most-recent slice so the round prompt sees
	// where work exists but nothing is aimed — an orientation signal, not a gate.
	out.Coverage = promptCoverage(v.Coverage, PromptCoverageCap)
	out.PromptDigest = promptDigest(out)
	return out
}

// PromptCoverageCap bounds how many observed hosts the commander prompt carries.
// The full list stays on the API/console board; the prompt takes the most
// recently seen, which is where an unaimed host is most likely to be.
const PromptCoverageCap = 10

// PromptHotFactsCap bounds the hot-fact supply list. It is a digest of the
// ledger's most attractive facts, not an inventory; the facts API enumerates.
const PromptHotFactsCap = 10

func promptCoverage(items []CoverageItem, n int) []CoverageItem {
	if len(items) == 0 {
		return nil
	}
	out := make([]CoverageItem, len(items))
	copy(out, items)
	sort.SliceStable(out, func(i, j int) bool { return out[i].LastSeen.After(out[j].LastSeen) })
	if n > 0 && len(out) > n {
		out = out[:n]
	}
	return out
}

// ForSession projects the fact-derived fields a session may read. Active
// non-note rows keep their text; note rows are redacted because a clue is
// reference material, not a conclusion. Coverage and ports aggregate the
// operator's whole ledger and are omitted for sessions.
func ForSession(v View) View {
	v.RecentFacts = decisionFacts(v.RecentFacts)
	v.Coverage, v.Ports = nil, nil
	// HotFacts is the commander's planning supply. An executor reads the ledger
	// itself; a ranked shortlist in its context would read as a work queue.
	v.HotFacts = nil
	for i := range v.IngestPending {
		pending := append([]model.PendingDeclaration(nil), v.IngestPending[i].Pending...)
		for j := range pending {
			pending[j].Title = ""
			pending[j].Reasons = append([]string(nil), pending[j].Reasons...)
		}
		v.IngestPending[i].Pending = pending
	}
	return v
}

func decisionFacts(items []Item) []Item {
	if len(items) == 0 {
		return items
	}
	out := make([]Item, len(items))
	for i, it := range items {
		if it.Kind != "note" {
			it.Summary = promptClip(it.Summary, PromptSummaryRunes)
		} else {
			it = Item{ID: it.ID, Kind: it.Kind, Summary: "线索：内容不进入决策上下文"}
		}
		out[i] = it
	}
	return out
}

func promptItems(items []Item) []Item {
	if len(items) == 0 {
		return items
	}
	out := make([]Item, len(items))
	for i, it := range items {
		it.Summary = promptClip(it.Summary, PromptSummaryRunes)
		out[i] = it
	}
	return out
}

// waitsOnLiveProducer reports whether a mounted fact comes from a direction
// that is still running. The fact already exists (creation requires it), so
// this is not a block: starting now is legal, but the premise may still grow,
// and the commander should see which queued direction would run beside a live
// producer rather than discover it after two runs disagree.
func waitsOnLiveProducer(in model.Intent, facts map[string]model.Fact, status map[string]string) bool {
	for _, id := range in.FromFactIDs {
		if f, ok := facts[id]; ok && status[f.IntentID] == model.StatusRunning {
			return true
		}
	}
	return false
}

// IndependentFor reports whether one queued direction is independent of live
// work, by the same rule the frontier uses. It is the admission predicate for
// an executor's dispatch: a direction is eligible only when it is pending,
// carries no stop fields, all mounted facts stand, and no mounted fact is
// still being produced by a running direction. The rule is a dispatch
// restriction, not a judgement about whether the work is worth doing.
func IndependentFor(db store.DB, in model.Intent) bool {
	if in.Status != model.StatusPending || in.StoppedBy != "" || in.StoppedReason != "" || in.Wait != nil {
		return false
	}
	facts := make(map[string]model.Fact, len(db.Facts))
	for _, f := range db.Facts {
		facts[f.ID] = f
	}
	status := make(map[string]string, len(db.Intents))
	for _, i := range db.Intents {
		status[i.ID] = i.Status
	}
	for _, id := range in.FromFactIDs {
		f, ok := facts[id]
		if !ok || f.Withdrawn() {
			return false
		}
	}
	return !waitsOnLiveProducer(in, facts, status)
}

// promptFrontier copies each frontier item and clips the verdict reason to the
// same one-line budget as the other prompt prose. The API/console view keeps
// the full reason; the copy exists so clipping never mutates the input view.
func promptFrontier(items []FrontierItem) []FrontierItem {
	if len(items) == 0 {
		return items
	}
	out := make([]FrontierItem, len(items))
	copy(out, items)
	for i := range out {
		out[i].EvalReason = promptClip(out[i].EvalReason, PromptSummaryRunes)
		// Heat and its Why slice are deep-copied: the prompt copy must not
		// share mutable slices with the console view.
		if h := out[i].Heat; h != nil {
			ch := &Heat{Score: h.Score, Why: append([]string(nil), h.Why...)}
			out[i].Heat = ch
		}
		out[i].WokenBy = append([]string(nil), out[i].WokenBy...)
		out[i].SharedPremise = append([]string(nil), out[i].SharedPremise...)
		// Acceptance members are copied, not shared: clip the authored prose to
		// the same summary budget, but keep ID and status complete. A status is
		// a count-like signal the decider reads verbatim; clipping it would make
		// "result" and "no_evidence" look alike.
		if a := out[i].Acceptance; a != nil {
			ca := &model.Acceptance{Mode: a.Mode, Criteria: make([]model.AcceptanceCriterion, len(a.Criteria))}
			for j, c := range a.Criteria {
				ca.Criteria[j] = model.AcceptanceCriterion{
					ID: c.ID, Status: c.Status,
					Text:         promptClip(c.Text, PromptSummaryRunes),
					Note:         promptClip(c.Note, PromptSummaryRunes),
					EvidenceRefs: c.EvidenceRefs,
				}
			}
			out[i].Acceptance = ca
		}
	}
	return out
}

func promptClip(s string, n int) string {
	r := []rune(s)
	if n <= 0 || len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func Build(s *store.Store, limit int) View {
	return BuildFromDB(s.Snapshot(), limit)
}

// BuildFromDB builds the same view from a ledger clone a caller already froze.
// A report's snapshot, source digest and validation must all describe one input
// moment; a second Snapshot() would be "the same view, one transaction later" —
// exactly the race the one-freeze path exists to close.
//
// A clone from Store.PreparePurposeInput carries the ledger's content-revision
// watermark on Memory rather than DB.ContentHash (Snapshot lifts it for its
// callers), so lift it the same way here. Without this a report would store a
// count-based fingerprint while the report list compares the content watermark,
// and every fresh report would read as stale the moment it was listed.
func BuildFromDB(db store.DB, limit int) View {
	if limit <= 0 {
		limit = 20
	}
	if db.ContentHash == "" && db.Memory != nil {
		db.ContentHash = db.Memory.ContentHash
	}
	factsByID := make(map[string]model.Fact, len(db.Facts))
	for _, f := range db.Facts {
		factsByID[f.ID] = f
	}
	evidenceByID := make(map[string]model.Evidence, len(db.Evidence))
	for _, e := range db.Evidence {
		evidenceByID[e.ID] = e
	}
	runsByID := make(map[string]model.Run, len(db.Runs))
	for _, r := range db.Runs {
		runsByID[r.ID] = r
	}
	intentStatusByID := make(map[string]string, len(db.Intents))
	for _, in := range db.Intents {
		intentStatusByID[in.ID] = in.Status
	}
	now := time.Now()
	v := View{
		ContentHash: db.ContentHash,
		GeneratedAt: now,
		Revision:    db.ReadRevision,
		Facts:       FactStats{ByKind: map[string]int{}, ByOrigin: map[string]int{}},
		Goals:       GoalStats{Open: []GoalItem{}},
		Open:        []Item{},
		Stopped:     []Item{},
		Waiting:     []Item{},
		Running:     []Item{},
		RecentFacts: []Item{},
		Done:        []string{},
		Frontier:    []FrontierItem{},
		Ports:       []PortGroup{},
		Coverage:    []CoverageItem{},
	}
	// An incomplete settlement is a delivery state, not a run outcome: keep it
	// separate from the intent lists and bounded like every other board digest.
	settlementRuns := append([]model.Run(nil), db.Runs...)
	sort.SliceStable(settlementRuns, func(i, j int) bool { return settlementRuns[i].StartedAt.After(settlementRuns[j].StartedAt) })
	for _, r := range settlementRuns {
		if r.Purpose != "" || r.Ingest == nil || r.Ingest.Committed {
			continue
		}
		if len(v.IngestPending) >= 5 {
			break
		}
		v.IngestPending = append(v.IngestPending, IngestPendingItem{
			Run:       r.ID,
			IntentID:  r.IntentID,
			At:        r.StartedAt,
			Status:    r.Ingest.Status,
			Persisted: r.Ingest.PersistedFacts + r.Ingest.PersistedPlaybooks,
			Declared:  r.Ingest.Declared,
			Pending:   append([]model.PendingDeclaration(nil), r.Ingest.Pending...),
			Reasons:   append([]string(nil), r.Ingest.Reasons...),
		})
	}

	for _, in := range db.Intents {
		v.Intents.Total++
		if in.Attempts > 1 {
			v.Redispatch.Total += in.Attempts - 1
			v.Redispatch.Directions++
		}
		switch in.Status {
		case model.StatusPending:
			v.Intents.Pending++
			if in.StoppedBy != "" || in.StoppedReason != "" {
				v.Intents.Stopped++
			}
		case model.StatusRunning:
			v.Intents.Running++
		case model.StatusWaiting:
			v.Intents.Waiting++
		case model.StatusDone:
			v.Intents.Done++
		case model.StatusParked:
			v.Intents.Parked++
		}
	}

	// Newest first for bounded lists.
	limitDone := limit / 2
	if limitDone < 5 {
		limitDone = 5
	}
	for i := len(db.Intents) - 1; i >= 0 && (len(v.Open) < limit || len(v.Stopped) < limit || len(v.Waiting) < limit || len(v.Running) < limit || len(v.Done) < limitDone); i-- {
		in := db.Intents[i]
		it := Item{
			ID:        in.ID,
			Title:     in.Title,
			Summary:   in.Description,
			Status:    in.Status,
			Attempts:  in.Attempts,
			IntentID:  in.ID,
			CreatedAt: in.CreatedAt,
		}
		if in.Wait != nil && in.Wait.Operator != nil {
			it.Summary = "等待操作员：" + in.Wait.Operator.Request
			if in.Wait.Operator.CompletedAt != nil {
				it.Summary = "操作员已完成，等待继续；尚未验证现场"
				if in.Wait.Operator.Resolution == model.OperatorUnavailable {
					it.Summary = "人工操作无法完成，等待继续评估；登录前提未满足"
				}
			}
		}
		if in.Status == model.StatusRunning {
			if r, ok := runsByID[in.RunID]; ok {
				it.Pulse = pulseOf(r)
				v.Supervision = append(v.Supervision, *it.Pulse)
				// The run row is the binding an old run froze before the
				// single-gateway refactor; new runs leave it empty, so this is
				// history display only.
				it.Profile = r.ResolvedProfile
				it.Tier = r.Tier
			}
		}
		if it.Profile == "" {
			// Not started yet (or the run row is gone): show the profile an old
			// direction asked for. New directions never set one.
			it.Profile = in.Profile
		}
		switch in.Status {
		case model.StatusPending:
			if in.StoppedBy != "" || in.StoppedReason != "" {
				if len(v.Stopped) < limit {
					v.Stopped = append(v.Stopped, it)
				}
			} else if len(v.Open) < limit {
				v.Open = append(v.Open, it)
			}
		case model.StatusRunning:
			if len(v.Running) < limit {
				v.Running = append(v.Running, it)
			}
		case model.StatusWaiting:
			if len(v.Waiting) < limit {
				v.Waiting = append(v.Waiting, it)
			}
		case model.StatusDone:
			if len(v.Done) < limitDone {
				v.Done = append(v.Done, in.Title)
			}
		}
	}

	// The frontier: open directions and how their mounted facts stand. Blocked_on
	// annotates the facts that are gone or no longer stand; it is judgement
	// input for the decider, not a dispatch refusal.
	//
	// Heat is computed over every pending direction before the list is cut to
	// limit. Cutting while iterating made the old order "newest first", which
	// buried an older direction the moment new facts woke it; the stable sort
	// keeps newest-first as the tie-break so equal-heat rows read the same
	// (docs/07 §3.2).
	heat := newHeatIndex(db, factsByID, evidenceByID, runsByID, now)
	frontier := make([]FrontierItem, 0, len(db.Intents))
	for i := len(db.Intents) - 1; i >= 0; i-- {
		in := db.Intents[i]
		if in.Status != model.StatusPending {
			continue
		}
		// Ready is the start flag: no stop fields. A stopped direction stays
		// visible with its stop reason, but advertising it as ready made the
		// decider wait for work it had itself stopped.
		fi := FrontierItem{
			ID: in.ID, Title: in.Title, Status: in.Status,
			Ready:          in.StoppedBy == "" && in.StoppedReason == "",
			Prerequisites:  len(in.FromFactIDs),
			NoPremise:      len(in.FromFactIDs) == 0,
			PremiseChanged: store.PremiseClaimsChanged(in, factsByID),
		}
		for _, id := range in.FromFactIDs {
			f, ok := factsByID[id]
			switch {
			case !ok:
				fi.Blocked = append(fi.Blocked, id+"（不存在）")
			case f.Withdrawn():
				fi.Blocked = append(fi.Blocked, id+"（已撤回）")
			}
		}
		fi.Independent = fi.Ready && len(fi.Blocked) == 0 && !waitsOnLiveProducer(in, factsByID, intentStatusByID)
		if r, ok := runsByID[in.RunID]; ok {
			fi.LastStop = r.StopReason
			fi.Declared = r.DeclaredFacts
			fi.EvalPass = r.EvalPass
			fi.EvalReason = r.EvalReason
			fi.EvalRounds = r.EvalRounds
			fi.EvalMaxRounds = r.EvalMaxRounds
		}
		fi.Acceptance = deriveAcceptance(in.Acceptance, in.ID, db.Facts, evidenceByID)
		fi.Heat, fi.WokenBy, fi.SharedPremise = heat.direction(in, &fi)
		frontier = append(frontier, fi)
	}
	sort.SliceStable(frontier, func(i, j int) bool { return frontier[i].Heat.Score > frontier[j].Heat.Score })
	if len(frontier) > limit {
		frontier = frontier[:limit]
	}
	v.Frontier = frontier
	v.HotFacts = heat.hotFacts(PromptHotFactsCap)

	// Declared facts lead regardless of age: a heuristic row is a trace, a
	// declared row is evidence of work (docs/06, D18).
	type ranked struct {
		it   Item
		rank int
	}
	all := make([]ranked, 0, len(db.Facts))
	for _, f := range db.Facts {
		// A withdrawn row is audit material, not work: keeping it in the counts
		// and the recent list is exactly the noise the withdrawal exists to
		// remove. The fact API and its history still expose it.
		if f.Withdrawn() {
			v.Facts.Withdrawn++
			continue
		}
		v.Facts.Total++
		if f.Kind == "note" {
			v.Facts.Notes++
		}
		v.Facts.ByKind[f.Kind]++
		v.Facts.ByOrigin[originOf(f.Origin)]++
		if len(f.EvidenceIDs) > 0 {
			v.Facts.WithEvidence++
		}
		if len(f.Refs) > 0 {
			v.Facts.WithRefs++
		}
		all = append(all, ranked{
			rank: originRank(f.Origin),
			it: Item{
				ID:        f.ID,
				Title:     f.Title,
				Summary:   f.Summary,
				Kind:      f.Kind,
				Origin:    originOf(f.Origin),
				SourceRef: f.SourceRef,
				Evidence:  len(f.EvidenceIDs),
				Refs:      len(f.Refs),
				IntentID:  f.IntentID,
				CreatedAt: f.CreatedAt,
			},
		})
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].rank != all[j].rank {
			return all[i].rank < all[j].rank
		}
		return all[i].it.CreatedAt.After(all[j].it.CreatedAt)
	})
	for i := 0; i < len(all) && len(v.RecentFacts) < limit; i++ {
		v.RecentFacts = append(v.RecentFacts, all[i].it)
	}

	v.Evidence = len(db.Evidence)

	for _, g := range db.Goals {
		v.Goals.Total++
		if g.Closed {
			v.Goals.Closed++
			continue
		}
		if g.Met {
			v.Goals.Met++
			if g.ReceiptStale && len(v.Goals.NeedsReview) < limit {
				v.Goals.NeedsReview = append(v.Goals.NeedsReview, GoalItem{ID: g.ID, Statement: g.Statement, Start: g.Start, Quantified: g.QuantifiedTarget, ChangedFacts: append([]string(nil), g.ReceiptChanged...)})
			}
			continue
		}
		if len(v.Goals.Open) < limit {
			v.Goals.Open = append(v.Goals.Open, GoalItem{
				ID:         g.ID,
				Statement:  g.Statement,
				Start:      g.Start,
				Quantified: g.QuantifiedTarget,
			})
		}
	}
	facts := model.FactIndex(db.Facts)
	for _, p := range db.Playbooks {
		v.Playbooks.Total++
		if p.Archived {
			v.Playbooks.Archived++
			continue
		}
		// Count the derived label, never the raw declaration: the board's number
		// and the list's rows must agree, so a confirmed declaration whose sources
		// do not qualify is a candidate here too.
		switch {
		case p.Status == model.PlaybookRetired:
			v.Playbooks.Retired++
		case p.Confirmed(facts):
			v.Playbooks.Confirmed++
		default:
			v.Playbooks.Candidates++
		}
	}
	for _, r := range db.Runs {
		v.Runs.Total++
		switch r.Status {
		case model.RunRunning:
			v.Runs.Running++
		case model.RunDone:
			v.Runs.Done++
		case model.RunCanceled:
			v.Runs.Canceled++
		default:
			v.Runs.Failed++
		}
	}

	// Port aggregate: the service facts the ledger holds, grouped by port. This
	// is an observation the decider can start from, not a conclusion it can
	// reuse: same port ≠ same product, and one product may span ports (D54).
	// Any judgment about what belongs together is made from facts, with the
	// decider's read tools, never here.
	type portGroup struct {
		hosts   map[string]bool
		members []string
	}
	byPort := make(map[string]*portGroup, 8)
	for _, f := range db.Facts {
		if f.Kind != "service" {
			continue
		}
		host, port, ok := serviceHostPort(f.Title)
		if !ok {
			continue
		}
		g := byPort[port]
		if g == nil {
			g = &portGroup{hosts: map[string]bool{}}
			byPort[port] = g
		}
		g.hosts[host] = true
		if len(g.members) < 12 {
			g.members = append(g.members, f.Title)
		}
	}
	for port, g := range byPort {
		hosts := make([]string, 0, len(g.hosts))
		for h := range g.hosts {
			hosts = append(hosts, h)
		}
		sort.Strings(hosts)
		sort.Strings(g.members)
		v.Ports = append(v.Ports, PortGroup{Port: port, Hosts: hosts, Members: g.members})
	}
	sort.Slice(v.Ports, func(i, j int) bool { return v.Ports[i].Port < v.Ports[j].Port })
	if len(v.Ports) > 12 {
		v.Ports = v.Ports[:12]
	}

	// Known-host coverage. It is derived from observations (host/service facts)
	// and from intent text, not from a scope parser: the program does not decide
	// what is in scope (D59), it only highlights hosts nobody is working on.
	type covStat struct {
		services   int
		last       time.Time
		lastIntent string
		open       bool
		running    bool
	}
	byHost := make(map[string]*covStat, 16)
	addHost := func(host string, at time.Time, intent string) {
		host = strings.TrimSpace(host)
		if host == "" {
			return
		}
		c := byHost[host]
		if c == nil {
			c = &covStat{}
			byHost[host] = c
		}
		if at.After(c.last) {
			c.last = at
			c.lastIntent = intent
		}
	}
	for _, f := range db.Facts {
		switch f.Kind {
		case "service":
			if host, _, ok := serviceHostPort(f.Title); ok {
				c := byHost[host]
				if c == nil {
					c = &covStat{}
					byHost[host] = c
				}
				c.services++
				addHost(host, f.CreatedAt, f.IntentID)
			}
		case "host":
			addHost(f.Title, f.CreatedAt, f.IntentID)
		}
	}
	for _, in := range db.Intents {
		running := in.Status == model.StatusRunning
		open := in.Status == model.StatusPending
		if !running && !open {
			continue
		}
		text := in.Title + "\n" + in.Description + "\n" + in.Doc
		for host := range byHost {
			if !hostMention(text, host) {
				continue
			}
			c := byHost[host]
			if running {
				c.running = true
			} else {
				c.open = true
			}
		}
	}
	for host, c := range byHost {
		v.Coverage = append(v.Coverage, CoverageItem{
			Host:       host,
			Services:   c.services,
			LastSeen:   c.last,
			LastIntent: c.lastIntent,
			Open:       c.open,
			Running:    c.running,
		})
	}
	sort.SliceStable(v.Coverage, func(i, j int) bool {
		if v.Coverage[i].Running != v.Coverage[j].Running {
			return !v.Coverage[i].Running
		}
		if v.Coverage[i].Open != v.Coverage[j].Open {
			return !v.Coverage[i].Open
		}
		return v.Coverage[i].LastSeen.Before(v.Coverage[j].LastSeen)
	})
	if len(v.Coverage) > 30 {
		v.Coverage = v.Coverage[:30]
	}
	return v
}

// hostMention matches an address on a label boundary so 10.0.0.5 does not
// match 10.0.0.50. It is a text heuristic, not a target assignment.
func hostMention(text, host string) bool {
	text, host = strings.ToLower(text), strings.ToLower(host)
	if host == "" {
		return false
	}
	for from := 0; from+len(host) <= len(text); {
		i := strings.Index(text[from:], host)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(host)
		beforeOK := i == 0 || !hostByte(text[i-1])
		afterOK := end == len(text) || !hostByte(text[end])
		if beforeOK && afterOK {
			return true
		}
		from = i + 1
	}
	return false
}

func hostByte(b byte) bool {
	return b == '.' || b == '-' || b == '_' ||
		(b >= '0' && b <= '9') || (b >= 'a' && b <= 'z')
}

// serviceHostPort splits "10.0.0.5:8080" (or "[::1]:22", or a URL someone put
// in a service title) into host and port.
func serviceHostPort(title string) (string, string, bool) {
	t := strings.TrimSpace(title)
	if i := strings.Index(t, "://"); i >= 0 {
		t = t[i+3:]
	}
	if i := strings.IndexAny(t, "/?#"); i >= 0 {
		t = t[:i]
	}
	if h, p, err := net.SplitHostPort(t); err == nil && p != "" {
		return h, p, true
	}
	if i := strings.LastIndex(t, ":"); i > 0 && i < len(t)-1 {
		return t[:i], t[i+1:], true
	}
	return "", "", false
}

func originOf(o string) string {
	switch o {
	case model.OriginDeclared, model.OriginDerived, model.OriginHeuristic:
		return o
	default:
		return model.OriginHeuristic
	}
}

func originRank(o string) int {
	switch originOf(o) {
	case model.OriginDeclared:
		return 0
	case model.OriginDerived:
		return 1
	default:
		return 2
	}
}
