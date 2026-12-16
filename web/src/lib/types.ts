// Wire types for the ledger API. They mirror internal/model, internal/board and
// the handler payloads in internal/api + cmd/zrcin/hub.go one for one: the console
// adds no interpretation the server does not already make.

export type IntentStatus =
  | 'pending'
  | 'running'
  | 'waiting'
  | 'done'
  | 'parked'
export type RunStatus = 'running' | 'done' | 'failed' | 'canceled'

export interface AccessEntry {
  id: string; name: string; kind: 'browser' | 'state' | 'request'; origin: string; url: string
  account?: string; role?: string; tenant?: string; note?: string; session?: string; profile?: string; created_at: string
  lease?: BrowserLease
  intent_id?: string
}
export interface BrowserLease {
  id: string
  owner: string
  run_id?: string
  intent_id?: string
  generation?: number
  acquired_at: string
  note?: string
  state: 'held' | 'recovery'
  busy?: boolean
}
export interface OperatorRequest {
  intent_id: string; title: string; status: IntentStatus; run_id?: string; profile?: string
  /** When the direction registered the wait; the inbox mixes every pending row by
   *  time. Absent on older servers, and such rows sort after the timed ones. */
  at?: string
  request: { id: string; request: string; kind?: string; reason?: string; access_ids?: string[]; response?: string; resolution?: 'completed' | 'unavailable'; completed_at?: string }
}

/** A project-level authorization ask (control state, not an intent wait). */
export interface AuthorizationRequest {
  id: string
  action?: string
  asset?: string
  impact?: string
  authorization?: string
  status: 'pending' | 'resolved' | 'dismissed'
  generic?: boolean
  requested_by?: string
  resolution?: string
  detail_requested?: boolean
  created_at: string
  updated_at: string
  resolved_at?: string
}

export interface OperatorInbox {
  authorization: AuthorizationRequest[]
  handoff: OperatorRequest[]
  acceptance: { goal_id: string; statement: string; receipt_changed?: string[]; at?: string }[]
  warnings: { run: string; intent_id?: string; warnings: string[]; at?: string }[]
  /** Tool-approval projection merged by the server (GET /api/operator-inbox). */
  guardrail?: OperatorInboxGuardrail
  /** Requests that are no longer pending (resolved / dismissed), newest first.
   *  Read-only history: it does NOT count toward `total` or `summary` — a closed
   *  request is not work waiting on the operator. It exists because a closed
   *  request can still carry two states that disagree (dismissed while the work
   *  resumed), and the console has to show both. */
  recent?: AuthorizationRequest[]
  total: number
  /** The same read, split by category with each category's state. The badge,
   *  the overview card and the detail list all read these counts — none of them
   *  counts rows itself, so the three can never disagree. */
  summary?: OperatorInboxSummary
}

/** One actionable inbox record, with the id the detail view uses. */
export interface OperatorInboxItem {
  kind: 'authorization' | 'handoff' | 'acceptance' | 'warning' | 'guardrail' | string
  id: string
  title?: string
}

/** `ok` / `none` are known answers; `never_checked` / `unavailable` are unknown
 *  ones, and the console must show those instead of a count of 0. */
export interface OperatorInboxCategory {
  kind: string
  state: 'ok' | 'none' | 'never_checked' | 'unavailable' | string
  reason?: string
  count: number
  items: OperatorInboxItem[]
}

export interface OperatorInboxSummary {
  categories: OperatorInboxCategory[]
  total: number
  /** False when any category's answer is unknown: then no total may be shown. */
  countable: boolean
}

/**
 * The inbox's read-only tool-approval state. It reflects the last pending read
 * (the inbox never dials the host itself): `never_checked` before the console
 * has asked once, `available` when the host answered (a zero count is valid),
 * `unavailable` with the reason the read could not happen (no guardrail/JEV,
 * no live session, host unreachable). "Unavailable" is a configuration state,
 * not an error: the console must not paint it red.
 */
export interface OperatorInboxGuardrail {
  state: 'never_checked' | 'available' | 'unavailable' | string
  reason?: string
  count: number
  checked_at?: string
  /** session id → pending count for sessions that currently have any. */
  sessions?: Record<string, number>
}

/** One intercepted tool call waiting for an operator decision. */
export interface GuardrailPendingItem {
  operation_id: string
  call_id?: string
  tool?: string
  kind?: string
  /** Provider JSON arguments, relayed verbatim when the host sent valid JSON. */
  arguments?: unknown
  /** Undecodable/non-JSON arguments, clipped by the server. */
  arguments_text?: string
  session_id: string
  state?: string
  expires_at?: string
}

/** One session's result inside a fan-out pending read. */
export interface GuardrailSessionState {
  session_id: string
  state: 'available' | 'unavailable' | string
  reason?: string
  count: number
}

/** GET /api/guardrail/pending: a 200 read projection either way. */
export interface GuardrailPending {
  state: 'available' | 'unavailable' | string
  reason?: string
  checked_at: string
  attempts: number
  count: number
  pending: GuardrailPendingItem[]
  sessions?: GuardrailSessionState[]
}

/** POST /api/guardrail/resolve answer; 409 carries the same shape as a failure. */
export interface GuardrailResolveResult {
  state: 'resolved' | 'failed' | 'unavailable' | string
  reason?: string
  session_id: string
  operation_id: string
  approve: boolean
  attempts: number
}

export interface NativeArtifact {
  ref: string; run_id: string; intent_id: string; result_id: string; event_id: string
  tool: string; kind: string; target: string; media_type: string; size: number; created_at: string
}

export interface HostRuntimeStatus {
  endpoint: string
  pid: number
  online: boolean
  ready: boolean
  restarts: number
  failed_ready: number
  unhealthy: boolean
  last_error?: string
}

export interface NodeInfo {
  local?: boolean
  agent?: string
  name?: string
  online?: boolean
  ready?: boolean
  working_dir?: string
  model?: string
  config_error?: string
  id: string
  note?: string
  /** The instance default from nodes.json (not the project default). */
  default?: boolean
  /** How a request reaches it: an AOP host (the local machine is one too), or a local cyber-audit run. */
  transport?: 'audit' | 'aop'
  /** The AOP host URL, when transport is aop. */
  endpoint?: string
  /** The audit binary; empty for an AOP node. */
  bin?: string
  /** True when the console can open a shell on it (AOP hosts only). */
  terminal?: boolean
  host?: HostRuntimeStatus
  /** True when this project may dispatch to the node. */
  bound?: boolean
  /** True when intents without an explicit node land here. */
  project_default?: boolean
}

export interface NodesResponse {
  discovery_error?: string
  nodes: NodeInfo[]
  /** Instance default from nodes.json. */
  default: string
  /** The local execution host; no per-project binding is required. */
  project_default?: string
}

// ---- Hub admin face (internal/api/hubadmin.go) ----

/** One ledger run row that points at a Hub session. */
export interface HubSessionRunRef {
  run_id: string
  intent_id: string
  status: string
}

/**
 * One session on the instance's Hub. The Hub serves every project on the
 * instance while a ledger is one project's, so attribution is what the
 * ledger actually knows: `project` names its runs; `unknown` covers another
 * project's sessions and unclaimed ones — the operator decides about those.
 */
export interface HubSessionInfo {
  id: string
  state?: string
  node_id?: string
  title?: string
  agent_name?: string
  archived?: boolean
  created_at?: string
  updated_at?: string
  attribution: 'project' | 'unknown'
  running: boolean
  runs: HubSessionRunRef[]
}

export interface HubSessionsResponse {
  sessions: HubSessionInfo[]
  next_cursor?: string
}

/**
 * The Hub's self-report; every field is the host's own answer.
 * `llm_available` is the Hub's local provider state, not node model availability.
 */
export interface HubStatusResponse {
  version?: string
  llm_available: boolean
  llm_provider?: string
  llm_model?: string
  llm_api_key_configured: boolean
  config_path?: string
  config_loaded: boolean
  agents: number
  server_url?: string
}

/**
 * The Hub's own web UI entry. Its login is a form (POST /api/auth/login sets
 * the cookie), so the address alone does not carry the credential: the console
 * opens the URL and pairs it with a reveal/copy control for the token.
 */
export interface HubAppEntry {
  base_url: string
  token: string
  login: 'form'
  note: string
}

export interface ToolRank {
  local?: boolean
  completed?: number
  failures?: number
  duration_ms?: number
  /** The three most frequent normalised failure labels (api/tools.go). */
  error_kinds?: ToolErrorKind[]
  tool: string
  calls: number
  runs: number
  last_at?: string
}

/** One normalised failure bucket for a tool: the journal has no error codes, so
 *  the server reads the failed result's own text ("exit code 1", "unsupported
 *  flag --tlsv1.2") and keeps at most three labels per tool. */
export interface ToolErrorKind {
  label: string
  count: number
}

/** One binary arsenal installed, with the version its manifest recorded. */
export interface ArsenalTool {
  name: string
  version?: string
  size?: number
  /** bundle / download / manual — how it got here. */
  source?: string
  managed_by?: string
  installed_at?: string
  /** Every arsenal root that has this binary (instance and/or user). */
  dirs?: string[]
}

/** One tool with evidence: a recorded call, a host declaration or a binary. */
export interface ToolCatalogEntry {
  name: string
  source: 'journal' | 'command' | 'arsenal' | string
  description?: string
  usage?: string
  calls: number
}

/** One recorded call paired with its own result preview. */
export interface ToolCallRecord {
  tool: string
  run_id: string
  at: string
  call_id?: string
  arguments?: string
  result?: string
  ok?: boolean
  duration_ms?: number
}

export interface ToolsResponse {
  leaderboard: ToolRank[]
  catalog: ToolCatalogEntry[]
  recent_calls?: ToolCallRecord[]
  runs_scanned: number
  arsenal: ArsenalTool[]
  arsenal_dirs?: string[]
  /** Where the console looked for local tools, and whether PATH carries it. This
   *  is the only place a "tool missing" report can be read as a *location* fact
   *  instead of a guess. */
  tool_roots?: ToolRoot[]
  tool_roots_note?: string
}

/** One directory the instance treats as a tool root (api/tools.go toolRoot). */
export interface ToolRoot {
  path: string
  /** The `<root>/bin` directory a tool would be invoked from. */
  bin: string
  /** instance | harness | user | configured */
  source: string
  /** `<root>/bin` exists. */
  exists: boolean
  /** The instance resolved this root from its own data-directory rule. */
  resolved?: boolean
  /** The directory is on the host's PATH. */
  path_injected?: boolean
  note?: string
}

export interface RuntimeCommand {
  name: string
  description?: string
  usage?: string
}

export interface RuntimeToolsResponse {
  state: 'connected' | 'unavailable'
  error?: string
  agent_id?: string
  provider?: string
  model?: string
  model_error?: string
  commands: RuntimeCommand[]
  checked_at: string
}

export interface Interjection {
  at: string
  text: string
  ref_fact?: string
  interrupt?: boolean
  message_id?: string
}

/**
 * A retry/steer remark about a direction. It is commentary for the operator and
 * the next decision, not a constraint on the executor: the dispatch brief never
 * reads it (D72).
 */
export interface IntentNote {
  at: string
  kind: 'retry' | 'steer' | string
  text: string
  ref_fact?: string
}

/** One cited record of a declared completion whose material no longer proves
 *  it, with the reason the read side found (model.ReceiptMaterial). */
export interface DoneReceiptMaterial {
  fact: string
  reason: string
}

export interface Intent {
  /**
   * Explicit reads the direction selected (references), distinct from the facts
   * mounted in from_fact_ids: a reference is reading material only.
   */
  context_fact_ids?: string[]
  /** Pinned reads: context the operator/commander wants first in the focus view. */
  pinned_fact_ids?: string[]
  /** Recorded entity identities this direction watches (e.g. "host:10.0.0.5"). */
  interest_entity_refs?: string[]
  /** Optimistic-concurrency token of the context selection; PUT /context carries it. */
  context_version?: number
  /** Optimistic-concurrency token of the pre-dispatch plan text (title,
   *  description, eval); PATCH /api/intents/{id} carries it. */
  edit_version?: number
  /** Participant that last edited the plan text before dispatch. */
  edited_by?: string
  id: string
  title: string
  description: string
  doc?: string
  from_fact_ids?: string[]
  skills?: string[]
  node?: string
  /** Saved model configuration; empty means the instance default. */
  profile?: string
  created_by_participant_id?: string
  /** Acceptance criterion handed to the harness's own goal evaluator (-e). */
  eval?: string
  /** Structured acceptance manifest; each member is addressable by id. */
  acceptance?: Acceptance
  /** Evaluator pacing spec: a hard round cap (number) or "keep going" prose.
   *  Empty means the harness default (cap 20, no extra guidance). */
  eval_rounds?: string
  max_turns?: number
  handoff_version?: number
  status: IntentStatus
  attempts: number
  steer_count?: number
  say_count?: number
  interjections?: Interjection[]
  notes?: IntentNote[]
  claimed_by?: string
  park_reason?: string
  /** Premises that were unusable when the direction was parked. When every one
   *  becomes usable the console shows "前提已就绪" and the commander gets a
   *  parked_premise_ready attention instead of trusting the old prose. */
  parked_premise_fact_ids?: string[]
  /** Claim versions of those premises at park time. */
  parked_premise_claims?: Record<string, number>
  parked_at?: string
  run_id?: string
  /** Who stopped this direction and took it out of automatic dispatch:
   *  `operator` / `commander` / `watchdog`, or empty when only the last run
   *  failed. The operator's stop is not the commander's to override. */
  stopped_by?: string
  /** The reason recorded with stopped_by, or the failure of the last run when
   *  stopped_by is empty (audit context, not an instruction). A pending row
   *  carrying these fields is not auto-dispatched: an explicit run / retry /
   *  continue clears them. */
  stopped_reason?: string
  /** Business state while a direction yields for delegated children. */
  wait?: IntentWait
  /** The person or commander that declared this direction done on recorded
   *  evidence instead of a run closing it (`commander` / `operator`). Empty means
   *  the completion came from a run, so the two are never read as the same thing. */
  done_declared_by?: string
  /** The settler's own words, shown on hover next to the badge. */
  done_note?: string
  /** Facts cited as proof of the declared completion. */
  done_fact_ids?: string[]
  /** Runs cited as proof of the declared completion. */
  done_run_ids?: string[]
  done_at?: string
  /** Claim version each cited fact had when the direction was declared done.
   *  The stored receipt is never moved by a later edit. */
  done_fact_claims?: Record<string, number>
  /** Read-side observation: a cited claim was corrected or withdrawn after the
   *  receipt was written. The original note stays; the console asks for
   *  re-confirmation instead of rewriting history. */
  done_receipt_stale?: boolean
  done_receipt_changed?: string[]
  /** Read-side observation: the cited claims still stand, but some no longer
   *  rest on a verifiable original (a note, no evidence, or an evidence row
   *  the ledger cannot check). Empty on an intact receipt and on a stale one. */
  done_receipt_partial?: DoneReceiptMaterial[]
  created_at: string
  updated_at: string
}

/** The persisted condition a direction yielded on (model.Wait). */
export interface IntentWait {  actions?: string[]
  operator?: OperatorRequest['request']
  children: string[]
  /** all: every child settled; any: the first settled child. */
  mode?: string
  deadline?: string
  registered_at?: string
  registered_by_run?: string
  wake_pending?: boolean
  wake_reason?: string
}

/** PUT /api/intents/{id}/context: the whole selection plus the version the
 *  editor displayed. The server refuses a stale version (409) and a foreign
 *  participant (403) instead of overwriting another edit. */
export interface IntentContextRequest {
  version: number
  references: string[]
  pins: string[]
  entities: string[]
}

/** The context PUT answers with the updated direction (context_version +1). */
export type IntentContextResponse = Intent

/** PATCH /api/intents/{id}: the pre-dispatch plan text plus the edit_version the
 *  editor displayed. Only the fields present are written. The server refuses a
 *  stale version (`intent_edit_conflict`) and a direction that already has a run
 *  (`intent_not_editable`). */
/** How an acceptance manifest is answered: every member (all) or existence (any). */
export type AcceptanceMode = 'all' | 'any'

/** Ledger-derived answer to one acceptance member; never a gate on a run. */
export type AcceptanceStatus = 'pending' | 'result' | 'no_evidence' | 'unattributed' | 'excluded'

export interface AcceptanceCriterion {
  id: string
  text: string
  status?: AcceptanceStatus
  evidence_refs?: string[]
  note?: string
}

export interface Acceptance {
  mode?: AcceptanceMode
  criteria: AcceptanceCriterion[]
}

export interface IntentPlanEdit {
  version: number
  title?: string
  description?: string
  eval?: string
  acceptance?: Acceptance
}

// Ref is a citation the ledger kept but cannot open: a url, a tool artifact, or
// a file the run named that is gone. It is provenance, not proof (D44).
export interface Ref {
  scheme: 'file' | 'url' | 'artifact' | string
  locator: string
}

export interface Fact {
  /** Stable declaration identity from the writer (dedupes re-imports/new observations). */
  declaration_id?: string
  /** Assertion version: +1 whenever the claim content changes; a review proves one version. */
  claim_version?: number
  /** Fingerprint of the claim content the version belongs to. */
  claim_hash?: string
  /** When the observation happened (not when it was recorded). */
  observed_at?: string
  /** Execution-site reference the observation came from (context, not a hash). */
  execution_context_ref?: string
  id: string
  intent_id: string
  kind: string // host|service|cred|vuln|loot|artifact|note
  title: string
  summary: string
  doc?: string
  /** The writer's own base, not a derived trust score: observed|inferred. A
   *  review record never changes it. */
  declared_confidence?: string
  /** The only state a fact carries: the author or operator withdrew the record.
   *  There is no verified/unverified/rejected verdict state; independent reviews
   *  are separate append-only records (GET /api/reviews?fact=). The view derives
   *  this bit from the retraction fields. */
  withdrawn?: boolean
  /** Operator-facing triage label: critical|high|medium|low, absent = unlabelled. It is a
   *  display tag like the title, not claim content: it stays out of claim_hash,
   *  so changing it never bumps claim_version or re-opens a review. The console
   *  only shows it and filters on it; it never derives or re-ranks it. */
  severity?: string
  /** The one-sentence rationale that came with the grade (model.Fact.SeverityNote).
   *  Like the grade it stays out of claim_hash; the detail renders it beside the
   *  grade, absent = a grade without one, or no grade. */
  severity_note?: string
  /** The structured write-up (model.VulnDetails) when the fact was declared to
   *  the skeleton or an evidence backfill has written it. It IS claim content:
   *  it rides claim_hash, so a backfill that lands one bumps claim_version. */
  profile?: VulnDetails
  origin?: string // declared|derived|heuristic
  /** Stable identity when the fact was translated from a known source (audit finding). */
  source_ref?: string
  /** Recorded entity identity this observation is about (e.g. "host:10.0.0.5"). */
  entity_ref?: string
  /** Optional reuse labels (playbook recall); the graph projection clears them. */
  tags?: string[]
  proof?: string // dynamic|static
  evidence_ids?: string[]
  refs?: Ref[]
  /** Withdrawal audit: who retracted this assertion, when, and why. */
  retracted_at?: string
  retracted_by?: string
  retracted_run_id?: string
  retraction_reason?: string
  retracted_claim_version?: number
  created_at: string
}

export interface Evidence {
  id: string
  run_id: string
  intent_id: string
  name: string
  mime?: string
  size: number
  uri: string
  created_at: string
}

/** Project knowledge, not a finding: a reusable tactic (D70).
 *
 * Two writers, two tiers: an executor declares one in the run that used it
 * (`confirmed`), the commander can only nominate a candidate. Neither is a
 * fact: no evidence, no review, no report.
 */
export type PlaybookStatus = 'confirmed' | 'candidate' | 'retired' | string
export type PlaybookOutcome = 'success' | 'dead_end' | string
export type PlaybookOrigin = 'executor' | 'commander' | string

export interface Playbook {
	archived?: boolean
	source_run_id?: string
	from_fact_versions?: Record<string,number>
	/** Assertion versions the confirmation accepted. A source id whose version
	 *  moved makes the old confirmation stale instead of silently re-using the
	 *  new claim. */
	from_fact_claims?: Record<string,number>
	/** Append-only confirmation receipts, oldest first. */
	confirmations?: {
		at: string
		origin?: PlaybookOrigin
		source_run_id?: string
		from_fact_ids?: string[]
		from_fact_claims?: Record<string,number>
	}[]
	/** Read-side: a stored confirmation no longer rests on the current claims. */
	source_changed?: boolean
	source_change?: string
	pattern?: {nodes: {name:string;type:'fact'|'intent';kind?:string;tags?:string[];entity_var?:string}[];edges:{source:string;target:string;kind:string}[]}
  id: string
  title: string
  when: string
  doc?: string
  tags?: string[]
  outcome?: PlaybookOutcome
  origin: PlaybookOrigin
  status: PlaybookStatus
  /** Provenance for a commander nomination; executor entries carry intent_id. */
  from_fact_ids?: string[]
  intent_id?: string
  created_at: string
  updated_at: string
}

export interface PlaybooksResponse {
  playbooks: Playbook[]
  count: number
}

export interface Goal {
  closed?: boolean
  closed_at?: string
  closed_reason?: string
  instruction_ref?: string
  id: string
  statement: string
  /** Operator-defined starting point for this goal (what is known now). Empty
   *  on the goal created with a project: the project brief is the start there. */
  start?: string
  met: boolean
  evidence_id?: string
  /** One line written at seal time: why the commander judged it met. */
  note?: string
  /** Facts the seal cited (f_ids). Provenance, not proof: the evidence is separate. */
  from?: string[]
  /** When the seal was made (RFC3339); absent on goals sealed before this field. */
  completed_at?: string
  /** Read-only, computed by the server: a completed goal's cited facts changed
   *  after the stamp. The historical receipt is intentionally kept as-is, so the
   *  console shows this warning instead of rewriting `met`. */
  receipt_stale?: boolean
  /** Read-only: the cited fact ids whose claim changed after the stamp. */
  receipt_changed?: string[]
  quantified_target?: string
  created_at: string
  /** Read-only: the revision an edit must carry back. Without it the server
   *  answers 409, so a save cannot silently overwrite someone else's edit. */
  revision?: number
}

/**
 * The machine-readable project state the explicit "append a goal and continue"
 * contract switches on (internal/api/goal_continue.go). The console shows copy
 * from these codes, not from the human-readable pause reason: a completion
 * stand-by, a manual pause and the commander's stop request are resumable by
 * that explicit action, a provider fault is refused until a human repairs the
 * key/profile, and waiting work is not a pause at all.
 */
export type PauseKind =
  | 'running'
  | 'waiting_human'
  | 'completion_standby'
  | 'manual_pause'
  | 'commander_standby'
  | 'restart_pause'
  /** Created with 只创建: chartered, never started. Only an explicit start ends
   *  it; the watchdog does not clear it. */
  | 'not_started'
  | 'unrecorded'
  | 'provider_fault'
  /** 4zcontrol 运行窗口已到暂停时间：到启动时间自动恢复，也可以手动继续。 */
  | 'run_window'
  | string

/** POST /p/<project>/api/project/append-goal body. The idempotency key is
 *  required: a retry after a lost response or a failed resume must find the goal
 *  it already created instead of appending a second one. */
export interface AppendGoalRequest {
  statement: string
  /** Operator-defined starting point for the appended goal. */
  start?: string
  /** Legacy fields kept for older servers; the console no longer fills them. */
  quantified_target?: string
  note?: string
  idempotency_key: string
}

/** 200 answer of the append-goal action. `created=false` means this key already
 *  named a goal (a retry, not a duplicate); `resumed` is the explicit pause this
 *  request cleared; `note` is the server's human-readable receipt. */
export interface AppendGoalResult {
  goal: Goal
  created: boolean
  resumed: boolean
  resumed_from?: PauseKind | ''
  decider_woken: boolean
  decider_paused?: boolean
  paused_before: boolean
  pause_kind_before: PauseKind
  paused_after: boolean
  pause_kind_after: PauseKind
  pause_reason?: string
  retryable: boolean
  note?: string
}

/** Extra structured fields the append-goal endpoint attaches to its 409/500
 *  answers (ApiError.body). `needs_human` means the operator must repair the
 *  key/profile before retrying; `retryable` means the goal already exists and a
 *  retry with the same idempotency key completes the resume. */
export interface AppendGoalErrorBody {
  goal?: Goal
  code?: string
  needs_human?: boolean
  retryable?: boolean
  pause_kind?: PauseKind
  pause_kind_before?: PauseKind
  pause_kind_after?: PauseKind
  pause_reason?: string
}

/**
 * One review record in a fact's append-only review log (`GET /api/reviews`, or
 * `reviews[]` on a fact detail). It is a record, not the fact's state: a review
 * never turns a fact into "verified"/"rejected", it only binds a verdict to the
 * assertion version it actually proved. The report snapshot carries its own
 * narrow copy ({@link ReviewRecord}) — do not reuse this ledger shape there.
 */
export interface FactReview {
  /** The assertion version this verdict actually proved (0 = legacy unbound row). */
  claim_version?: number
  /** Fingerprint of the assertion the verifier proved. */
  claim_hash?: string
  id: string
  fact_id: string
  verdict: 'pass' | 'needs_evidence' | 'reject'
  notes?: string
  verifier_run?: string
  created_at: string
  /** 复核侧的确定性旁证：结论文本里围栏代码块的逐行原文能否在通过完整性
   *  校验的证据中逐字定位。缺省 = 没有提取到引用（旧记录或无围栏），不是
   *  「查过都通过」。它不改裁决，只是记录上多一条结论。 */
  quote_check?: FactQuoteCheck
}

/** 修复后复测的台账行（GET /api/facts/{id}/retests）。状态是封闭枚举：
 *  in_progress / reproduced / fixed / inconclusive。 */
export interface FactRetest {
  id: string
  fact_id: string
  /** 发起时的断言版本——结论永远绑定它，即使断言后来变了。 */
  assertion_version: number
  status: 'in_progress' | 'reproduced' | 'fixed' | 'inconclusive' | string
  started_at: string
  finished_at?: string
  run_id?: string
  note?: string
  assertion_changed?: boolean
}

export interface FactQuoteCheck {
  matched: number
  unmatched: number
  not_checked: number
  items: FactQuoteItem[]
}

export interface FactQuoteItem {
  quote: string
  verdict: 'matched' | 'unmatched' | 'not_checked' | string
  /** 命中时的证据行 id 与字节偏移（End 不含）。 */
  evidence_id?: string
  start?: number
  end?: number
}

/** Provider-reported token accounting. Fields absent/zero are not a measured 0
 *  unless `known` is true. */
export interface TokenUsage {
  input_tokens?: number
  output_tokens?: number
  cached_input_tokens?: number
  cache_write_tokens?: number
  total_tokens?: number
  requests?: number
  missing?: number
  known: boolean
}

export interface TokenTotals {
  total_tokens: number
  hour_tokens: number
  input_tokens: number
  output_tokens: number
  cached_input_tokens: number
  cache_write_tokens: number
  requests: number
  missing_usage: number
  unknown_usage_runs: number
}

export interface ExternalAction {
  id: string
  intent_id: string
  run_id: string
  generation: number
  idempotency_key: string
  name: string
  reference?: string
  state: 'started' | 'completed' | 'unknown'
  version: number
  result?: string
  result_ref?: string
  resolved_by_run?: string
  created_at: string
  updated_at: string
}


export interface UsageSummary {
  runs: number
  input_tokens: number
  output_tokens: number
  cached_input_tokens: number
  cache_write_tokens: number
  total_tokens: number
  requests: number
  missing_usage: number
  unknown_usage_runs: number
}

/** One side of the project token accounting (model-reported usage only). */
export interface UsageBucket {
  runs?: number
  /** Judge buckets count calls, not runs. */
  calls?: number
  input?: number
  output?: number
  total?: number
}

/** The pluggable guardrail judge's usage (JEV and LLM are kept apart). */
export interface JudgeUsageBreakdown {
  jev?: UsageBucket
  llm?: UsageBucket
  total?: UsageBucket
}

/**
 * GET /api/usage/breakdown: project-level token accounting.
 *
 * Buckets: commander; executor (+ support = executor_total); judge (JEV / LLM
 * separate); combined = commander + executor_total (no judge); all = combined +
 * judge. Every number is model-reported — an absent bucket/field is unknown, not
 * zero, and the console must render it as "—". `sources` optionally explains
 * which journal/ledger inputs were available.
 */
export interface UsageBreakdown {
  commander?: UsageBucket
  executor?: UsageBucket
  support?: UsageBucket
  /** Executor + review/report support runs. */
  executor_total?: UsageBucket
  judge?: JudgeUsageBreakdown
  combined?: UsageBucket
  all?: UsageBucket
  sources?: Record<string, unknown>
}

export interface NoteRef {
  version: number
  sha256: string
  writer: string
  run_id?: string
  round?: number
}

export interface Notebook {
  state: string
  path: string
  version: number
  receipt: NoteRef
  fact_versions?: Record<string, number>
  fact_claim_versions?: Record<string, number>
  stale_fact_refs?: string[]
  written_at?: string
  run_id?: string
}

/** One handoff line whose ledger write did not commit (Run.ingest.pending). */
export interface PendingDeclaration {
  declaration_id?: string
  source_ref?: string
  kind?: string
  title?: string
  /** Byte span in `.zrcin/facts.jsonl`, e.g. `.zrcin/facts.jsonl#bytes=120-180`. */
  location?: string
  reasons?: string[]
}

/** Structured result of one run's handoff settlement (`settled|partial|unavailable`). */
export interface RunIngest {
  status: 'settled' | 'partial' | 'unavailable' | string
  declared: number
  facts: number
  playbooks: number
  persisted_facts: number
  persisted_evidence: number
  persisted_playbooks: number
  cursor_before: number
  cursor_after: number
  /** False while any pending declaration keeps the consumption cursor back. */
  committed: boolean
  truncated?: boolean
  bad?: number
  pending?: PendingDeclaration[]
  /** Batch-level failures that cannot be attributed to one declaration. */
  reasons?: string[]
  recorded_at?: string
}

/** Where a satisfied wait's results stand in the delivery chain. */
export interface WaitDelivery {
  status: 'ready' | 'archived' | 'received' | string
  wait?: IntentWait
  brief_path?: string
  ready_at?: string
  archived_at?: string
  received_at?: string
}

/** The outcome of archiving one run's dispatch text. */
export interface BriefArchive {
  /** pending | archived | write_failed */
  status: string
  path?: string
  sha256?: string
  bytes?: number
  error?: string
  at?: string
}

/** The gain's four acceptance-evidence categories: the evaluator stop line's own keys. */
export interface SettleGain {
  facts: number
  capabilities: number
  access: number
  coverage: number
}

/** One row a run landed, frozen at settlement as a pointer (fact id + assertion version). */
export interface SettledFactClaim {
  fact_id: string
  claim_version: number
}

/** One frozen premise whose assertion version moved while the run was live. */
export interface PremiseDrift {
  fact_id: string
  from: number
  /** 0 = the row is no longer in the ledger. */
  to: number
}

/**
 * What one run left in the ledger, written once in the settlement that recorded
 * the run's terminal status and never rewritten afterwards. Absent on old rows
 * — absence is "no record", not a zero-output claim.
 */
export interface SettleRecord {
  /** Landed facts other than notes / notes (线索). Any fact, notes included, is output. */
  facts: number
  notes: number
  /** The run's declared originals a reader can verify (a checkable digest). */
  verified_evidence: number
  /** Declared originals the ledger has no bytes for (kept as file citations). */
  missing_evidence: number
  /** The run's gain over the empty set it started from, in the stop line's keys. */
  gain: SettleGain
  /** The provenance list of a run-completed direction, frozen in landing order. */
  fact_claims?: SettledFactClaim[]
  /** Frozen premises whose assertion version changed while the run was live. */
  premise_drift?: PremiseDrift[]
}

/**
 * Read-time provenance of a direction a run closed: which rows that run had
 * landed at settlement (pointers) and which of them have moved since. Served
 * with the intent read and the intent list for command/operator callers only;
 * a declared completion keeps its own receipt fields instead, and absence of
 * this key is not a "no output" claim.
 */
export interface DoneProvenance {
  intent_id: string
  run_id: string
  outcome_category?: string
  /** The settlement's frozen pointers, in landing order. A silent run lands nothing. */
  facts?: SettledFactClaim[]
  /** Frozen entries whose current row moved on: corrected, withdrawn, or gone. */
  changed?: string[]
}

/**
 * Read-time reliability annotation of one premise (kalman/premise.go): an
 * assembly of signals the ledger already holds, never a synthesized score.
 * Consistent means at least two attributable observations on the same
 * coverage cell recorded the same result — it is never "verified"; reviews
 * and retests carry their own rows.
 */
export interface PremiseNote {
  fact: string
  /** Coverage cell key (host|kind|selector|condition); omitted when the fact
   *  carries no attributable observation (no result tag, several originals, a
   *  missing original row, or a hypothesis). Unattributable is not inferred. */
  cell?: string
  /** Attributable observations on that cell, this fact's own included. */
  observations?: number
  /** True only with at least two observations and all-equal results. */
  consistent?: boolean
  /** The fact's own result tag is a negative conclusion (blocked/denied/not-found). */
  negative?: boolean
  /** now − observation time, computed at read; a clock value. */
  age_seconds?: number
  /** Assertion versions recorded beyond the first. */
  corrections?: number
  /** Review verdicts bound to the current assertion version. */
  verifications?: PremiseVerification[]
  /** Retest rows bound to the current assertion version. */
  retests?: PremiseRetest[]
  /** The entity has a completed action with no newer fact (the coordination
   *  view's no_fact gap). */
  unreconciled?: boolean
}

/** One review verdict bound to the annotated assertion version. */
export interface PremiseVerification {
  verdict: string
  at: string
}

/** One post-fix retest bound to the annotated assertion version. */
export interface PremiseRetest {
  status: string
  started_at: string
}

/**
 * One settled attempt of a direction (kalman/output.go), oldest first,
 * bounded: the outcome category and what the run landed. Old rows without a
 * settlement record omit `outcome_category` and carry neither count — absent
 * `facts`/`notes` read 「没有记录」, never a zero-output claim; a settled run
 * that landed nothing carries both keys at 0.
 */
export interface AttemptRow {
  run: string
  outcome_category?: string
  facts?: number
  notes?: number
  started_at: string
  ended_at?: string
}

/**
 * One coverage cell whose attributable observations disagree (kalman/premise.go)
 * — "the site changed" made visible; which side is right stays the reader's
 * judgement. Bounded glance, newest first, commander/operator material.
 */
export interface PremiseFlip {
  key: string
  host: string
  selector_kind: string
  selector: string
  condition?: string
  /** The differing observations, ordered by observation time. */
  results: PremiseFlipResult[]
}

/** One side of a flip: the raw result tag and the fact pointer it came from. */
export interface PremiseFlipResult {
  result: string
  fact: string
  claim_version: number
  at: string
}

/**
 * One counted decision round (store/rounds.go): the three progress counters
 * the stall already judged, plus the run-gain sum of the intent runs that
 * ended inside the round's window. Only counted rounds appear here; the
 * series is commander/operator material and never enters the decision digest.
 */
export interface RoundCell {
  activity: number
  knowledge: number
  acceptance: number
  gain: SettleGain
  /** Ended intent runs in the window without a settlement record — "not
   *  measured", never drawn as a measured zero. */
  unmeasured?: number
  at: string
}

export interface Run {
  native_subagent_calls?: number
  native_subagent_active?: number
  native_subagent_duration_ms?: number
  commander_round?: number
  note_read?: NoteRef
  note_writes?: NoteRef[]
  queued_at?: string
  execution_started_at?: string
  queue_ms?: number
  execution_ms?: number
  /** Frozen at dispatch: premise fact id → assertion version the run was based on. */
  premise_claim_versions?: Record<string, number>
  /** Frozen at dispatch: referenced/pinned fact id → ledger record revision it saw. */
  context_fact_versions?: Record<string, number>
  /** Execution-site resource references in play for this run (phase 4 projection). */
  resource_refs?: string[]
  session_id?: string
  tool_failures?: number
  id: string
  intent_id: string
  /** Who dispatched this run (operator / commander / an executor participant).
   *  Frozen at dispatch; shown as the run's provenance in the shared scene. */
  dispatched_by?: string
  node: string
  purpose?: string
  /** Requested model configuration (empty = instance default). */
  profile?: string
  /** The saved profile that actually ran, and the binding fingerprint at dispatch. */
  resolved_profile?: string
  profile_source?: 'explicit' | 'default' | 'project_worker' | 'project_strong' | string
  provider?: string
  /** Actual model: the harness's resolved value when it reported one. */
  model?: string
  usage?: TokenUsage
  /** Non-fatal problems the run recorded (evidence paths, native subagent, stalls). */
  warnings?: string[]
  /** Non-problem handoff notes (today: expected in-batch corrections). They are
   *  deliberately not counted as warnings by the board or the next prompt. */
  infos?: string[]
  /** The operator ignored this run's non-fatal handoff warnings; the rows stay
   *  in the ledger but the status page and board stop counting them. */
  warnings_dismissed?: boolean
  /** Read-only path of the archived task brief, relative to the case root. */
  brief_path?: string
  /** How the brief archive was written. Absent on old rows; `pending` is the
   *  half-written state (file may exist, ledger path did not commit), and
   *  `write_failed` means the file itself could not be written. */
  brief_archive?: BriefArchive
  /** The run this one continued (steer/handoff/wake), if any. */
  continued_from?: string
  handoff_from?: string
  handoff_version?: number
  generation?: number
  /** The intent's plan-text version this run was dispatched with (0 = unedited). */
  intent_version?: number
  status: RunStatus
  started_at: string
  /** When the current/last turn began (a resume continues the same run). */
  last_turn_started_at?: string
  ended_at?: string
  exit_reason?: string
  /** Structured reason for a canceled run (model.CancelCause*): steer / retry /
   *  park / handoff / restart / watchdog / operator / project_stop /
   *  worker_kill / pause / operator_wait / model_stall / round_timeout. */
  cancel_cause?: string
  /** The dispatch carried the WAF outbound slowdown payload: this run is the
   *  operator-resumed turn after a confirmed WAF stop. */
  waf_slowdown?: boolean
  /** How the run died, recorded by the side that saw it die: transport (the link
   *  broke), intentional (the host closed on purpose), unknown (no reason). The
   *  console reads it; it never re-derives the class from error text. */
  failure_class?: string
  /** Transport self-heal restarts of this direction in the current episode
   *  (0 = none). Shown as "网络中断，自动重跑第 N 次（上限 3）". */
  auto_resume_attempt?: number
  events: number
  declared_facts: number
  /** Last evaluator verdict of this run (null/absent = never judged). */
  eval_pass?: boolean
  /** The verdict's reason, shown next to eval_pass in the run detail. */
  eval_reason?: string
  /** Structured settlement of this run's handoff. Absent on old rows. */
  ingest?: RunIngest
  /** What this run left in the ledger, frozen at settlement. Absent on rows
   *  that never went through that settlement — absence, not a zero-output claim. */
  settle?: SettleRecord
  /** Read-time category (completed_with_output | completed_silent |
   *  failed_with_output | failed_silent | canceled). Served on the runs list
   *  wrapper; derive it from status + settle where the wrapper is not used. */
  outcome_category?: string
  /** A satisfied wait this run was started to carry; it is redelivered after an
   *  interrupted dispatch until the executor has confirmed receiving it. */
  wait_delivery?: WaitDelivery
  stop_reason?: string
  tokens?: number
  log_path?: string
  /** Peak context pressure of the run (running = live). */
  context_tokens?: number
  context_window?: number
  last_state?: string
}

/**
 * What a retry would do, before it is committed (api retry-preview).
 *
 * Resume continues the harness session recorded by the failed run (memory kept);
 * a new session discards it. Both re-inject unconfirmed messages: resume only
 * the ones the failed run had already delivered, a new session every unconfirmed
 * message of the intent.
 */
export interface RetryPreview {
  intent_id: string
  status: string
  can_resume: boolean
  /** Why resume is unavailable (no session, session gone, wrong status, …). */
  resume_error?: string
  resume_session?: string
  resume_redeliver: number
  new_session_redeliver: number
}

/** Result of POST /p/<p>/api/intents/{id}/retry (202). */
export interface RetryResult {
  intent_id: string
  run_id: string
  resume: boolean
  redelivered: number
}

export interface Instruction {
  id: string
  intent_id?: string
  text: string
  version: number
  state: 'active' | 'revoked'
  created_by: string
  source_message_id?: string
  created_at: string
  updated_at: string
}

/**
 * The one operator "下发" entry. The console sends a durable message only:
 * to the commander (`target: 'commander'`) or to one direction
 * (`target: 'intent'` + `intent_id`). Persistent instructions are composed by
 * the dedicated 操作员指令 surface (same endpoint, persistent=true), never by the
 * composer: a hint typed into chat must not silently become a standing rule.
 */
export type DirectiveTarget = 'commander' | 'project' | 'intent' | 'executors'
export type DirectiveKind = 'message' | 'instruction' | 'steer' | 'broadcast'

/** POST /api/directives. Invalid combinations are 400 `directive_invalid`:
 *  persistent+commander, one-shot+project, empty/overlong text; unknown intent
 *  is 404; a finished one-shot direction or a non-running steer is 409;
 *  a full recipient queue is 429 `message_backpressure`. */
export interface DirectiveRequest {
  text: string
  target: DirectiveTarget
  intent_id?: string
  persistent: boolean
  /** Only meaningful for one-shot intent targets; the server 409s if it is not running. */
  steer: boolean

  idempotency_key: string
}

/** The API view of one send. It is not a ledger row: the record lives in IOA;
 *  `id`/`event_id` are the application identity and `delivery_id` the IOA
 *  transport id. */
export interface SentMessage {
  id: string
  event_id?: string
  from_participant_id: string
  to_participant_id: string
  kind?: string
  text: string
  fact_refs?: string[]
  in_reply_to?: string
  status: string
  delivery_id?: string
  delivery_path?: string
  created_at: string
}

export interface DirectiveResponse {
  batch_id?: string
  total?: number
  failed?: number
  recipients?: {intent_id: string; message?: SentMessage; created: boolean; error?: string}[]
  kind: DirectiveKind
  target: DirectiveTarget
  persistent: boolean
  /** false when the idempotency key already named this directive (retry, no duplicate). */
  created: boolean
  intent_id?: string
  /** Present for kind=message: ioA accepted the record (not a read receipt). */
  delivery?: string
  message?: SentMessage
  /** Present for kind=instruction: the created/revived instruction row. */
  instruction?: Instruction
  /** Present for kind=steer: the new run continuing the same trajectory. */
  run_id?: string
  /** Present when the server turned a direction message into an escalation the
   *  commander has to answer. Absent means the commander was not told. */
  escalation?: { id: string; intent_id?: string }
}

/** 对话车道（4z，2026-12-16）：POST /api/commander/chat 的回执。操作员消息本身
 *  是一条 IOA 记录（kind=chat，服务端写），对话轮后台起跑，回复经该 run 的事件流
 *  读取。重试同 key 同文本回 created:false（此时没有 message_id——第一条消息
 *  已经在投影里）。 */
export interface CommanderChatResponse {
  run_id: string
  created: boolean
  message_id?: string
}

/** GET /api/commander/chat 的当前/最近对话轮。 */
export interface CommanderChatRound {
  run_id: string
  purpose: string
  status: string
  exit_reason?: string
  started_at?: string
  ended_at?: string
}

/** 旁路提问（4z）：一次无工具补全的问答记录，POST/GET
 *  /api/runs/{id}/side-questions。问题与答案不落账本，只存在于旁路服务与
 *  这份内存状态里。 */
export interface SideQuestionExchange {
  id: string
  run_id: string
  client_request_id: string
  question: string
  /** 流式到达：running 期间是已生成的部分。 */
  answer: string
  status: string
  error?: string
  model?: string
  sequence: number
  created_at: string
  updated_at: string
}

/** Result of POST /api/intents/{id}/continue (202): the next turn on the
 *  previous run's harness session. */
export interface ContinueIntentResult {
  intent_id: string
  run_id: string
  resumed: boolean
  continued_from: string
}

export interface Participant {
  id: string
  kind: 'intent' | 'commander' | string
  intent_id?: string
  title: string
  status?: string
  generation?: number
  run_id?: string
  profile?: string
  model?: string
  contactable: boolean
  note?: string
}

export interface Event {
	event_id?: string
	turn_id?: string
  session_id?: string
  kind: string
  at: string
  tool?: string
  role?: string
  text?: string
  ok?: boolean
  stop_reason?: string
  tokens?: number
  raw?: unknown
  /** Present on tool_result when the harness reported the call identity. */
  call_id?: string
  /** Tool execution time as the harness measured it; absent means not reported. */
  duration_ms?: number
  /** Harness status payload (compaction, context budget, …). */
  state?: string
  /** 摘要事件流的折叠帧（?mode=summary）：message_delta 整个 turn 一行、
   *  tool_summary 一次调用一行；原文行没有这个标记。 */
  folded?: boolean
  /** tool_summary：调用行的日志行号（展开区间起点）。 */
  call_line?: number
  /** tool_summary：true 表示直到流结束都没有等到配对的结果（「未返回」）。 */
  result_missing?: boolean
  /** tool_summary：参数首行（服务端从 raw 提取）。 */
  arguments?: string
  /** 事件流帧覆盖的日志行号（SSE id；折叠帧取它合并的最大行号）。 */
  line?: number
  input_tokens?: number
  output_tokens?: number
  cached_input_tokens?: number
  cache_write_tokens?: number
  usage_requests?: number
  usage_missing?: number
  context_tokens?: number
  context_window?: number
  /** Guardrail event fields (kind guardrail_decision / guardrail_review). */
  guardrail_action?: 'record' | 'review' | 'block' | string
  guardrail_reason?: string
  guardrail_tool?: string
  guardrail_state?: 'pending' | 'approved' | 'rejected' | 'expired' | 'canceled' | string
  guardrail_operation_id?: string
  guardrail_call_id?: string
}

export interface IOARecord {
  seq: number
  ioa_message_id: string
  /** IOA node id that produced the record; an addressing fingerprint, not a participant. */
  sender?: string
  created_at?: string
  observed_at: string
  error?: string
  content?: { text?: string; [key: string]: unknown }
  envelope?: {
    id?: string
    event: string
    source?: { session_id?: string; task_id?: string; node_id?: string }
    target?: { session_id?: string; task_id?: string; node_id?: string }
    interrupt?: boolean
    chain?: string[]
    agent?: { name?: string; type?: string; mode?: string; model?: string }
    status?: string
    call_id?: string
  }
}

/** One addressable participant in the project IOA projection. A session id is
 *  opaque on the wire; the projection is the only thing that maps it to a
 *  person, so an address outside this map must stay unlabelled. */
export interface IOAProjectedParticipant {
  id: string
  /** `operator` is the person at the console: an address, not a session. */
  kind: 'commander' | 'intent' | 'operator'
  intent_id?: string
  title: string
  session?: string
  run_id?: string
  generation?: number
}

/** One direct IOA message as the project projection reads it (oldest first).
 *  `from`/`to` are participant ids and stay absent when the record's address is
 *  not a project participant; the console shows the raw id instead of a guess. */
export interface IOAProjectedMessage {
  sender_node?: string
  ioa_message_id: string
  event_id?: string
  from?: string
  from_title?: string
  to?: string
  to_title?: string
  text?: string
  content_type?: string
  /** Message semantics the sender declared (question/result/notice/...). */
  kind?: string
  /** Fact ids the message cites (4zrcin writes them into IOA content). */
  fact_refs?: string[]
  created_at?: string
  refs_messages?: string[]
  in_reply_to?: string
  /** The delivery position the control plane can prove: `saved` means the
   *  record is in IOA but the target session was not live at creation;
   *  `delivered` means a live run received it into its inbox. */
  status: 'saved' | 'delivered'
  /** A later message cites this one through `refs.messages`. It is a separate
   *  marker: a reply never changes the original record's delivery status. */
  replied?: boolean
}

export interface IOAObservations {
  records: IOARecord[]
  sessions?: Record<string, string>
  /** Project participants keyed by participant id (project endpoint only). */
  participants?: Record<string, IOAProjectedParticipant>
  /** Project-scoped projection messages (project endpoint only). */
  messages?: IOAProjectedMessage[]
  cursor?: string
}

export interface BoardItem {
  id: string
  title: string
  summary?: string
  /** Fact rows only: the author/operator withdrew the record. Board lists do not
   *  carry fact verdict states (there are none). */
  withdrawn?: boolean
  kind?: string
  origin?: string
  /** Stable external identity; historical "ioa:" records describe lifecycle observations. */
  source_ref?: string
  evidence?: number
  attempts?: number
  intent_id?: string
  created_at: string
  /** Live pulse for running intents (D57). */
  pulse?: RunPulse
}

export interface RunPulse {
  tool_failures?: number
  run: string
  started_at: string
  last_event_at?: string
  idle_seconds: number
  events: number
  declared_facts?: number
  /** Last model call's context size; the live pressure bar's numerator. */
  context_tokens?: number
  /** Configured context budget at run start. */
  context_window?: number
  /** Harness status payload (compaction / context pressure). */
  state?: string
  /** Most recent meaningful event: what the run is doing, not merely "alive". */
  last_kind?: string
  last_tool?: string
  last_text?: string
}

export interface BoardView {
  generated_at: string
  case?: string
  intents: {
    total: number
    pending: number
    /** Subset of pending that carries stop fields: someone stopped it, or its
     *  last run failed. The scheduler skips it until an explicit run/retry/
     *  continue clears the fields (omitempty). */
    stopped?: number
    running: number
    /** Directions whose turn yielded for an external result or a human action. */
    waiting?: number
    done: number
    parked: number
  }
  facts: {
    notes?: number
    total: number
    with_evidence: number
    with_refs?: number
    /** Rows the author/operator withdrew: audit material, not work. */
    withdrawn?: number
    by_kind: Record<string, number>
    by_origin: Record<string, number>
  }
  evidence: number
  runs: { total: number; running: number; done: number; failed: number; canceled: number }
  /** A closed goal is neither open nor met (withdrawn by the operator). */
  goals: { total: number; met: number; closed?: number; needs_review?: GoalItem[]; open: GoalItem[] }
  /** Knowledge-table size, never its text: a playbook is not a finding (D70). */
  playbooks?: { total: number; confirmed: number; candidates: number; retired?: number;archived?:number }
  open_intents: BoardItem[]
  waiting_intents?: BoardItem[]
  running_intents: BoardItem[]
  recent_facts: BoardItem[]
  done_intents: string[]
  /** Graph-as-memory: whether each open direction's premise still stands. */
  frontier?: FrontierItem[]
  /** Supply signal for the next round: hottest facts, unconsumed first.
   *  A planning hint, not a queue; executors never receive it. */
  hot_facts?: FactHeat[]
  /** Factual port aggregate: hosts that hold a service fact on a port. */
  ports?: PortGroup[]
  /** Known-host map: what the ledger has actually seen, not the scope text. */
  coverage?: CoverageItem[]
  /** Cross-direction occupancy: which recorded entities several running
   *  directions are on, and which completed actions changed an entity without a
   *  fact recording the new state. Read-only: no lease, no gate, no refusal. */
  coordination?: Coordination
  /** Read-time provenance of directions a run closed (bounded, newest first).
   *  Commander material; the executor's projection strips it. */
  done_provenance?: DoneProvenance[]
  /** Bounded glance at coverage cells whose observations disagree, freshest
   *  first (kalman/premise.go). Commander material; same rank as the blind-spot
   *  list, and the executor's projection strips it. */
  premise_flips?: PremiseFlip[]
  /** The last counted decision rounds, oldest first (store/rounds.go). A cell
   *  exists only for a counted round: handoff and non-model rounds leave none.
   *  Commander material; never in the decision digest. */
  progress_series?: RoundCell[]
  /** Live "consider replacing or closing out this run" notes for runs whose
   *  session crossed a health threshold. Visible material, never an automatic
   *  stop or rotation. */
  run_attention?: RunAttention[]
  /** Pending directions that carry stop fields (a subset of the work above):
   *  someone stopped them, or their last run failed. */
  stopped_intents?: BoardItem[]
  /** Recent runs whose handoff settlement did not commit (bounded). */
  ingest_pending?: IngestPendingItem[]
}

/** One incomplete handoff settlement as the board/commander sees it. */
export interface IngestPendingItem {
  run: string
  intent_id?: string
  at: string
  status: string
  persisted: number
  declared: number
  pending?: PendingDeclaration[]
  reasons?: string[]
}

export interface CoverageItem {
  host: string
  services?: number
  last_seen: string
  last_intent?: string
  open?: boolean
  running?: boolean
}

export interface FrontierItem {
  id: string
  title: string
  status?: string
  /** True when the direction itself can start: it carries no stop fields.
   *  It says nothing about the mounted facts. */
  ready: boolean
  /** Mounted fact ids that are missing or withdrawn. An annotation,
   *  not a dispatch blocker. */
  blocked_on?: string[]
  last_stop?: string
  last_declared?: number
  /** Number of mounted facts (from_fact_ids) the direction cites. */
  prerequisites?: number
  /** True when the direction has no mounted fact: it can start without a prior
   *  assertion. A reference/pin is not a mounted fact and does not clear this. */
  no_premise?: boolean
  /** Mounted fact ids whose claim version changed after this direction was
   *  created. An old conclusion cannot stand in for the new assertion. */
  premise_changed?: string[]
  /** Mounted fact ids whose recorded entity belongs to a different target. It is
   *  a judgement input ("this is an analogy, not this target's evidence"),
   *  never an automatic block. */
  premise_out_of_scope?: string[]
  /** True when the direction can start beside whatever is already running:
   *  ready, no missing/withdrawn premise, and no premise still being produced
   *  by a running direction. A dispatch hint, not an admission rule. */
  independent?: boolean
  /** Read-time attention weight. It orders the frontier (the server already
   *  sorted by it); it is never an admission rule — a cold row still dispatches. */
  heat?: FrontierHeat
  /** Facts recorded after this direction was created that landed on its
   *  declared interest or a shared entity: re-read before starting, no block. */
  woken_by?: string[]
  /** Other open directions built on the same from-facts. Visible duplicate
   *  work; merging or re-aiming is the commander's / operator's call. */
  shared_premise?: string[]
  /** Read-time reliability annotations of the direction's premises, bounded
   *  (kalman/premise.go). Commander/operator material; absent on an executor's
   *  board. Missing annotations are absence, not a clean bill. */
  premise_reliability?: PremiseNote[]
  /** The direction's settled attempts, oldest first, bounded
   *  (kalman/output.go). Absent `outcome_category` = no settlement record. */
  attempts?: AttemptRow[]
  /** Open descendant directions below this one (the parent may be waiting). */
  /** Structured acceptance manifest with ledger-derived per-member status. */
  acceptance?: Acceptance
}

/** One recorded entity several directions or actions touch. */
export interface CoordinationEntity {
  entity_ref: string
  /** Running directions on this entity, by intent id (bounded). */
  running?: string[]
  running_count?: number
  /** Registered actions on this entity, newest first (bounded). */
  actions?: CoordinationAction[]
  /** Ledger write time of the newest fact recorded on this entity. */
  last_fact_at?: string
}

/** One registered external action on an entity. */
export interface CoordinationAction {
  id: string
  name?: string
  intent_id?: string
  state?: string
  updated_at?: string
}

/** A completed action whose entity has no fact recording the new state. */
export interface CoordinationUnreconciled {
  id: string
  name?: string
  entity_ref?: string
  /** no_fact: the entity has no newer fact; no_entity: the action recorded none. */
  reason?: string
  updated_at?: string
}

/** The cross-direction occupancy projection. Every list is a digest: the totals
 *  say how much the ledger holds, the rows are the bounded view. */
export interface Coordination {
  entities?: CoordinationEntity[]
  entity_total?: number
  unreconciled?: CoordinationUnreconciled[]
  unreconciled_total?: number
  /** Running directions that recorded no entity: unknown, never guessed from
   *  the title or the body. */
  running_without_entity?: string[]
}

/** One visible suggestion about a live run's session health. */
export interface RunAttention {
  run: string
  intent_id?: string
  /** Machine values, not display text: compactions / dry_eval_rounds /
   *  acceptance_stale. */
  reasons?: string[]
  detail: string
}

/** One coverage cell: a selector probed under one recorded condition. */
export interface CoverageCell {
  key: string
  host?: string
  selector_kind?: string
  selector?: string
  condition?: string
  condition_known?: boolean
  result?: string
  tested?: boolean
  fact?: string
  evidence_ids?: string[]
  claim_version?: number
}

/** The coverage projection page. Every list is bounded; next_cursor continues. */
export interface CoverageResponse {
  cells?: CoverageCell[]
  blind_spots?: CoverageCell[]
  unattributed?: CoverageCell[]
  tested?: number
  untested?: number
  hosts?: { host: string; selectors?: number; tested?: number; untested?: number }[]
  next_cursor?: number
  has_more?: boolean
  note?: string
}

/** The acceptance surface an operator declared for a goal. Empty lists mean
 *  "not declared", never "cover nothing". */
export interface GoalCoverageScope {
  hosts?: string[]
  path_prefixes?: string[]
  conditions?: string[]
  waivers?: string[]
}

/** One direction's read-time heat, with the short breakdown the tooltip shows. */
export interface FrontierHeat {
  score: number
  why?: string[]
}

/** One fact on the commander's hot-fact supply list (unconsumed first). */
export interface FactHeat {
  id: string
  kind: string
  title: string
  score: number
  consumers: number
  unconsumed: boolean
}

/** One operator-uploaded file of the project (POST /api/files). */
export interface OperatorFile {
  id: string
  name: string
  size: number
  sha256: string
  at: string
  /** Where the bytes are, relative to the project directory. */
  path: string
  url: string
  content_url: string
  /** Present only for a small text file. */
  text?: string
}

export interface OperatorFrontierItem extends FrontierItem {
  /** Who stopped this direction (operator / commander / watchdog), when it
   *  carries a stop stamp. Empty means it is queued work. */
  stopped_by?: string
  premise_issues?: { fact_id: string; reason: string }[]
  /** Premises whose original evidence is missing or damaged. Advisory only:
   *  the direction can still dispatch. */
  no_evidence_facts?: string[]
  omitted_premise_issues?: number
}

export interface GoalItem {
  id: string
  statement: string
  start?: string
  quantified_target?: string
}

export interface PortGroup {
  port: string
  hosts: string[]
  members: string[]
}

export interface DeciderStatus {
  context_tokens?: number
  context_window?: number
  context_percent?: number | null
  /** Token handoff line; present only when the 200k budget (not the window) sets it. */
  context_line?: number
  compacted?: boolean
  handoff_missing?: number
  handoff_released?: boolean
  no_action_rounds?: number
  enabled: boolean
  model?: string
  rounds: number
  tokens_total: number
  stalled: number
  last_round_at?: string
  last_wake?: string
  last_digest?: string
  last_error?: string
  last_fallback?: string
  last_actions?: DecisionAction[]
  last_notes?: string[]
  last_attention?: AttentionReason[]
  pending_attention?: AttentionReason[]
  attention_delivered?: boolean
  /** Live phase of the round in flight; present while idle too. */
  activity?: DeciderActivity
  /** Idle heartbeat cadence, for the live card's countdown copy. */
  heartbeat_seconds?: number
  /** Operator kill switch: no model calls while true. */
  paused?: boolean
  /** Why it is paused (operator, provider failure, completed engagement, restart). */
  paused_reason?: string
  /** Seconds since the decider loop started (unattended runs). */
  uptime_seconds?: number
  /** Tokens spent by dispatched runs in the last hour (recorded, not capped). */
  run_tokens_last_hour?: number
  /** Long-session cache size and how many old rounds were dropped (D56). */
  session_rounds?: number
  session_dropped?: number
  /** The time box the commander set for itself (PUT /api/commander/deadline); absent when it set none. */
  deadline?: CommanderDeadline
  /** Goal open, nothing in flight and a request waiting on the operator: which ones, and since when. */
  waiting_operator?: { requests: string[]; since: string }
}

/** The commander's own deadline (internal/store CommanderDeadline). */
export interface CommanderDeadline {
  due_at: string
  note?: string
  set_at: string
  set_by_run?: string
}

/** What the commander is doing right now (internal/decider Activity). */
export interface DeciderActivity {
  /** idle | debounce | board | model | tool | apply | paused | blocked */
  phase: string
  round?: number
  /** The wake that started this round: heartbeat / intent_done / operator … */
  wake?: string
  detail?: string
  tool?: string
  /** When the current phase began. */
  since?: string
}

/** One gap the observation points at (internal/board Finding). */
export interface GapFinding {
  kind: string
  /** The asset or surface the finding belongs to, when there is one. */
  asset?: string
  detail: string
  fact_ids?: string[]
  /** Which assertion the gap was judged on; a later row may already fill it. */
  claim_version?: number
  /** RFC3339: when that assertion says it was seen. */
  observed_at?: string
}

/** The latest read-only observation (internal/api gapObservation). It registers
 *  nothing and dispatches nothing. */
export interface GapObservation {
  /** RFC3339; empty before the first observation. */
  at: string
  /** auto */
  trigger?: string
  reason?: string
  findings?: GapFinding[]
  truncated?: number
  error?: string
}

export interface BoardResponse extends BoardView {
  operator_frontier?: OperatorFrontierItem[]
  usage?: TokenTotals
  decider: DeciderStatus
  /** Latest read-only observation: ledger gaps and untested assets. It
   *  registers and dispatches nothing; an empty `at` means the clock has not
   *  run yet. */
  gaps?: GapObservation
  project_paused?: boolean
  /** Who parked the project, as the server's machine code (PauseKind); only set
   *  while paused. A commander stop must not be inferred from the reason prose. */
  project_pause_kind?: PauseKind
  /** Board fingerprint for observation; durable attention controls model wakes. */
  digest?: string
  /** The watchdog's cadence and last sweep: observation, not policy (api.Watch). */
  guard?: {
    interval_seconds: number
    idle_timeout_seconds?: number
    started_at?: string
    completed_at?: string
    in_progress: boolean
    guard_canceled: number
    auto_redispatched: number
    activity?: {
      intent_id: string
      host_online?: boolean
      turn_ended?: boolean
      open_tools?: number
      facts: number
    }[]
    recent?: {
      run_id: string
      successor_run_id?: string
      reason?: string
      disposition?: { state: 'skipped' | 'failed'; reason: string }
    }[]
  }

  /** Re-dispatch beyond a direction's first attempt (retry/wake/steer/handoff). */
  redispatch?: RedispatchStats
  /** Latest runs' non-fatal problems, newest first (bounded by the server). */
  handoff_warnings?: HandoffWarning[]
  /** The operator's action contract (internal/api/project_actions.go): what
   *  pause/resume/append-goal would do right now and why. The console renders
   *  the buttons from this instead of deriving 「已收口」 from paused + goals. */
  project_actions?: ProjectActions
}

/** One project-level action and the machine code saying why it is (not) available. */
export interface ProjectAction {
  id: 'pause' | 'resume' | 'append_goal' | string
  enabled: boolean
  /** Stable code; copy may change, the code may not (`ok`, `nothing_to_continue`,
   *  `closeout_in_progress`, `paused_manual`, `paused_completion`, …). */
  reason_code: string
  /** One sentence for the operator, written by the backend. */
  reason: string
}

/** The counters the action decisions were read from — for explaining, not deciding. */
export interface ProjectActionFacts {
  has_ledger: boolean
  goals_total: number
  goals_met: number
  goals_open: number
  goals_closed?: number
  goals_active: number
  goals_stale_receipt?: number
  pending_directions: number
  stopped_directions?: number
  parked_directions?: number
  running_directions?: number
  unread_messages?: number
  closeout?: boolean
  deleting?: boolean
}

/** A two-sided truth ("all goals met" AND "three directions still open"). */
export interface ProjectNote {
  code: string
  text: string
}

export interface ProjectActions {
  state: {
    paused: boolean
    kind: string
    reason?: string
    restart_recovery_error?: string
    /** 只在 run_window 暂停时出现：下一次窗口启动时刻（RFC3339，带窗口时区
     *  偏移）。时刻走结构化字段，暂停原因那句话里不带时间戳。 */
    run_window_next_start?: string
  }
  facts: ProjectActionFacts
  actions: ProjectAction[]
  notes?: ProjectNote[]
}



export interface RedispatchStats {
  total: number
  /** Directions that needed at least one re-dispatch. */
  directions: number
}

export interface HandoffWarning {
  run: string
  intent_id?: string
  warnings: string[]
}

export interface DecisionAction {
  kind: string // intent|steer|say|complete|noop|error
  id?: string
  text?: string
}

/** One read the decider made before acting (D54). */
export interface DecisionTool {
  tool: string
  args?: string
  ms?: number
  error?: string
}

export interface Decision {
  context_tokens?: number
  context_window?: number
  context_percent?: number | null
  /** Token handoff line this round was measured against; absent when the window set it. */
  context_line?: number
  compacted?: boolean
  handoff?: boolean
  handoff_missing?: number
  handoff_released?: boolean
  no_action_rounds?: number
  new_facts?: number
  run_id?: string
  note_read?: NoteRef
  handoff_receipt?: NoteRef
  at: string
  round: number
  wake: string
  board_digest: string
  model?: string
  ms: number
  tokens: number
  fallback?: string
  error?: string
  actions?: DecisionAction[]
  tools?: DecisionTool[]
  /** Long-session cache size when this round was decided (D56). */
  session_rounds?: number
  session_dropped?: number
  notes?: string[]
  attention?: AttentionReason[]
  attention_through?: number
  attention_delivered?: boolean
}

export interface AttentionReason {
  code: string
  kind: string
  id: string
  intent_id?: string
  seq?: number
  version?: number
  detail: string
}

export type RuleOrigin = 'builtin' | 'instance' | 'generated'

/** One kind of the rule library: a top-level directory, its
 *  extension, source shape, layout and identity. The registry lives in the
 *  shell; the console never keeps a second list. */
export interface RuleKind {
  id: string
  label: string
  extensions: string[]
  format: string
  layout: string
  identity: 'name' | 'id' | 'key' | 'file' | 'none'
  builtin_content: boolean
  /** The kind sorts its files into one category level (fingerprints' tag). */
  category: boolean
  /** The subdirectories a routed kind writes into (proton's keys, spray,
   *  spray-proton). The operator picks one; the shell never keeps a second
   *  list. */
  routes?: string[]
  /** The kind is used per invocation and never enters the library; every
   *  write route refuses it and the pickers disable it. */
  per_call?: boolean
  /** The per-invocation spelling shown in the refusal and next to the kind. */
  per_call_hint?: string
  example?: string
}

/** The executioner's provenance block for a generated rule. */
export interface RuleGeneratedBy {
  project?: string
  intent?: string
  run?: string
  node?: string
  at?: string
}

/** One rule of the library: a rule file or one entry inside it, built in, the
 *  operator's, or the executioner's. */
export interface Rule {
  /** The kind's directory name (fingers, pocs, dicts, …). */
  kind: string
  name: string
  id?: string
  /** The instance file, relative to the library directory. */
  path?: string
  origin: RuleOrigin
  /** The node's word about who wrote the file: operator or generated. */
  source?: 'operator' | 'generated'
  generated_by?: RuleGeneratedBy
  /** The file used to live under <kind>/gen/ and was promoted. */
  promoted?: boolean
  /** An instance rule taking the place of a built-in one with the same identity. */
  covers_builtin?: boolean
  /** The fingerprints a POC names in its finger field; the scan pipeline selects a POC by them. */
  fingers?: string[]
  tags?: string[]
  /** The POC's info.classification.cve-id values, normalized by the server.
   *  Fingerprints have none. */
  cves?: string[]
  severity?: string
  protocol?: string
  /** The entry count: dictionary/rule lines, mapping keys, or the count a built-in manifest reported. */
  lines?: number
  /** The raw kind value from the node's state file (older bricks write poc/finger). */
  node_kind?: string
  /** What the node said about an instance file; empty until it reports. */
  state?: string
  reason?: string
  revision?: string
  size?: number
}

/** One page of the library plus its context: which kinds' built-ins came from
 *  the embedded fallback, and the per-kind built-in counts the node reported.
 *  A kind absent from `builtin` has no manifest and is shown as not reported. */
export interface RulesListing {
  dir: string
  rules: Rule[] | null
  matched?: number
  fallback_kinds?: string[]
  builtin?: Record<string, number>
}

/** The kinds registry (GET /api/rules/kinds). */
export interface RuleKinds {
  kinds: RuleKind[]
}

/** A rule's text, as the content endpoint returns it. */
export interface RuleContent {
  kind: string
  origin: string
  path: string
  name: string
  content: string
}

/** The answer to an explicit promote action. */
export interface RulePromotion {
  from: string
  to: string
  generated_by?: RuleGeneratedBy
}

/** One uploaded file's verdict (POST /api/rules/upload). The server explains
 *  every entry it did not import instead of silently dropping it; a conflict
 *  names what it duplicates and waits for the operator's overwrite. */
export interface RuleUploadFile {
  source: string
  target?: string
  action: 'imported' | 'skipped' | 'conflict' | 'failed'
  reason?: string
  covers_builtin?: boolean
  duplicate_of?: string
}

/** What one rules upload did, per file and in total. */
export interface RuleUploadReport {
  imported: number
  skipped: number
  conflicts: number
  paths?: string[]
  errors?: string[]
  files: RuleUploadFile[]
}

/** The GitHub rule source's saved settings. The token is never echoed; token_set
 *  says whether one is stored. */
export interface RuleSourceSettings {
  repo: string
  ref: string
  token_set: boolean
  proxy?: string
  interval_minutes: number
}

/** One node's rule sync outcome, as the pusher recorded it. */
export interface RulePushNode {
  id: string
  name: string
  revision: string
  content: 'ok' | 'failed' | 'pending'
  reload: 'ok' | 'failed' | 'pending'
  error?: string
  updated_at?: string
}

export interface RulePushStatus {
  revision: string
  triggered_at?: string
  trigger_error?: string
  nodes?: RulePushNode[]
}

export interface RuleStatusResponse {
  reported: boolean
  state?: Record<string, unknown>
  push?: RulePushStatus
}

/** The relay this control plane publishes the Hub and console through
 *  (pier-deploy.json); auth is masked by the server. */
export interface PierRelayView {
  addr: string
  auth?: string
  hub_port: number
  console_port: number
  publish_addr?: string
  join_host?: string
}

/** One published port as the running tunnel last observed it. reachable is
 *  null when it cannot be probed from this machine (a loopback bind). */
export interface PierForwardView {
  publish_port: number
  local: string
  bind?: string
  host: string
  reachable: boolean | null
}

export interface PierTunnelResponse {
  relay: PierRelayView | null
  published: { alive: boolean; forwards: PierForwardView[] } | null
}

/** One deployed node in the operator's pier list: the registry record joined
 *  with the latest heartbeat and the deployment record. */
export interface PierNodeView {
  id: string
  name: string
  scan_node: string
  host?: string
  online: boolean
  scan_running: boolean
  version?: string
  os?: string
  arch?: string
  workspace?: string
  bin?: string
  rules_revision?: string
  last_seen?: string
  service?: string
  dir?: string
  project?: string
  deployed_at?: string
}

export interface PierNodesResponse {
  nodes: PierNodeView[]
  relay: PierRelayView | null
}

/** One sync's outcome. A failure names its category in error (token, rate
 *  limit, network, validation); a skip names the file and why it was left. */
export interface RuleSourceResult {
  at: string
  commit?: string
  target?: string
  status: 'synced' | 'unchanged' | 'failed' | 'canceled'
  added: number
  updated: number
  deleted: number
  skipped: number
  skipped_files?: { path: string; reason: string }[]
  error?: string
  audit_error?: string
  note?: string
}

/** The ownership manifest and the last pass's outcome. */
export interface RuleSourceState {
  repo?: string
  ref?: string
  commit?: string
  previous_commit?: string
  synced_at?: string
  last_check_at?: string
  consecutive_failures?: number
  files?: { path: string; kind: string; sha256: string }[]
  last_result?: RuleSourceResult
}

export interface RuleSourceStatus {
  running: boolean
  phase?: string
  started_at?: string
  state: RuleSourceState
  state_error?: string
}

export interface RuleSourceResponse {
  settings: RuleSourceSettings
  status: RuleSourceStatus
}

export interface RuleSourceSyncResponse {
  started: boolean
  canceled?: boolean
  /** The commit a rollback started from. */
  rollback?: string
  status?: RuleSourceStatus
}

/** The GitHub world-knowledge source. The two sources are independent; the
 *  shapes match the rule source so the console renders them the same way. */
export interface KBSourceSettings {
  repo: string
  ref: string
  token_set: boolean
  proxy?: string
  interval_minutes: number
}

export interface KBSourceResult {
  at: string
  commit?: string
  rollback?: string
  status: 'synced' | 'unchanged' | 'failed' | 'canceled'
  added: number
  updated: number
  deleted: number
  skipped: number
  skipped_files?: { path: string; reason: string }[]
  error?: string
  audit_error?: string
  note?: string
}

export interface KBSourceState {
  repo?: string
  ref?: string
  commit?: string
  previous_commit?: string
  synced_at?: string
  last_check_at?: string
  consecutive_failures?: number
  files?: { path: string; sha256: string }[]
  last_result?: KBSourceResult
}

export interface KBSourceStatus {
  running: boolean
  phase?: string
  started_at?: string
  state: KBSourceState
  state_error?: string
}

export interface KBSourceResponse {
  settings: KBSourceSettings
  status: KBSourceStatus
}

export interface KBSourceSyncResponse {
  started: boolean
  canceled?: boolean
  rollback?: string
  status?: KBSourceStatus
}

/** The latest verifier verdict on a mirrored vuln row. The library keeps only
 *  the newest review per entry (the full history stays on the source fact), so
 *  a row can explain why it did not pass without a second request.
 *  claim_version is the assertion version the record proved: when it differs
 *  from the entry's current claim_version (after a backfill), the record no
 *  longer covers the current assertion and the detail says so. */
export interface VulnReview {
  verdict: 'pass' | 'needs_evidence' | 'reject'
  notes?: string
  verifier_run?: string
  created_at: string
  claim_version?: number
}

/** One reproduction step of the structured write-up (model.VulnStep): a
 *  one-sentence title, the operating context, the raw request block, the
 *  verbatim result, and citations into the entry's evidence list. */
export interface VulnStep {
  title: string
  context?: string
  request?: string
  result?: string
  evidence?: string[]
}

/** The structured vulnerability write-up (model.VulnDetails), declared by the
 *  executor on site. Every slot is optional: an absent section renders as
 *  absent, never filled. */
export interface VulnDetails {
  vuln_type?: string
  cwe?: string
  /** Affected assets, first entry = primary (domain/scope). */
  assets?: string[]
  urls?: string[]
  /** The one-line end-state harm the list page shows. */
  impact?: string
  /** Test accounts and session context: roles and how they were obtained,
   *  never the credentials themselves. */
  accounts?: string
  steps?: VulnStep[]
  harms?: string[]
  sample?: string
  boundary?: string
  fixes?: string[]
}

export interface VulnEntry {
  id: string
  project_id: string
  project?: string
  source_id: string
  intent_id?: string
  intent?: string
  title: string
  summary?: string
  doc?: string
  /** The writer's own base copied from the source fact (observed|inferred). The
   *  library never derives or rewrites a confidence label. */
  declared_confidence?: string
  /** Copied from the source fact when the library entry was written (the library
   *  is a projection, not a second judge): critical|high|medium|low, absent =
   *  unlabelled. */
  severity?: string
  /** The one-sentence rationale declared with the grade; absent = a grade
   *  without one, or no grade. */
  severity_note?: string
  /** The structured write-up copied from the source fact. Absent = an old row
   *  or one not written to the skeleton yet: the detail keeps its current
   *  layout for those, and the list falls back to the two-line summary. */
  profile?: VulnDetails
  /** dynamic|static, mirrored from the source fact; absent falls back to the
   *  fact default (dynamic), same as the graph inspector reads it. */
  proof?: 'dynamic' | 'static'
  /** Operator-maintained CVSS 4.0 vector, stored in the normalized form the
   *  server's Evaluate returns (default-valued metrics dropped). Score and
   *  rating come from that one evaluation, so the three never disagree, and a
   *  fact re-declaration never wipes them. */
  cvss_vector?: string
  cvss_score?: number
  /** none|low|medium|high|critical */
  cvss_rating?: string
  /** One independent review record copied from the project ledger. It is a
   *  record, not the entry's state: it changes no field of the entry. */
  review?: VulnReview
  /** The source fact's assertion version at write time. A re-declaration or a
   *  backfill raises it; comparing with review.claim_version is how the detail
   *  tells "this record proves the current assertion" from "an older one".
   *  Absent = an old row written before the field existed. */
  claim_version?: number
  /** The source fact was withdrawn: kept for audit, not as a conclusion. */
  withdrawn?: boolean
  evidence?: string[]
  evidence_dropped?: string[]
  /** Declared evidence path → library-relative copy, for the write-up's step
   *  citations. A citation that maps nowhere renders as plain text. */
  evidence_by_source?: Record<string, string>
  created_at: string
  updated_at: string
  orphaned?: boolean
}

export interface ReportCheck {
  rule: string
  ok: boolean
  detail?: string
  /** evidence_quotes only: the counts the console renders, so the文案 comes
   *  from fields instead of parsing the free-form detail. */
  quotes_total?: number
  quotes_unmatched?: number
  /** steps_consistent only: step counts the console renders from fields. */
  steps_total?: number
  steps_missing_title?: number
  steps_unresolved?: number
  /** counts_consistent only: both sides of the概况计数 comparison, keyed by
   *  the severity raw value (empty string = unlabelled). */
  counts_expected?: Record<string, number>
  counts_actual?: Record<string, number>
}

export interface ReportMeta {
  id: string
  /** What a reader must act on, not what was written when the report was
   *  generated: `stale` is recomputed on read (the ledger moved after the run),
   *  and only `ready` has a deliverable body. `draft` is still being written,
   *  `incomplete` finished but failed its own checks. */
  status: 'draft' | 'incomplete' | 'ready' | 'stale'
  /** The evidence copies hold at least one full HTTP request packet, so the
   *  replay.zip download is worth offering; stamped at generation time from
   *  the same classifier the download endpoint re-runs. */
   has_replay?: boolean
  created_at: string
  finished_at?: string
  source_digest: string
  findings: number
  run_id?: string
  checks?: ReportCheck[]
  /** `<项目名> 渗透测试报告（YYYY-MM-DD）`, assembled by code at generation
   *  time — never written by the model. Absent on reports written before the
   *  field existed: the console composes a display title (project name +
   *  date) for those, display only. */
  title?: string
  /** Conclusions per severity, counted from the frozen snapshot at generation
   *  time. Keys are the raw severity values, empty string = unlabelled.
   *  Absent on older reports: the list then shows the total only. */
  severity_counts?: Record<string, number>
  /** 非空 = 单漏洞自动报告，值是那条漏洞事实的 id；空 = 整项目报告。 */
  vuln_ref?: string
  /** Which cited conclusions moved after a stale report was written (stale
   *  reports only; ready/draft omit the field entirely). */
  changed_facts?: ReportChangedFact[]
  changed_facts_truncated?: boolean
}

/** One report citation that no longer matches the ledger. A fact the ledger
 *  no longer holds carries removed: true and no ledger_version — 0 is not a
 *  legal assertion version and must not stand in as one. */
export interface ReportChangedFact {
  fact: string
  title?: string
  report_version: number
  ledger_version?: number
  removed?: boolean
}

/**
 * The review record a report snapshot copied into one finding: the review of the
 * assertion the row describes, not the fact's state. Distinct from
 * {@link FactReview} (the ledger row): no id/fact_id, the actor is `by`, and the
 * time key is `at`.
 */
export interface ReviewRecord {
  /** pass | needs_evidence | reject — the review's own conclusion. */
  verdict: 'pass' | 'reject' | 'needs_evidence'
  notes?: string
  /** The assertion version this record proved; the row must be that version. */
  claim_version: number
  /** When the review record was written. */
  at: string
  /** Who recorded it (operator id, or "verifier" for a verifier run). */
  by?: string
  verifier_run?: string
}

/**
 * One row of a report's `findings.json` after 4.1b: a report carries only the
 * conclusion's description, how to reproduce it, the evidence files it cites
 * and the review record for that assertion. There is no fixed outline, no
 * report-side grade and no confirmed/candidate state — the console renders these
 * four things and never re-grades or fills a missing value.
 *
 * Rows written before 4.1b may still carry `verdict`/`severity`/`location`/
 * `preconditions`/`impact`/`trace`; they are ignored (the fields do not exist on
 * this type) and the four fields below are rendered with fallbacks.
 */
export interface ReportFinding {
  fact: string
  /** The assertion version the row described; absent on reports written before
   *  citations carried a version (unknown, never assumed current). */
  fact_claim_version?: number
  title: string
  description: string
  reproduction: string
  /** Evidence file paths inside the report directory (`evidence/<id>-<name>`). */
  evidence: string[]
  /** The current assertion's review record, when one exists. */
  review?: ReviewRecord
  /** The ten-section write-up copied verbatim from the fact's profile, plus
   *  the grade slots. Absent = an old report row (the四项体例): rendered as
   *  such, never force-fitted into the skeleton. */
  vuln?: ReportVulnRow
}

/** findings.json 的 vuln 键（report.VulnRow）：槽位与账本 VulnDetails 一一
 *  对应，外加随等级走的 severity 与 severity_note。步骤里的证据引用是报告内
 *  相对路径（evidence_inside 校验过的那批）。 */
export type ReportVulnRow = VulnDetails & {
  severity?: string
  severity_note?: string
}

/** Something the review queue accepted: how many were queued, how many were
 *  already being reviewed by a run in flight (not errors, just skipped). */
export interface VerifyPendingResult {
  queued: number
  skipped: number
}

/** One delivered report's citation of a fact. `claim_version` absent means the
 *  report predates versioned citations and cannot vouch for the current claim. */
export interface ReportCitationRef {
  report: string
  claim_version?: number
}

/** One live conclusion no delivered report cites at its current claim
 *  version (`unreported.items`). `previous` keeps the reports that cite an older
 *  (or unknown) version, so "v2 not covered" is not shown as "never mentioned". */
export interface ReportUnreportedFact {
  /** The fact id. The API names this key `fact`, not `id`. */
  fact: string
  title: string
  previous?: ReportCitationRef[]
}

/**
 * The precheck's second half. `unreadable` and `uncounted` are named report ids,
 * never zeroes: a report whose rows could not be read cannot prove that a fact
 * was *not* cited, and a report that failed its own checks is not a delivered
 * citation. Both therefore stay visible instead of being folded into a count.
 */
export interface ReportUnreported {
  /** Live (reportable, not withdrawn) facts no delivered report cites. */
  total: number
  /** How many rows the server will return at most. */
  limit: number
  items: ReportUnreportedFact[]
  /** The boundary note written where the figure is produced. */
  note?: string
  unreadable?: string[]
  uncounted?: string[]
  /** Delivered reports whose citations carry no assertion version. Their rows
   *  cannot count as coverage of the current claim. */
  unknown_version_reports?: string[]
}

export interface ReportEvidenceIssue {
  evidence?: string
  uri?: string
  fact_ids?: string[]
  /** missing | digest_mismatch | unreadable | no_ledger_row */
  kind: string
  detail?: string
}

/** The on-demand completeness answer (`?evidence=1`). `checked` separates a
 *  clean scan from a server that did not answer the field. */
export interface ReportEvidencePrecheck {
  checked: boolean
  missing?: ReportEvidenceIssue[]
  conflicts?: ReportEvidenceIssue[]
}

/** GET /p/<p>/api/reports/precheck, read before a report run starts.
 *
 * `reportable` is the number of live conclusions a report would carry;
 * `withdrawn` counts conclusions kept only for audit. `running` means a report
 * is already being written. `unreported` is optional because a server older
 * than that field simply does not answer it — absent means "not provided",
 * never "0 facts". `cited` is the matching count of live conclusions a delivered
 * report already cites at their current claim version (the server may omit it).
 * There is no verified/unverified/rejected count: a fact has no verdict state. */
export interface ReportPrecheck {
  reportable: number
  /** Withdrawn conclusions: kept in the ledger for audit, never in a report. */
  withdrawn?: number
  /** Live conclusions a delivered report already cites at their current claim. */
  cited?: number
  running: boolean
  unreported?: ReportUnreported
  /** Present only on the generation-time request (`?evidence=1`). */
  evidence?: ReportEvidencePrecheck
}

// ---- 资产库（4zassets；docs/assets.md）----

export type AssetCoverageState = 'tested' | 'untested' | 'outside'

export interface AssetMember {
  id: number
  type: string
  key: string
  label: string
  parent_id: number
  /** 操作员定义的归属；0 = 未归属，unit 为其名。 */
  unit_id?: number
  unit?: string
  /** 实例级身份图里的同一身份行 id；全局图未挂载或解析失败时省略。 */
  global_asset_id?: number
  attrs?: Record<string, unknown>
  first_seen: string
  last_seen: string
  coverage?: AssetCoverageState
  honeypot?: { summary?: string } & Record<string, unknown>
}

export interface AssetGroup {
  asset: AssetMember
  children: AssetMember[]
}

export interface AssetCoverage {
  tested: number
  untested: number
  outside: number
}

export interface AssetMembersResponse {
  groups: AssetGroup[]
  coverage: AssetCoverage
  truncated?: boolean
  /** 本项目库的镜像计数（页头「未镜像 / 镜像失败」的来源）。 */
  meta?: AssetMirrorMeta
}

/** 镜像计数：自本进程打开本项目库以来，成功 / 不可解析 / 失败的事实数。 */
export interface AssetMirrorMeta {
  mirrored: number
  skipped: number
  failed: number
}


/** 操作员定义的归属单位（子公司 / 部门 / 业务线）。 */
export interface AssetUnit {
  id: number
  name: string
  created_at: string
  assets: number
}

export interface AssetSourceRow {
  project_id: string
  fact_id: string
  assert_ver: number
  /** 断言事实声明的证据引用，原样列表。 */
  evidence: string[]
  status: 'active' | 'withdrawn'
  observed_at: string
}

/** 项目资产库里的一个实体（store.Asset 的 JSON）。 */
export interface LibraryAsset {
  id: number
  type: string
  key: string
  label: string
  parent_id: number
  /** 操作员定义的归属；0 = 未归属，unit 为其名。 */
  unit_id?: number
  unit?: string
  /** 实例级身份图里的同一身份行 id；全局图未挂载或解析失败时省略。 */
  global_asset_id?: number
  attrs?: Record<string, unknown>
  first_seen: string
  last_seen: string
}

/** 查询语言搜索 GET /p/<id>/api/assets 的一页。 */
export interface AssetSearchResponse {
  items: LibraryAsset[]
  next_cursor: string
  meta: AssetMirrorMeta
}

/** 项目资产库 GET /api/assets/tree 的一页。 */
export interface AssetTreeResponse {
  roots: { asset: LibraryAsset; children: LibraryAsset[] }[]
  meta: AssetMirrorMeta
}

export interface AssetReviewHit {
  type: string
  key: string
  rule?: string
  verdict?: string
}

export interface AssetCandidate {
  id: number
  origin: string
  raw: unknown
  status: 'pending' | 'evaluated' | 'registered' | 'dropped'
  priority: number
  reason?: string
  enqueued?: boolean
  evaluator?: string
  evaluated_at?: string
  review_hits?: AssetReviewHit[]
}

export interface ProjectInfo {
  id: string
  name: string
  scope?: string
  description?: string
  created: string
  intents: number
  facts: number
  evidence: number
  running: number
  /** This project's own concurrency cap; null = inherit the instance default. */
  max_runs?: number | null
  /** The cap dispatch actually enforces (the override, or --max-runs when none). */
  max_runs_effective: number
  /** This project's own commander round wall clock ("15m"); empty = inherit the
   *  instance --round-timeout, "0" = no cap (D91). */
  round_timeout?: string
}

/** Options accepted by project creation, applied before the first dispatch so the
 *  operator never has to "create → pause → edit settings → resume". Every key is
 *  optional: an absent key keeps the instance default for that project. */
export interface CreateProjectOptions {
  /** The 创建并开始 / 只创建 choice. `true` creates a live project and asks the
   *  commander for its first round; `false` creates it paused as not_started, so
   *  nothing runs until the operator starts it. */
  start?: boolean
  /** This project's own executor concurrency; 0 = unlimited, absent = inherit. */
  max_runs?: number
  /** Commander round wall clock ("15m", "0"); absent = inherit --round-timeout. */
  round_timeout?: string
}

/** A directory under the data root that did not load. The instance still serves
 *  every project that did load; these are listed so the operator can see which
 *  one is missing and why instead of silently losing it. The directory is never
 *  deleted or rewritten by the loader. */
export interface SkippedProject {
  id: string
  /** Absolute path of the directory that failed to load. */
  dir: string
  /** The loader's own error text, verbatim. */
  error: string
}

/** One vuln-library index that was set aside at boot because it could not be
 *  read as a valid index. The file is renamed (never truncated or deleted) and
 *  the instance keeps running with an empty library, so the operator has to learn
 *  about it from the UI, not from a log line. `null` means this boot
 *  quarantined nothing; an absent field means an older build answered, which
 *  must not be read as "nothing was quarantined". */
export interface VulnLibraryQuarantine {
  /** Absolute path the broken index was moved to (`…vulns.json.corrupt-<stamp>`). */
  path: string
  /** The parser's own error text, verbatim. */
  reason: string
  /** When the boot quarantined it (RFC 3339, instance clock). */
  quarantined_at: string
}

/** One whole-project transfer archive. Files carries a SHA-256 per entry; the
 *  console shows the summary, never the file list. */
export interface ProjectExportManifest {
  format: string
  version: number
  exported_at: string
  source_version?: string
  project: { id: string; name: string; created: string; schema_version: number }
  counts: { intents: number; facts: number; evidence: number; runs: number; files: number; bytes: number }
  files: { path: string; size: number; sha256: string }[]
  /** Evidence rows whose original was already gone when the package was made. */
  missing?: string[]
}

export interface ProjectExportResult {
  name: string
  /** Download path for the archive (attachment, console-authenticated). */
  url: string
  size: number
  manifest: ProjectExportManifest
}

export interface ProjectImportResult {
  project: ProjectInfo
  manifest: ProjectExportManifest
}

/** One MCP server declaration; wire shape of cyber-harness tools/mcp.ServerConfig. */
export interface MCPServerConfig {
  command?: string
  args?: string[]
  env?: Record<string, string>
  cwd?: string
  url?: string
  headers?: Record<string, string>
  /** nil/absent mounts every tool; an explicit empty list mounts none. */
  tools?: string[] | null
  startupTimeoutSeconds?: number
  timeoutSeconds?: number
}

/** GET /api/settings/check: one bounded connectivity probe. */
export interface SettingsCheck {
  probed?: boolean
  available: boolean
  error?: string
  returned_model?: string
  ms?: number
  models?: string[]
  /** "host" = measured by the live harness; "self" = the controller's own probe. */
  source?: 'host' | 'self' | string
}

/** GET /api/models: the endpoint's catalogue, read by the controller. */
export interface ModelsCatalog {
  models: string[]
  limits: Record<string, number>
  base_url: string
  provider?: string
  source?: string
}

/**
 * Read-only projection of `guardrail` in the operator's cyber.yaml.
 * The console never edits it (the operator writes the section directly), and it
 * never sees a key: only "configured" flags and the routing metadata.
 */
export interface SettingsGuardrailSummary {
  configured: boolean
  provider: string
  mode?: string
  /** What an unavailable/failed judge does: "allow" is the explicit fail-open. */
  on_error?: string
  /** Judge and record, always allow — grey rollout. */
  shadow?: boolean
  /** Tool names narrowed by the policy; empty = every tool. */
  scope?: string[]
  allow_prefixes_count?: number
  jev_configured?: boolean
  jev_custom_endpoint?: boolean
  llm?: { configured?: boolean; model?: string; base_url?: string }
  reason?: string
}

export interface SettingsGuardrailInput {
  provider: string
  llm_base_url?: string
  llm_model?: string
  llm_api_key?: string
  jev_base_url?: string
  jev_api_key?: string
  /** Judge-failure path only; empty keeps the saved value or provider default. */
  on_error?: 'allow' | 'review' | 'block'
}

/** Instance-level LLM configuration; the key itself is never returned. */
export interface SettingsView {
  base_url: string
  api_key?: string
  api_key_set: boolean
  model: string
  provider?: string
  context_window?: number
  max_tokens?: number
  configured: boolean
  /** The harness profile file the form edits (~/.cyber/cyber.yaml). */
  path: string
  /** Pre-harness settings.json, kept in sync for older binaries. */
  legacy_path?: string
  /** Set when the file exists but cannot be parsed. */
  harness_error?: string
  /** Product sections the local scan reads from extensions (masked on read). */
  mcp_servers?: Record<string, MCPServerConfig>
  search_has_key?: boolean
  search_key_count?: number
  /** The stored product section exists but cannot be parsed. */
  product_error?: string
  /** Write-only: never persisted or echoed. Empty keeps the stored key. */
  search_tavily_key?: string
  /** Write-only: remove the stored Tavily keys. */
  clear_search_key?: boolean
  /** Response-only save outcome: "online" | "restart" | "saved". */
  applied?: string
  requires_restart?: boolean
  restart_reason?: string
  /**
   * The scan node's capture-directory retention cap in bytes, shared by every
   * project on that node (traffic.body_retention_bytes). 0/absent means the
   * generated default (2 GiB) applies; this is NOT a per-project body quota.
   */
  traffic_body_retention_bytes?: number
  /** Read-only judge summary (absent on servers that predate the projection). */
  guardrail?: SettingsGuardrailSummary
  guardrail_editable?: boolean
  gateway?: SettingsGatewayView
  /** 多账号路由托管中：模型半区只读，连接与账号改走 PUT /api/llm-route。 */
  route_managed?: boolean
  /**
   * 观测导出（OTLP）环境：注入宿主子进程的 OTEL_* 键值。端点与服务名不是凭据，
   * 原样回显；只在宿主启动时注入，保存有变更会报重启。PUT 携带该键即整体替换
   * （空对象 = 全部清除），不携带 = 保持已存值。
   */
  otel_env?: Record<string, string>
  /** 可选工具组：已启用的组名。空/缺省 = 全部启用（harness 的缺省行为）。 */
  optional_tools?: string[]
  /** 可选工具组的名单与说明，来自服务端（上游装配点的枚举），前端不持有。 */
  optional_tools_all?: OptionalToolInfo[]
}

/** 一个可选工具组：harness 装配点的组名加一句面向操作员的说明。 */
export interface OptionalToolInfo {
  name: string
  label: string
}

/**
 * 技能库条目：目录名（意图 skills 字段的取值）加 frontmatter 描述。手工放进
 * skills/ 目录、没有 frontmatter 的技能描述为空。builtin = 随二进制提供的
 * 内置技能：上传覆盖与删除都被服务端拒绝（skill_builtin），界面不提供删除。
 */
export interface SkillEntry {
  name: string
  description?: string
  builtin?: boolean
}

/** POST /api/skills 的应答：装好的条目。 */
export interface SkillUploadResult {
  skill: SkillEntry
}

/**
 * Hub 眼里的生效配置（GET /api/hub-config）：引擎 ConfigView 的 protojson 原样
 * 转发，字段名跟随引擎（camelCase）。key 只报是否已配置，不回显本身。
 */
export interface HubConfigView {
  path?: string
  loaded: boolean
  llm?: {
    activeProfile?: string
    active?: HubProviderView
    providers?: HubProviderView[]
  }
}

/** ConfigView.llm.active 的形状（LLMProviderView）。 */
export interface HubProviderView {
  id?: string
  name?: string
  provider?: string
  baseUrl?: string
  apiKeyConfigured?: boolean
  model?: string
  proxy?: string
  maxTokens?: number
  contextWindow?: number
  timeout?: number
}

/** 测试连接的一项检查（POST /api/hub-config/test）。 */
export interface HubConnectionCheck {
  name: string
  ok: boolean
  latency_ms: number
  detail?: string
  error?: string
}

/**
 * The tool API gateway as the settings panel reads it. The document is the
 * masked YAML for the `gateway` section plus `cyberhub.proxy`: the harness's
 * secret fields read back as "***" and a save that posts the placeholder keeps
 * the stored value.
 */
export interface SettingsGatewayView {
  instances: number
  enabled: number
  proxy_configured: boolean
  /** A saved shape the console cannot render/edit; the file must be fixed by hand. */
  reason?: string
  /** The panel may save the section: the operator file exists and parses. */
  editable?: boolean
  document?: string
}

export interface SettingsGatewayInput {
  document: string
}

/**
 * The tool egress as the settings page reports it: the saved selection plus one
 * probe through a throwaway scan process. `probe` is a measurement (green/red);
 * `probe_error` means the check itself could not run and is not a verdict.
 */
export interface EgressStatus {
  mode: 'direct' | 'single' | 'subscription' | 'unknown'
  configured: boolean
  /** An instance name, or a proxy URL with userinfo removed. */
  egress?: string
  capture: boolean
  /** A saved shape the scan refuses at startup, or a selected instance it will
   *  not load (a disabled clash instance is accepted by name and then skipped). */
  invalid?: string
  /** The subset of `invalid` that makes the scan exit before it can dial; a
   *  probe cannot run, so the console reports a failed check, not a red probe. */
  refused?: boolean
  probe?: EgressProbe
  probe_error?: string
}

export interface EgressProbe {
  ok: boolean
  http_code?: number
  duration_ms: number
  error?: string
  at: string
  target: string
}

/** Instance-level knob that lives beside the model profile: the auxiliary gate
 *  review and report runs share. The PUT accepts exactly this one field. */
export interface RuntimeSettings {
  auxiliary_concurrency: number
  max_auxiliary_concurrency: number
}

/** Response of POST /api/auth/account: the same shape as login — a fresh
 *  bearer token and the updated account identity. The session cookie is
 *  re-issued by the same response. */
export interface AccountUpdateResult {
  token: string
  expires_at: number
  user: { uid: number; username: string }
}

export interface ImportResult {
  imported?: number
  updated?: number
  skipped?: number
  ids?: string[]
  errors?: string[]
  [k: string]: unknown
}

export interface Paged<T> {
  [k: string]: T
}

// ---- 态势（GET /api/fleet）：所有项目 + 节点的一份快照 ----

/** A direction as the fleet row list needs it (identity + live pulse). */
export interface FleetTask {
  id: string
  title: string
  node?: string
  status: IntentStatus | string
  attempts: number
  run_id?: string
  created_at: string
  pulse?: RunPulse
}

/** One bar on the fleet timeline. */
export interface FleetRun {
  id: string
  intent_id: string
  title: string
  node: string
  status: RunStatus
  purpose?: string
  stop_reason?: string
  cancel_cause?: string
  started_at: string
  ended_at?: string
  /** Last observed activity; ends a run that never recorded an end timestamp. */
  last_event_at?: string
  events: number
  tokens?: number
  declared_facts?: number
  context_tokens?: number
  context_window?: number
}

export interface TokenPoint {
  at: string
  tokens: number
  runs?: number
  /** Which node the spend happened on (empty for an unknown/legacy run). */
  node?: string
}

export interface FleetProject {
  usage?: TokenTotals
  id: string
  name: string
  scope?: string
  decider: DeciderStatus
  intents: {
    total: number
    pending: number
    /** Pending directions that carry stop fields (omitempty). */
    stopped?: number
    running: number
    /** Directions whose turn yielded for an external result or a human action. */
    waiting?: number
    done: number
    parked: number
  }
  facts: { total: number; with_evidence: number; withdrawn?: number }
  evidence: number
  goals: { total: number; met: number }
  runs: { total: number; running: number; done: number; failed: number; canceled: number }
  running: FleetTask[]
  open: FleetTask[]
  recent_runs: FleetRun[]
  /** Sparse per-minute token spend for the last three hours. */
  token_series?: TokenPoint[]
  /** The ledger's whole-run token total (same figure as `usage.total_tokens`),
   *  not the sum over the 30 rows carried in `recent_runs`. */
  tokens: number

}

export interface FleetNodeHealth {
  online: boolean
  agents?: number
  latency_ms?: number
  checked_at?: string
  error?: string
}

export interface FleetNode {
  id: string
  transport?: string
  endpoint?: string
  note?: string
  /** Directions assigned to it right now (not a health probe). */
  running: number
  health: FleetNodeHealth
}

export interface FleetResponse {
  generated_at: string
  projects: FleetProject[]
  nodes: FleetNode[]
}

export interface KBEntry {
  id: string
  title: string
  description: string
  detail: string
  commands?: string[]
  tags?: string[]
  source?: string
  created_at?: string
  applicability?: string
  source_refs?: string[]
  updated_at?: string
  /** Which layer served this copy. Built-in entries ship in the binary; remote
   *  entries come from the GitHub knowledge source; instance entries live only
   *  in <data>/kb. Candidate payloads have no layer. */
  origin?: 'builtin' | 'remote' | 'instance'
  /** A remote or instance entry shadowing a built-in entry with the same id. */
  covers_builtin?: boolean
}

export interface KBCandidate {
  id: string
  version: number
  entry: KBEntry
  reason: string
  origin?: string
  base_revision: string
  created_at: string
  updated_at: string
  published: boolean
}

export interface KBResponse {
  dir: string
  entries: KBEntry[]
  revisions: Record<string, string>
  deleted_revisions: Record<string, string>
}

export type KBCandidateInput = Pick<KBCandidate, 'entry' | 'reason'> & Partial<Pick<KBCandidate, 'id' | 'version' | 'base_revision'>>

/** The fence's judgment on one exchange, carried verbatim from the node sidecar. */
export interface TrafficVerdict {
  /** record | review | block. */
  action: string
  rule_id?: string
  reason?: string
  /** A shadow-rollout judgment: recorded, never enforced — not a real block. */
  shadow?: boolean
  /** Fallback verdict: no rule row matched. */
  default_missed?: boolean
  /** A static subresource the page pulled by itself. */
  passive?: boolean
}

/** The node's honeypot signature assessment of one target. */
export interface HoneypotVerdict {
  target: string
  tool?: string
  score: number
  hits: {
    id: string
    name: string
    confidence: number
    matches: {field: string; pattern: string; value?: string}[]
  }[]
}

export interface HTTPFlowRecord {
  ref: string
  run_id: string
  intent_id: string
  session_id?: string
  event_id: string
  flow_id: string
  method: string
  url: string
  status: number
  at: string
  complete: boolean
  error?: string
  /** The scan node never persisted the body bytes: what we show is a preview. */
  preview_only?: boolean
  /** The stored/forwarded body is shorter than the observed one. */
  truncated?: boolean
  request_bytes: number
  response_bytes: number
  operation?: {call_id?: string; operation_id?: string; resource_id?: string; correlation?: number}
  /** Absent means the node judged nothing; shadow never reads as a real block. */
  verdict?: TrafficVerdict
  /** Absent means no assessment: the brick publishes nothing on a miss. */
  honeypot?: HoneypotVerdict
}
export interface HTTPFlow {
  record: HTTPFlowRecord
  flow: {
    request?: {method?: string; url?: string; protocol?: string; headers?: {name: string; value: string}[]; body?: string}
    response?: {status_code?: number; reason_phrase?: string; headers?: {name: string; value: string}[]; body?: string}
  }
}

/** One file in the executor's case directory. */
export interface RunCaseFile {
  name: string
  size: number
}

/** One spawnable/visible worker: an intent plus the state of its latest run. */
export interface WorkerView {
  intent_id: string
  participant_id: string
  title: string
  status: string
  created_by_participant_id?: string
  node?: string
  /** Historical run metadata only: new runs no longer resolve a profile. */
  profile?: string
  resolved_profile?: string
  run_id?: string
  run_status?: string
  model?: string
  running: boolean
  /** Who stopped this direction, and why (empty when only the last run
   *  failed). Shown so a stopped row is not read as queued work. */
  stopped_by?: string
  stopped_reason?: string
  /** Why the direction was parked. Shown on the roster so a parked row is not
   *  read as queued work; empty for every non-parked row. */
  park_reason?: string
  parked_at?: string
  last_event_kind?: string
  last_event_text?: string
  last_event_at?: string
  created_at: string
  /** True while the worker may be stopped; the server decides. */
  can_kill: boolean
}

export interface WorkersResponse {
  workers: WorkerView[]
  count: number
}

export interface KillWorkerResponse {
  killed: boolean
  intent_id: string
  run_id?: string
  cancel_cause?: string
  canceled: boolean
  worker: WorkerView
}

/** One directed peer rule: From may message To (participant ids or "commander"). */
export interface PeerRule {
  from: string
  to: string
}

/** Project message-authorization policy; mode open is the default. */
export interface PeerPolicy {
  mode: 'open' | 'allowlist' | string
  allow?: PeerRule[]
}

export interface PeerPolicyResponse {
  peer_policy: PeerPolicy
  /** Effective mode, already defaulted by the server ("open" when unset). */
  mode: string
}

/** What one run was handed and what it wrote back (api/runs/{id}/context). */
export interface RunContext {
  run_id: string
  intent_id: string
  intent_title: string
  intent_status: string
  status: string
  stop_reason?: string
  tokens?: number
  prompt?: string
  steer?: string[]
  graph?: unknown
  declared?: Record<string, unknown>[]
  asks?: Record<string, unknown>[]
  files?: RunCaseFile[]
}

// ---- project documents ------------------------------------------------------
//
// A project carries three plain-text documents and nothing else: 起点 (what is
// known, who is in scope), 目标 (the falsifiable end state) and 约束 (the one
// hard line plus the cleanup obligation). They are edited whole, every save is a
// revision, and there are no entries, ids or visible/revoked states to manage.
export type DocumentKind = 'scope' | 'goal' | 'constraints'

export interface ProjectDocument {
  text: string
  /** 0 means "never edited through the API yet": the text still comes from the
   *  project (scope, built-in constraints) or the goal row, and a first save
   *  sends 0 back. */
  revision: number
  updated_at?: string
  updated_by?: string
  /** Only on `goal`: which goal this document is the statement of. The goal
   *  document has one truth (the earliest open goal), so the console can say
   *  which one an edit lands on instead of guessing. */
  goal_id?: string
}

export interface DocumentsResponse {
  documents: Record<DocumentKind, ProjectDocument>
}

export interface DocumentRevision {
  revision: number
  text: string
  /** The server sends `updated_at`/`updated_by`; a goal revision may only carry
   *  the time it was written. Missing means "not recorded", never a fake date. */
  updated_at?: string
  updated_by?: string
  /** Only on the goal document: which goal the statement belongs to. */
  goal_id?: string
  /** Unified diff against the previous revision when the server computes one. */
  diff?: string
}

export interface DocumentHistoryResponse {
  revisions: DocumentRevision[]
}

export interface DocumentSaveResponse {
  revision: number
  updated_at: string
}

// ---------------------------------------------------------------------------
// 范围围栏：项目范围规则表、每项目出口代理、
// 实例红线。字段名即节点的解析 schema（harness fork 的 Go 类型），不改名。
// ---------------------------------------------------------------------------

export type ScopeAction = 'record' | 'review' | 'block'

export interface ScopeRuleRow {
  id: string
  action: ScopeAction | string
  /** "*" 或用 | 连接的 HTTP 动词。 */
  method: string
  /** "*"、域名（含子域树）或 CIDR 网段。 */
  host: string
  /** URL 路径前缀；空即 /。 */
  path_prefix: string
}

export interface ScopeCommandRule {
  id: string
  action: ScopeAction | string
  /** "*"、域名、IP 或 CIDR 网段。 */
  target: string
  /** 命令正则；"*" 匹配全部。 */
  content: string
  desc?: string
}

export interface ScopeRulesSet {
  enabled: boolean
  default_action: ScopeAction | string
  /** 影子模式：照常打分回传，一律放行。 */
  shadow: boolean
  rules: ScopeRuleRow[]
  command?: {
    enabled: boolean
    default_action: ScopeAction | string
    rules: ScopeCommandRule[]
  }
}

export interface ScopeRulesView {
  configured: boolean
  revision: number
  updated_at?: string
  updated_by?: string
  set?: ScopeRulesSet | null
}

export interface EgressProxyView {
  configured: boolean
  revision: number
  enabled: boolean
  /** 掩码后的地址：凭据替换为 ***，带 *** 保存沿用已存凭据。 */
  url?: string
  updated_at?: string
  updated_by?: string
}

/** 每日运行窗口（4zcontrol/runwindow.Config），存在项目清单里；两个字段名就是
 *  服务端的解析 schema，不改名。 */
export interface RunWindowConfig {
  /** 配置格式版本；保存时由 lib/run-window 固定写入，表单不暴露。 */
  version: number
  /** false = 存着但不限制任何时刻。 */
  enabled: boolean
  /** 每日启动时刻 HH:MM，按 time_zone。 */
  start_time: string
  /** 每日暂停时刻 HH:MM；早于启动时刻时窗口跨午夜。 */
  pause_time: string
  /** IANA 时区名。 */
  time_zone: string
}

/** GET/PUT /api/run-window：清单里的窗口配置，null 表示没有窗口。 */
export interface RunWindowSettings {
  run_window: RunWindowConfig | null
}

/** WAF 识别策略（4zcontrol/wafpolicy.Config），存在项目清单里；字段名就是服务端
 *  的解析 schema。没有预置任何数值：三项全空等于什么都确认不了。 */
export interface WafPolicyConfig {
  /** 配置格式版本；保存时由 lib/waf-policy 固定写入。 */
  version: number
  /** 视为被封禁的响应状态码。 */
  blocked_statuses: number[] | null
  /** 视为被限流的响应状态码。 */
  rate_limited_statuses: number[] | null
  /** 挑战页特征：按子串匹配响应正文。 */
  challenge_features: string[] | null
  /** 出站最小间隔（毫秒）；缺省或 0 = 不减速。 */
  slowdown_ms?: number
}

/** GET/PUT /api/waf-policy：清单里的策略，null 表示未配置。清单里存了通不过
 *  校验的策略时原样返回，并带 waf_policy_error 说明原因。 */
export interface WafPolicySettings {
  waf_policy: WafPolicyConfig | null
  waf_policy_error?: string
}

export interface FenceCommand {
  id: string
  /** 命令正则。 */
  pattern: string
  desc?: string
  /** deny | review */
  action: string
}

export interface FenceDomain {
  id: string
  /** 域名（含子域树）或 CIDR 网段；放行名单禁 * 与 /0。 */
  host: string
}

export interface FenceConfig {
  enabled_commands: boolean
  commands?: FenceCommand[]
  enabled_domains: boolean
  domains?: FenceDomain[]
  enabled_allow_domains: boolean
  allow_domains?: FenceDomain[]
}

export interface RedlinesView {
  configured: boolean
  fence?: FenceConfig | null
}

/** 写入被整份拒绝时服务端逐字段返回的错误。field 是行内路径
 *  （如 rules[3].host），界面按它把消息放回出错的那一行。 */
export interface FieldError {
  field: string
  message: string
}

export interface LlmRouteKey {
  id: string
  connection_id: string
  label: string
  hint: string
  disabled?: boolean
}

export interface LlmRouteConnection {
  id: string
  label: string
  base_url: string
  provider?: string
  model: string
  context_window?: number
  max_tokens?: number
  disabled?: boolean
}

export interface LlmRouteRunState {
  applied_key?: string
  dormant?: string
  pending_key?: string
  last_error?: string
  last_switch?: string
  precondition?: string
  node_errors?: Record<string, string>
  tracker?: Record<string, { trips: number; cooldown_until?: string; last_error?: string }>
}

export interface LlmRouteCurrent {
  key_id?: string
  label?: string
  base_url?: string
  model?: string
  provider?: string
  /** 当前生效 Key 的后四位（"····" + 4 位）；空 = 没配 Key */
  key_hint?: string
  configured: boolean
}

export interface LlmRouteView {
  connections: LlmRouteConnection[]
  keys: LlmRouteKey[]
  pinned?: string
  /** 严格钉住：失败只冷却该号、不顺延（凭据类照旧暂停项目） */
  strict_pin?: boolean
  run: LlmRouteRunState
  managed: boolean
  current: LlmRouteCurrent
}

/** 写体：secret 只写。已知号留空 = 保留已存值；新号必须带。 */
export interface LlmRouteWrite {
  connections: LlmRouteConnection[]
  keys: Array<{
    id: string
    connection_id: string
    label: string
    api_key?: string
    disabled?: boolean
  }>
  pinned?: string
  strict_pin?: boolean
}

export interface LlmRouteSaveResult {
  saved: boolean
  managed: boolean
  run?: LlmRouteRunState
  current?: LlmRouteCurrent
}

// ---- IM 通知中心（docs/notify.md）----

export interface NotifyEventKind {
  id: string
  label: string
}

export interface NotifyChannelKind {
  id: string
  label: string
}

/** 某个通知内容类型下的细分内容项（如 GitHub 情报的命中详情）。 */
export interface NotifyEventDetail {
  key: string
  label: string
}

/** 一个通知通道。config 里的凭据回显为掩码值；原样回传=保留服务端原值。 */
export interface NotifyChannel {
  id: string
  name: string
  kind: string
  kind_label?: string
  enabled: boolean
  config: Record<string, unknown>
  secret_keys?: string[]
  destination_keys?: string[]
  /** 本通道勾选接收的通知内容类型；空数组=全部接收。 */
  events: string[]
  /** 单个通知内容类型下进一步勾选的内容项（如 GitHub 情报的命中详情）；
   *  空数组=该类型全部带上。 */
  details?: string[]
  min_severity?: string
  mode: 'realtime' | 'digest'
  rate_per_min: number
  created_at: string
  updated_at: string
}

export interface NotifyMeta {
  enabled: boolean
  base_url: string
  digest_minutes: number
  event_kinds: NotifyEventKind[]
  channel_kinds: NotifyChannelKind[]
  /** 每个通知内容类型可选的详情项；缺省表示该类型没有细分。 */
  event_details?: Record<string, NotifyEventDetail[]>
  stats: { pending: number; sent: number; failed: number; dropped: number }
}

export interface NotifyDelivery {
  id: string
  channel_id: string
  channel_name: string
  mode: 'realtime' | 'digest'
  event_kind: string
  event_label: string
  title: string
  project?: string
  severity?: string
  state: 'pending' | 'sent' | 'failed'
  attempts: number
  last_error?: string
  created_at: string
  updated_at: string
  batch_id?: string
}

// ---- 扫描作业（执行环境 → 扫描作业）----
// Hub 自己不认识项目；这里的行是本项目的提交记录，scan_id 是 Hub 侧 id。

export type ScanJobStatus =
  | 'submitting'
  | 'rejected'
  | 'queued'
  | 'running'
  | 'completed'
  | 'failed'
  | 'canceled'

export interface ScanJob {
  id: string
  request_id: string
  scan_id?: string
  target: string
  mode: string
  verify?: boolean
  sniper?: boolean
  status: ScanJobStatus
  progress?: string
  error?: string
  rejection_code?: string
  submitted_at: string
  updated_at: string
}

export interface ScanJobArtifact {
  result_id: string
  tool: string
  kind: string
  target: string
  media_type?: string
  size: number
  emitted_at: string
  loot?: {
    priority?: string
    description?: string
    tags?: string[]
    verification_status?: string
  }
}

/** 资产导入（assets.Importer.Import）的回执：gogo 服务记录 → 事实 + 证据。 */
export interface ScanAssetImportResult {
  intent_id: string
  evidence_id: string
  records: number
  hosts: number
  facts: number
}

// ---- JEV 经验库（战场知识 → 经验库；节点上的 Claim 与 Reflex，只读）----

export interface JevClaim {
  id: string
  type: string
  context: string
  options?: string[]
  source_task_id?: string
}

export interface JevReflex {
  id: string
  when?: string
  decide?: string
  observe?: string
  claim_ids?: string[]
  archived: boolean
  archive_reason?: string
}

/** 节点自己给的库视图：mode/status 是节点的配置判定，不是控制台的解读。 */
export interface JevLibrary {
  mode: string
  status: string
  revision?: string
  learning?: string
  claims: JevClaim[]
  reflexes: JevReflex[]
}

export interface JevLibraryView {
  state: 'available' | 'unavailable'
  reason?: string
  /** 路由用的会话：库在它所在节点的宿主上。 */
  session_id?: string
  checked_at: string
  attempts?: number
  library?: JevLibrary
}

// ---- GitHub 情报（全局页 ?view=github）----
// 后端契约见任务单：meta 汇总 + 查询/线索/令牌/设置四组端点。字段按契约原样
// 建模，缺省字段（如 last_error）表示「没有」而不是空字符串。

export type GithubQueryKind = 'code' | 'repositories' | 'commits' | 'issues' | 'users'

export interface GithubQuery {
  id: string
  name: string
  syntax: string
  kind: GithubQueryKind | string
  limit: number
  notify: boolean
  /** 基线时间戳；true 兼容只回布尔的实现。 */
  baseline?: string | boolean
  last_run?: string
  last_error?: string
  hits?: number
}

export interface GithubQueryInput {
  name: string
  syntax: string
  kind: string
  limit: number
  notify: boolean
}

export interface GithubTokenItem {
  label: string
  /** 掩码值，形如 ghp_…abcd；接口从不回原值。 */
  masked: string
  state: 'active' | 'invalid' | 'cooling' | string
  last_used?: string
}

export interface GithubTokens {
  count: number
  items: GithubTokenItem[]
}

/** 一条可编辑的检测规则。builtin 只影响徽标：内置规则同样可改、可停。 */
export interface GithubRule {
  id: string
  name: string
  category: string
  severity: string
  pattern: string
  entropy: number
  enabled: boolean
  builtin: boolean
}

export interface GithubRuleInput {
  id: string
  name: string
  category: string
  severity: string
  pattern: string
  entropy: number
  enabled: boolean
}

export interface GithubRulesPage {
  rules: GithubRule[]
  /** 二进制的内置规则集在实例副本之后变过，提示同步新增。 */
  builtin_changed: boolean
}

/** 草稿测试的一次命中；rule_id 固定为 draft，不落盘。 */
export interface GithubRuleHit {
  rule_id: string
  rule_name: string
  category: string
  severity: string
  match: string
  context: string
  line: number
}

export interface GithubMeta {
  enabled: boolean
  interval_minutes: number
  running: boolean
  last_run?: string
  last_error?: string
  stats: { findings: number; new: number; accepted: number; false_positive: number; queries: number }
  categories: { id: string; label: string }[]
  states: { id: string; label: string }[]
  queries: GithubQuery[]
  tokens: GithubTokens
}

export type GithubFindingStatus = 'new' | 'accepted' | 'false_positive'

export interface GithubFinding {
  id: string
  query_id: string
  kind: string
  category: string
  rule_id: string
  rule_name: string
  severity: string
  repo: string
  path: string
  ref?: string
  sha?: string
  url?: string
  /** 命中的原值（凭据等）；只在复制时读取，列表不渲染。 */
  secret?: string
  context?: string
  line?: number
  first_seen: string
  last_seen?: string
  status: GithubFindingStatus
}

export interface GithubFindingPage {
  findings: GithubFinding[]
  total: number
}

/** One DSN parsed out of a GitHub lead. The credential stays out of rendered
 *  text; it is sent only when the operator confirms a project and registers. */
export interface GithubConnectionCredential {
  password?: string
  private_key?: string
  passphrase?: string
}

export interface GithubConnectionCandidate {
  finding_id: string
  rule_id: string
  repo: string
  path: string
  line: number
  kind: string
  host: string
  port: number
  username?: string
  auth: string
  database?: string
  fingerprint?: string
  allow_write: boolean
  tls: string
  credential: GithubConnectionCredential
}

export interface GithubConnectionCandidatePage {
  candidates: GithubConnectionCandidate[]
}

export type GithubAuditLevel = 'safe' | 'suspicious' | 'dangerous' | 'pending'

export interface GithubAuditResult {
  level: GithubAuditLevel
  summary: string
  report: string
}

export interface GithubSettings {
  enabled: boolean
  interval_minutes: number
}
