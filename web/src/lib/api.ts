// One thin client over the HTTP API. Two namespaces, exactly as the server
// mounts them: instance-level endpoints (/api/projects, /api/vulns, …) and the
// project namespace (/p/<id>/api/…). See cmd/zrcin/hub.go and internal/api/api.go.

import { decodeLocationPart, locationPath } from './navigation.ts'
import { markWelcomeReturn } from './welcome.ts'

import type {
  RunWindowConfig,
  LlmRouteSaveResult,
  LlmRouteRunState,
  LlmRouteView,
  LlmRouteWrite,
  ExternalAction,
  AccessEntry, BrowserLease, OperatorRequest, AuthorizationRequest, OperatorInbox, NativeArtifact,
  IMConfigView, IMPlatform,
  NotifyChannel, NotifyDelivery, NotifyMeta,
  AppendGoalRequest, AppendGoalResult,
  Acceptance,
  BoardResponse,
  ChatResult,
  ChatTarget,
  ContinueIntentResult,
  Decision,
  DeciderStatus,
  DocumentHistoryResponse,
  DocumentKind,
  DocumentSaveResponse,
  DocumentsResponse,
  EgressProxyView,
  FenceConfig,
  DirectiveRequest,
  DirectiveResponse,
  ConsoleMessageRequest,
  ConsoleMessageResponse,
  UploadFilesResponse,
  Evidence,
  Event,
  Fact,
  FleetResponse,
  Goal,
  GuardrailPending,
  GuardrailRecordsPage,
  HubConfigView,
  HubConnectionCheck,
  GuardrailResolveResult,
  ImportResult,
  IOAObservations,
  Intent,
  IntentContextRequest,
  IntentPlanEdit,
  KBResponse,
  HTTPFlow,
  SideQuestionAnswer,
  SideQuestionList,
  AssetMembersResponse,
  AssetCandidate,
  AssetSearchResponse,
  AssetTreeResponse,
  AssetUnit,
  AssetSourceRow,
  AssetReviewHit,
  HTTPFlowRecord,
  KBEntry,
  KBCandidate,
  KBCandidateInput,
  KillWorkerResponse,
  ModelsCatalog,
  NodesResponse,
  ExecutorSpec,
  ExecutorInput,
  ExecutorTunnel,
  HubAppEntry,
  HubSessionsResponse,
  HubStatusResponse,
  Participant,
  PeerPolicy,
  PeerPolicyResponse,
  Playbook,
  PlaybooksResponse,
  Rule,
  RuleContent,
  RuleKind,
  RuleKinds,
  RulePromotion,
  RuleSourceResponse,
  RuleSourceSyncResponse,
  KBSourceResponse,
  KBSourceSyncResponse,
  RuleUploadReport,
  RulesListing,
  RedlinesView,
  ScopeRulesSet,
  ScopeRulesView,
  RulesStatus,
  ProjectExportResult,
  ProjectImportResult,
  ProjectInfo,
  WafPolicyConfig,
  SkippedProject,
  VulnLibraryQuarantine,
  CreateProjectOptions,
  ReportMeta,
  ReportFinding,
  ReportPrecheck,
  FactReview,
  FactRetest,
  RetryPreview,
  RetryResult,
  Run,
  SkillEntry,
  SkillUploadResult,
  RunSubagentsResponse,
  Notebook,
  NoteRef,
  RunContext,
  RuntimeSettings,
  AccountUpdateResult,
  EgressStatus,
  SettingsCheck,
  SettingsView,
  SettingsGuardrailInput,
  SettingsGatewayInput,
  ToolsResponse,
  RuntimeToolsResponse,
  UsageSummary,
  UsageBreakdown,
  VerifyPendingResult,
  VulnEntry,
  WorkersResponse,
  ScanJob,
  ScanJobArtifact,
  ScanAssetImportResult,
  JevLibraryView,
  GithubAuditResult,
  GithubConnectionCandidate,
  GithubConnectionCandidatePage,
  GithubFinding,
  GithubFindingPage,
  GithubFindingStatus,
  GithubMeta,
  GithubQuery,
  GithubQueryInput,
  GithubRule,
  GithubRuleHit,
  GithubRuleInput,
  GithubRulesPage,
  GithubSettings,
  GithubTokens,
} from './types'

export interface ReadPage { next_cursor?: string; has_more: boolean; total: number; snapshot_version: {epoch: string; seq: number} }

/** Per-fact counters carried with a projected page (the fact body omits
 *  evidence_ids/refs there, so the counts are the only honest source). */
export interface GraphFactMeta {
  id: string
  needs_review: boolean
  reviewed_claim_version: number
  evidence_count: number
  ref_count: number
}

export interface GraphRead extends ReadPage {
  facts: Fact[]
  intents: Intent[]
  goals: Goal[]
  edges: { source: string; target: string; kind: string }[]
  boundary: { id: string; state: string }[]
  details?: { id: string; query: string; omitted: string[] }[]
  /** Only covers the facts returned on this page. */
  fact_meta?: GraphFactMeta[]
  intents_total?: number
  facts_total?: number
  goals_total?: number
  edges_total?: number
  boundary_total?: number
}

/** GET /api/changes: the journal window after a snapshot watermark, used to
 *  tell the operator "there are new changes, refresh" without polling the graph. */
export interface ChangePage {
  changes: { seq: number; kind: string; id: string; at: string }[]
  next_cursor?: string
  has_more: boolean
  high_watermark: { epoch: string; seq: number }
  pending: number
}

export interface FactRead extends ReadPage { facts: Fact[] }

export class ApiError extends Error {
  status: number
  /** Structured error code from the server (`{"error": "...", "code": "peer_denied"}`). */
  code?: string
  /** Parsed JSON body, for endpoints whose errors carry more than a message/code
   *  (append-goal: needs_human / retryable / pause_reason). */
  body?: unknown
  constructor(status: number, message: string, code?: string, body?: unknown) {
    super(message)
    this.status = status
    this.code = code
    this.body = body
  }
}

/**
 * Operator-facing message for an intent action refusal. `stopped_by_operator`
 * is the server's 409 fence for an operator-stopped direction: surface its
 * code and text so the caller knows why the entry was refused.
 */
export function formatIntentActionError(error: unknown): string {
  if (error instanceof ApiError) {
    if (error.code === 'stopped_by_operator') {
      return `操作员停止拦截（stopped_by_operator）：${error.message || '该意图已由操作员停止，需由操作员决定是否继续或重试。'}`
    }
    return error.message
  }
  return error instanceof Error ? error.message : String(error)
}

/**
 * Optional transport controls for one API read or write.
 *
 * `signal` cancels the request (fetch rejects with the signal's reason, an
 * `AbortError`); `timeoutMs` adds a deadline for that one request. Existing
 * callers pass neither and keep the current behavior exactly.
 */
export interface RequestOptions {
  signal?: AbortSignal
  timeoutMs?: number
}

/**
 * One AbortSignal from the caller's options.
 *
 * `AbortSignal.timeout()` aborts with a `TimeoutError`, not an `AbortError`, and
 * `AbortSignal.any()` is only Newly Available (Chrome 116+): when it is missing
 * the caller's signal wins and the deadline degrades to "no deadline" instead of
 * losing cancellation. No timer is created unless `timeoutMs` is requested, so
 * debounced/streamed reads keep their existing lifetime.
 */
export function abortSignalFor(options?: RequestOptions): AbortSignal | undefined {
  const timeout =
    options?.timeoutMs && options.timeoutMs > 0 ? AbortSignal.timeout(options.timeoutMs) : undefined
  if (!options?.signal) return timeout
  return timeout && typeof AbortSignal.any === 'function'
    ? AbortSignal.any([options.signal, timeout])
    : options.signal
}

/** `?a=1&b=2` suffix for one request; absent/empty values are omitted and values
 *  are form-encoded by URLSearchParams instead of being concatenated by hand. */
function queryString(params: Record<string, string | number | boolean | undefined>): string {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === '') continue
    search.set(key, String(value))
  }
  const text = search.toString()
  return text ? `?${text}` : ''
}

/** The project this page is looking at: /p/<id>/…, or "" before one is chosen. */
export function projectID(): string {
  const m = /^\/p\/([^/]+)/.exec(window.location.pathname)
  return m ? decodeLocationPart(m[1]) : ''
}

/** Base of the project namespace, "" when the URL carries no project. */
function pbase(): string {
  const id = projectID()
  return id ? `/p/${encodeURIComponent(id)}` : ''
}

export function redirectToLogin(): void {
  // 登录成功回来后播一次登录转场（lib/welcome.ts，单会话一次）。
  markWelcomeReturn()
  const params = new URLSearchParams({ next: locationPath() })
  window.location.assign(`/login?${params}`)
}

async function request<T>(
  url: string,
  init?: RequestInit,
  json = true,
  options?: RequestOptions,
): Promise<T> {
  const res = await fetch(url, {
    ...init,
    signal: abortSignalFor(options) ?? init?.signal,
    headers: json ? { 'Content-Type': 'application/json', ...(init?.headers ?? {}) } : init?.headers,
  })
  const text = await res.text()
  let body: unknown = null
  if (text) {
    try {
      body = JSON.parse(text)
    } catch {
      body = text
    }
  }
  if (!res.ok) {
    if (res.status === 401) {
      redirectToLogin()
      throw new ApiError(401, '需要登录')
    }
    const msg =
      body && typeof body === 'object' && 'error' in body
        ? String((body as { error: unknown }).error)
        : `HTTP ${res.status}`
    // The collaboration endpoints attach a machine-readable code (peer_denied,
    // worker_forbidden, ...) so the console can show the reason instead of
    // guessing from the prose.
    const code =
      body && typeof body === 'object' && typeof (body as { code?: unknown }).code === 'string'
        ? (body as { code: string }).code
        : undefined
    throw new ApiError(res.status, msg, code, body)
  }
  return body as T
}

/**
 * Why a body read was refused. The server explains itself in `{"error": "..."}`
 * — a report body is withheld while its checks fail or the ledger moved, and
 * that reason is what the operator has to see. Falling back to "could not read"
 * would hide the gate behind a transport-looking failure.
 */
async function refusal(res: Response, fallback: string): Promise<ApiError> {
  const body: unknown = await res.json().catch(() => null)
  const reason =
    body && typeof body === 'object' && 'error' in body ? String((body as { error: unknown }).error) : ''
  return new ApiError(res.status, reason || fallback, undefined, body)
}

const get = <T>(url: string, options?: RequestOptions) => request<T>(url, undefined, true, options)
const post = <T>(url: string, body?: unknown, options?: RequestOptions) =>
  request<T>(url, { method: 'POST', body: body === undefined ? undefined : JSON.stringify(body) }, true, options)
const put = <T>(url: string, body?: unknown, options?: RequestOptions) =>
  request<T>(url, { method: 'PUT', body: JSON.stringify(body) }, true, options)
const patch = <T>(url: string, body?: unknown, options?: RequestOptions) =>
  request<T>(url, { method: 'PATCH', body: JSON.stringify(body) }, true, options)
const del = <T>(url: string, options?: RequestOptions) =>
  request<T>(url, { method: 'DELETE' }, true, options)
// The archive is the request body, not a JSON field: a project can be hundreds
// of MB, and decoding it as base64 would add a third copy in the page.
const upload = <T>(url: string, file: Blob) =>
  request<T>(url, { method: 'POST', body: file, headers: { 'Content-Type': 'application/zip' } }, false)

// ---- instance: projects, vuln library, health ----

export interface HeraldAsset {
  name: string
  url: string
  sha256?: string
  os?: string
  arch?: string
  size?: number
}

export interface HeraldStatus {
  state: 'unknown' | 'up_to_date' | 'update_available' | 'check_failed'
  current: { tag: string; commit?: string; build_time?: string; dirty?: boolean }
  latest?: {
    tag: string
    commit?: string
    url?: string
    notes?: string
    published_at?: string
    assets?: HeraldAsset[]
  }
  checked_at?: string
  reason?: string
  stale?: boolean
  update_available: boolean
  prepared?: string
  verified?: boolean
}

export const api = {
  externalActions: () => get<{actions: ExternalAction[]}>(`${pbase()}/api/actions`),
  resolveAction: (id: string, body: {version:number;state:'completed'|'unknown';result:string;result_ref?:string}) =>
    post<ExternalAction>(`${pbase()}/api/actions/${encodeURIComponent(id)}/result`, body),
  access: () => get<{ access: AccessEntry[] }>(`${pbase()}/api/access`).then(r => r.access),
  createAccess: (body: {name?: string; kind: string; origin?: string; note?: string; cdp_url?: string; intent_id?: string; request_id?: string; material?: unknown}) => post<AccessEntry>(`${pbase()}/api/access`, body),
  deleteAccess: (id: string) => del<{deleted: boolean}>(`${pbase()}/api/access/${encodeURIComponent(id)}`),
  browserAction: (id: string, action: 'open' | 'inspect' | 'save' | 'detach', lease_id: string) => post<{returned: boolean; output: string; verified: boolean; access?: AccessEntry}>(`${pbase()}/api/access/${encodeURIComponent(id)}/browser`, {action, lease_id}),
  browserLease: (id: string, body: {action: 'acquire' | 'release' | 'recover'; lease_id?: string; note?: string; confirmed_idle?: boolean}) => post<{lease?: BrowserLease; released?: boolean}>(`${pbase()}/api/access/${encodeURIComponent(id)}/lease`, body),
  operatorRequests: () => get<{requests: OperatorRequest[]}>(`${pbase()}/api/operator-requests`).then(r => r.requests),
  operatorInbox: () => get<OperatorInbox>(`${pbase()}/api/operator-inbox`),
  // Tool approval is project-level and operator-only (a harness session gets
  // 403): the host holds the intercepted call until the operator answers. The
  // pending read is a 200 projection with state "available" | "unavailable", so
  // "no guardrail configured" renders as a state instead of an error.
  guardrailPending: (session = '', options?: RequestOptions) =>
    get<GuardrailPending>(`${pbase()}/api/guardrail/pending${queryString({ session })}`, options),
  // 旁路提问（docs/04「旁路提问」）：操作员专用；会话 id 路由到节点。
  sideQuestionAsk: (sessionID: string, question: string, options?: RequestOptions) =>
    post<SideQuestionAnswer>(`${pbase()}/api/sessions/${encodeURIComponent(sessionID)}/side-question`, { question }, options),
  sideQuestions: (sessionID: string, options?: RequestOptions) =>
    get<SideQuestionList>(`${pbase()}/api/sessions/${encodeURIComponent(sessionID)}/side-questions`, options),
  sideQuestionSettings: (options?: RequestOptions) =>
    get<{ per_session_quota: number }>(`/api/settings/side-question`, options),
  // 资产库（docs/assets.md）：本项目自己的库，全部走项目面。成员/覆盖/候选、
  // 查询语言搜索、tree、详情、单位、导出与重建同在 /p/<id>/api/assets 下；
  // 参与者面另有只读查询与评估。
  assetMembers: () =>
    get<AssetMembersResponse>(`${pbase()}/api/assets/members`),
  assetCandidates: (status: string) =>
    get<{ candidates: AssetCandidate[] }>(`${pbase()}/api/assets/candidates${status ? `?status=${encodeURIComponent(status)}` : ''}`),
  evaluateAssetCandidate: (id: number, body: { priority: number; reason: string; enqueued: boolean }) =>
    post<{ id: number; status: string }>(`${pbase()}/api/assets/candidates/${id}/evaluate`, body),
  registerAssetCandidate: (id: number, confirm: boolean) =>
    post<{ status: string; checked?: string[]; recorded?: unknown[]; pending?: unknown[]; rejected?: unknown[]; review_hits?: AssetReviewHit[] }>(
      `${pbase()}/api/assets/candidates/${id}/register${confirm ? '?confirm=1' : ''}`,
    ),
  dropAssetCandidate: (id: number) =>
    post<{ id: number; status: string }>(`${pbase()}/api/assets/candidates/${id}/drop`),
  assetSearch: (expr: string) =>
    get<AssetSearchResponse>(`${pbase()}/api/assets${expr ? `?expr=${encodeURIComponent(expr)}` : ''}`),
  assetTree: () =>
    get<AssetTreeResponse>(`${pbase()}/api/assets/tree`),
  assetDetail: (id: number) =>
    get<{ id: number; sources: AssetSourceRow[] }>(`${pbase()}/api/assets/${encodeURIComponent(String(id))}`),
  assetUnits: () => get<{ units: AssetUnit[] }>(`${pbase()}/api/assets/units`),
  assetUnitCreate: (name: string) => post<AssetUnit>(`${pbase()}/api/assets/units`, { name }),
  assetUnitDelete: (id: number) => del<{ id: number; deleted: boolean }>(`${pbase()}/api/assets/units/${id}`),
  assetUnitAssign: (id: number, unitId: number) => post<{ id: number; unit_id: number }>(`${pbase()}/api/assets/${encodeURIComponent(String(id))}/unit`, { unit_id: unitId }),
  assetExportUrl: (expr: string) => `${pbase()}/api/assets/export${expr ? `?expr=${encodeURIComponent(expr)}` : ''}`,
  assetRebuild: () => post<{ rebuilt: boolean; facts: number; projects: number }>(`${pbase()}/api/assets/rebuild?confirm=assets`),
  saveSideQuestionSettings: (per_session_quota: number, options?: RequestOptions) =>
    put<{ per_session_quota: number }>(`/api/settings/side-question`, { per_session_quota }, options),
  // A 409 (state "failed" | "unavailable") is an answer, not a transport error:
  // it still carries the host's reason and the console shows it in place.
  guardrailResolve: async (body: { session_id: string; operation_id: string; approve: boolean; reason?: string }) => {
    try {
      return await post<GuardrailResolveResult>(`${pbase()}/api/guardrail/resolve`, body)
    } catch (e) {
      if (e instanceof ApiError && e.status === 409 && e.body && typeof e.body === 'object' && 'state' in e.body) {
        return e.body as GuardrailResolveResult
      }
      throw e
    }
  },
  // 已做出的审批决定（operator-only，来源是各运行日志的 resolve 事件）。
  // 无游标：翻页把 limit 抬高一档重取，服务端重扫本地日志文件，成本低。
  guardrailRecords: (limit = 50, options?: RequestOptions) =>
    get<GuardrailRecordsPage>(`${pbase()}/api/guardrail/records${queryString({ limit })}`, options),
  updateOperatorRequest: (id: string, body: {action: string; asset: string; impact: string; authorization: string}) =>
    put<{request: AuthorizationRequest}>(`${pbase()}/api/operator-requests/${encodeURIComponent(id)}`, body).then(r => r.request),
  resolveOperatorRequest: (id: string, resolution: string) =>
    post<{request: AuthorizationRequest}>(`${pbase()}/api/operator-requests/${encodeURIComponent(id)}/resolve`, {resolution}).then(r => r.request),
  requestOperatorDetails: (id: string) =>
    post<{request: AuthorizationRequest; woken: boolean}>(`${pbase()}/api/operator-requests/${encodeURIComponent(id)}/request-details`, {}),
  completeOperator: (intent: string, request_id: string, response: string, resolution: 'completed' | 'unavailable' = 'completed') => post<{accepted: boolean}>(`${pbase()}/api/intents/${encodeURIComponent(intent)}/operator/complete`, {request_id, response, resolution}),
  artifacts: (query = '') => get<{artifacts: NativeArtifact[]}>(`${pbase()}/api/artifacts${queryString({ q: query, limit: 100 })}`).then(r => r.artifacts),
  artifactURL: (ref: string) => `${pbase()}/api/artifacts/data${queryString({ ref })}`,
  health: (options?: RequestOptions) => get<{ ok: boolean; executor: string }>(`${pbase()}/api/health`, options),
  version: () => get<{ version: string; commit?: string; build_time?: string; dirty?: boolean }>('/api/version'),
  updateCheck: (refresh = false) => get<HeraldStatus>(`/api/update/check${refresh ? '?refresh=1' : ''}`),
  updatePrepare: () => post<HeraldStatus>('/api/update/prepare', {}),

  // The offline knowledge library is instance-level: every project reads the
  // same world knowledge, so it is not under /p/<id>/ either.
  kb: () => get<KBResponse>('/api/kb'),
  kbSource: () => get<KBSourceResponse>('/api/kb/source'),
  saveKBSource: (body: {
    repo: string
    ref: string
    token?: string
    clear_token?: boolean
    proxy?: string
    interval_hours: number
  }) => put<KBSourceResponse>('/api/kb/source', body),
  syncKBSource: () => post<KBSourceSyncResponse>('/api/kb/source/sync', {}),
  cancelKBSource: () => post<KBSourceSyncResponse>('/api/kb/source/cancel', {}),
  rollbackKBSource: () => post<KBSourceSyncResponse>('/api/kb/source/rollback', {}),
  kbCandidates: () => get<{candidates: KBCandidate[]}>('/api/kb/candidates').then(r => r.candidates),
  saveKBCandidate: (body: KBCandidateInput) => body.id
    ? put<KBCandidate>(`/api/kb/candidates/${encodeURIComponent(body.id)}`, body)
    : post<KBCandidate>('/api/kb/candidates', body),
  publishKB: (id: string, version: number) => post<KBEntry>(`/api/kb/candidates/${encodeURIComponent(id)}/publish`, {version}),
  reloadKB: () => post<{entries: KBEntry[]}>('/api/kb/reload'),
  deleteKB: (id: string, revision: string) => request<{deleted: boolean}>(`/api/kb/entries/${encodeURIComponent(id)}`, {method:'DELETE', body:JSON.stringify({revision})}),
  deleteKBCandidate: (id: string, version: number) => request<{deleted: boolean}>(`/api/kb/candidates/${encodeURIComponent(id)}`, {method:'DELETE', body:JSON.stringify({version})}),
  playbookSource: (project: string, id: string) => get<Playbook>(`/p/${encodeURIComponent(project)}/api/playbooks/${encodeURIComponent(id)}`),
  nominatePlaybookKB: (project: string, id: string, body: KBCandidateInput & {source_updated_at: string}) => post<KBCandidate>(`/p/${encodeURIComponent(project)}/api/playbooks/${encodeURIComponent(id)}/kb-candidate`, body),

  // The LLM settings are instance-level: the decider and every local harness
  // run read them, so they are not under /p/<id>/.
  settings: () => get<SettingsView>('/api/settings'),
  saveSettings: (body: Partial<SettingsView>) => put<SettingsView>('/api/settings', body),
  saveGuardrail: (body: SettingsGuardrailInput) => put<SettingsView>('/api/settings/guardrail', body),
  // The tool API gateway: the `gateway` section plus `cyberhub.proxy` as YAML.
  // Secrets read back masked; a changed save needs the host restart.
  saveGateway: (body: SettingsGatewayInput) => put<SettingsView>('/api/settings/gateway', body),
  // The tool egress: saved selection plus the last probe through a throwaway
  // scan process. `cached` never starts work (the rail chip polls it on every
  // page); `probe` runs one now (the settings panel's mount and 检测 button).
  // Operator-only; a harness session gets 404.
  egress: (mode: 'cached' | 'probe' = 'cached') => get<EgressStatus>(`/api/egress${mode === 'probe' ? '?probe=1' : ''}`),
  // The instance-level gate shared by verifier and report runs. It is not a
  // project setting: one value bounds every project's auxiliary calls. The same
  // endpoint retunes the instance defaults for intent concurrency.
  runtimeSettings: () => get<RuntimeSettings>('/api/runtime-settings'),  // Every field is optional and independent: an omitted one keeps its stored
  // value (a PUT body is never a full replacement).
  saveRuntimeSettings: (body: { auxiliary_concurrency?: number; max_runs?: number | null; max_workers?: number | null }) =>
    put<RuntimeSettings>('/api/runtime-settings', body),
  // 技能库（实例级，操作员专属）：意图的 skills 字段按这里的目录名解析。
  // 重名上传返回 409 skill_exists，带上 overwrite=true 才整目录覆盖。
  skills: (options?: RequestOptions) =>
    get<{ skills: SkillEntry[] }>('/api/skills', options).then((r) => r.skills ?? []),
  uploadSkill: (file: File, overwrite = false) =>
    upload<SkillUploadResult>(`/api/skills${overwrite ? '?overwrite=true' : ''}`, file),
  deleteSkill: (name: string) =>
    del<{ deleted: boolean; name: string }>(`/api/skills/${encodeURIComponent(name)}`),
  // The operator's self-service account card: rename and re-password, each
  // closed by the current password. The server re-issues the session on
  // success, so the login survives both changes.
  updateAccount: (body: { currentPassword: string; username?: string; newPassword?: string }) =>
    post<AccountUpdateResult>('/api/auth/account', body),
  // Hub 实际生效的配置视图（引擎 protojson 原样转发）与外部依赖连通性。操作员
  // 专属；503 host_unavailable 表示本机没有可拨号的宿主管理端点。
  hubConfig: (options?: RequestOptions) =>
    get<{ config: HubConfigView }>('/api/hub-config', options).then((r) => r.config),
  testHubConnection: (options?: RequestOptions) =>
    post<{ checks: HubConnectionCheck[] }>('/api/hub-config/test', {}, options).then((r) => r.checks ?? []),
  // One explicit connectivity check. Without a body it probes the saved
  // effective gateway; with a candidate document (the check-then-save flow)
  // it probes the draft instead — blanks resolve server-side from the stored
  // record named by connection_id, its usable key included. The key stays on
  // the server; probed/ms/models/source are server metadata: source "host"
  // means the live harness measured it, "self" the controller's probe.
  checkModel: (
    candidate?: { base_url?: string; api_key?: string; model?: string; provider?: string; connection_id?: string },
    options?: RequestOptions,
  ) => post<SettingsCheck>('/api/settings/check', candidate, options),
  // LLM 账号链（多账号路由）：读面只有 hint；写体 secret 只写，已知号留空 =
  // 保留已存值。PUT 的响应说 saved/queued，从不说节点已接受（确认在管理器里）。
  // 空链时服务端把两个 nil slice 编码成 null；在传输边界对齐到 TS 契约，
  // 设置卡与页头开关拿到的永远是数组（否则 keys.length 在空实例上抛错）。
  llmRoute: async () => {
    const view = await get<LlmRouteView>('/api/llm-route')
    return { ...view, connections: view.connections ?? [], keys: view.keys ?? [] }
  },
  saveLlmRoute: (body: LlmRouteWrite) => put<LlmRouteSaveResult>('/api/llm-route', body),
  resetLlmRoute: (body: { key_id?: string; connection_id?: string } = {}) =>
    post<{ reset: boolean }>('/api/llm-route/reset', body),
  /** 休眠路由的显式接管（POST /api/llm-route/readopt）：清掉休眠，下一次巡检
   *  把链上选中的号推给宿主。应答只表示请求已入队，节点接受与否看随后 GET 的
   *  run（applied_key / pending_key / last_error）。 */
  readoptLlmRoute: () => post<{ readopt: boolean; run?: LlmRouteRunState }>('/api/llm-route/readopt'),
  // The endpoint's own catalogue, read by the controller (the API key never
  // leaves the server). An empty list is not an answer: the call fails instead.
  models: () => get<ModelsCatalog>('/api/models'),


  // The instance default for --max-runs rides along so the project-concurrency
  // form can show "inherit N" instead of guessing; round_timeout_seconds is the
  // same thing for --round-timeout (0 = unlimited).
  projectIndex: () =>
    get<{
      projects: ProjectInfo[]
      max_runs: number
      round_timeout_seconds: number
      /** Data-root directories that did not load: the instance keeps serving the
       *  rest, so this is how "a project is missing" becomes visible. */
      skipped_projects?: SkippedProject[]
      /** A vuln-library index set aside at boot. `null` = nothing quarantined this
       *  boot; the console shows it so an empty search is not mistaken for an
       *  empty library. */
      vuln_library_quarantine?: VulnLibraryQuarantine | null
    }>('/api/projects'),
  projects: () => api.projectIndex().then((r) => r.projects),
  // The 态势 page: one instance-wide snapshot instead of N board requests.
  fleet: () => get<FleetResponse>('/api/fleet'),
  // An operator-authored engagement: 起点 becomes the project brief (scope),
  // 终点 becomes the single endpoint goal. The commander does not derive either.
  //
  // `start` is the 创建并开始 / 只创建 choice: true asks the control plane for the
  // first commander round as part of creation; false creates the engagement
  // paused as not_started, so nothing runs until the operator starts it.
  //
  // The options are applied before the first dispatch, so a project can start with
  // its own concurrency/timeout instead of "create, pause,
  // edit settings, resume". Omitted keys keep today's behaviour exactly (empty
  // object spreads to no fields); `max_runs: 0` means unlimited, and an empty
  // `round_timeout` means "inherit the instance flag".
  createProject: (
    name: string,
    start: string,
    end = '',
    description = '',
    options: CreateProjectOptions = {},
  ) => post<ProjectInfo>('/api/projects', { name, scope: start, goal: end, description, ...options }),
  // Every field is optional server-side: omitted keeps the current value, and
  // max_runs: null restores the instance default.
  // round_timeout: "" inherits --round-timeout, "15m"/"0" set
  // the project's own commander round wall clock (0 = unlimited).
  // The brief and the constraint document are NOT editable here any more: they are
  // the `scope`/`constraints` documents (PUT /api/documents/{kind} with a
  // revision), and the server answers 400 document_write_moved for them. Retired
  // fields are rejected with 400, not silently ignored.
  updateProject: (
    id: string,
    body: {
      max_runs?: number | null
      round_timeout?: string
      run_window?: RunWindowConfig | null
      waf_policy?: WafPolicyConfig | null
    },
  ) => put<ProjectInfo>(`/api/projects/${encodeURIComponent(id)}`, body),
  deleteProject: (id: string) =>
    del<{ deleted: string; vulns_kept: number; projects: number }>(
      `/api/projects/${encodeURIComponent(id)}${queryString({ confirm: id })}`,
    ),
  // Whole-project transfer. Export refuses a running project server-side: the
  // archive must describe one committed state, so the button first tells the
  // operator to pause. Import is an upload of the .twproj file.
  exportProject: (id: string) =>
    post<ProjectExportResult>(`/api/projects/${encodeURIComponent(id)}/export`),
  projectExportURL: (name: string) => `/api/exports/${encodeURIComponent(name)}`,
  importProject: (file: File) => upload<ProjectImportResult>('/api/projects/import', file),

  // The instance library. `total` is the whole library; `matched` is how many
  // rows satisfy the current project/text filter (ignoring limit). The project
  // page reads the same list with a fixed project. Additive, so an older server
  // without `matched` still renders (see Vulns.tsx).
  vulns: (params: { project?: string; q?: string; limit?: number } = {}) => {
    const suffix = queryString({
      project: params.project,
      q: params.q,
      limit: params.limit || undefined,
    })
    return get<{ vulns: VulnEntry[]; total: number; matched?: number; active?: number }>(`/api/vulns${suffix}`)
  },
  vulnEvidenceURL: (path: string) => `/api/vulns/evidence/${path.split('/').map(encodeURIComponent).join('/')}`,
  // 评分是操作员手工字段：非法向量 400 带库的原因上屏，合法返回保存后的整条
  // 条目（规范化向量、分数、等级一起），界面只渲染服务端算出的那份。
  vulnSetVector: (id: string, vector: string) =>
    put<VulnEntry>(`/api/vulns/${encodeURIComponent(id)}/vector`, { vector }),
  // Saving a library evidence copy is an explicit second request: the plain URL
  // answers inline (preview), this one asks the server for an attachment.
  vulnEvidenceDownloadURL: (path: string) => `${api.vulnEvidenceURL(path)}${queryString({ download: 1 })}`,

  // ---- project: execution locations and their binding (docs/14-nodes.md) ----

  nodes: () => get<NodesResponse>(`${pbase()}/api/nodes`),
  // shared=false answers for a node declared without a shared case directory:
  // the start command then carries --evidence (evidence return) and no mount
  // is needed — inputs travel with each turn.
  nodeJoin: (shared = true) =>
    get<{server_url:string;args:string[];workspace:string;note:string}>(`${pbase()}/api/nodes/join${shared ? '' : '?shared=false'}`),
  setNodes: (nodes: string[], def: string) =>
    put<NodesResponse>(`${pbase()}/api/nodes`, { nodes, default: def }),

  // ---- 执行器舰队（executorctl）：登记远程机器、预览接入命令、SSH 一键部署。
  executors: () => get<{ executors: ExecutorSpec[] }>(`${pbase()}/api/executors`),
  createExecutor: (input: ExecutorInput) => post<{ executor: ExecutorSpec }>(`${pbase()}/api/executors`, input),
  deleteExecutor: (id: string) => del<{ deleted: string }>(`${pbase()}/api/executors/${encodeURIComponent(id)}`),
  deployExecutor: (id: string) => post<{ command: string; output?: string; mode: 'ssh' | 'command'; tunnel: ExecutorTunnel }>(`${pbase()}/api/executors/${encodeURIComponent(id)}/deploy`, {}),
  previewExecutorCommand: (params: { id?: string; os: string; arch: string; run_mode: string }) => {
    const q = queryString({ id: params.id, os: params.os, arch: params.arch, run_mode: params.run_mode })
    return get<{ command: string; tunnel: ExecutorTunnel }>(`${pbase()}/api/executors/preview${q}`)
  },

  // ---- Hub admin face (operator-only): roster, guarded delete, self-report
  // and the Hub UI entry. The Hub token equals a shell on this machine, and
  // the entry endpoint hands it out verbatim (no-store): the console shows it
  // on demand, never rendered into the page by default.
  hubSessions: (params: { after_cursor?: string; limit?: number; include_closed?: boolean } = {}) =>
    get<HubSessionsResponse>(`${pbase()}/api/hub/sessions${queryString({
      after_cursor: params.after_cursor,
      limit: params.limit || undefined,
      include_closed: params.include_closed ? 'true' : undefined,
    })}`),
  // 409 session_run_running: a live run of this project still points at the
  // session — stop the run first. 404 hub_session_missing: the roster row was
  // stale, drop it from the list.
  deleteHubSession: (id: string) =>
    del<{ deleted: boolean; session_id: string }>(`${pbase()}/api/hub/sessions/${encodeURIComponent(id)}`),
  hubStatus: (options?: RequestOptions) => get<HubStatusResponse>(`${pbase()}/api/hub/status`, options),
  hubApp: () => get<HubAppEntry>(`${pbase()}/api/hub/app`),

  // ---- project: execution supervision and peer policy ----
  //
  // A worker is an intent with a run; the operator sees the whole project's
  // roster and may stop anything still active.

  workers: () => get<WorkersResponse>(`${pbase()}/api/workers`),
  killWorker: (id: string) =>
    post<KillWorkerResponse>(`${pbase()}/api/workers/${encodeURIComponent(id)}/kill`),
  // Who may message whom. Open is the default; allowlist is directional.
  peers: () => get<PeerPolicyResponse>(`${pbase()}/api/peers`),
  savePeers: (body: PeerPolicy) => put<PeerPolicyResponse>(`${pbase()}/api/peers`, body),

  // ---- project namespace ----

  board: () => get<BoardResponse>(`${pbase()}/api/board`),

  intents: async () => {
    const out: Intent[] = []; let cursor = ''; const seen = new Set<string>()
    do { const page = await get<ReadPage & {intents: Intent[]}>(`${pbase()}/api/intents${queryString({ limit: 500, cursor })}`)
      out.push(...(page.intents ?? [])); if (!page.has_more) break
      if (!page.next_cursor || seen.has(page.next_cursor)) throw new Error('意图分页没有推进')
      cursor = page.next_cursor; seen.add(cursor)
    } while (cursor)
    return out
  },
  // One direction plus the facts it declared (server-side `intent_id` filter).
  // `facts_total` is the full count; the array is one page of at most 200 rows,
  // so the detail must say "共 N 条，这里列出 M 条" instead of hiding the cap.
  intent: (id: string) =>
    get<{ intent: Intent; facts: Fact[]; facts_total?: number; facts_has_more?: boolean }>(
      `${pbase()}/api/intents/${encodeURIComponent(id)}`,
    ),
  // Continue a finished direction on the harness session its last run left
  // behind: the brief is not re-sent, only how the previous turn ended. 409 with
  // code continue_unavailable means there is no session left and a fresh retry
  // is the way forward (ApiError.code carries it through).
  continueIntent: (id: string, note?: string) => {
    const text = note?.trim()
    return post<ContinueIntentResult>(
      `${pbase()}/api/intents/${encodeURIComponent(id)}/continue`,
      text ? { note: text } : {},
    )
  },
  intentUsage: (id: string) =>
    get<{ direct: UsageSummary }>(
      `${pbase()}/api/intents/${encodeURIComponent(id)}/usage`,
    ),
  // verifyBytes re-hashes every original behind the mounted facts. It is opt-in:
  // a list or a poll cannot afford the read, while the panel that shows each
  // fact's current state answers with the same predicate the freeze records.
  intentReadiness: (id: string, opts?: { verifyBytes?: boolean }) => get<{
    intent_id: string
    premises: {
      id: string
      title?: string
      claim_version?: number
      /** The three-state ledger view: recorded (present, not withdrawn),
       *  withdrawn, or missing. There is no verification state. */
      status: 'recorded' | 'withdrawn' | 'missing'
      observed_at?: string
      integrity: string
      reason?: string
      notice?: string
      review_id?: string
      verifier_run?: string
    }[]
  }>(`${pbase()}/api/intents/${encodeURIComponent(id)}/readiness${opts?.verifyBytes ? '?verify_bytes=1' : ''}`),
  handoffIntent: (id: string, note: string, expectedVersion: number) =>
    post<{ intent: Intent; run_id: string }>(
      `${pbase()}/api/intents/${encodeURIComponent(id)}/handoff`,
      { note, expected_version: expectedVersion },
    ),
  createIntent: (body: {
    title: string
    description: string
    doc?: string
    eval?: string
    acceptance?: Acceptance
    from_fact_ids?: string[]
    skills?: string[]
    node?: string
  }) => post<Intent>(`${pbase()}/api/intents`, body),
  // Plan text is editable only before the first dispatch: the server refuses a
  // direction with a run and returns a stable code, so the editor can explain
  // the lock instead of turning it into a generic failure.
  editIntent: (id: string, body: IntentPlanEdit) =>
    patch<Intent>(`${pbase()}/api/intents/${encodeURIComponent(id)}`, body),
  // PUT the context editor's whole selection under the context_version it read;
  // a stale editor gets 409, a foreign participant 403 — the editor maps both
  // from the ApiError status (lib/context.ts contextErrorKind).
  putIntentContext: (id: string, body: IntentContextRequest, options?: RequestOptions): Promise<Intent> =>
    put<Intent>(`${pbase()}/api/intents/${encodeURIComponent(id)}/context`, body, options),
  runIntent: (id: string) =>
    post<{ run_id: string; intent_id: string }>(`${pbase()}/api/intents/${encodeURIComponent(id)}/run`),
  // steer cancels the current run and resumes the same trajectory as a new
  // turn. It is the advanced "stop, then redirect" path; say is the default.
  steerIntent: (id: string, note: string, refFact = '') =>
    post<{ run_id: string; intent_id: string; resumed: boolean }>(
      `${pbase()}/api/intents/${encodeURIComponent(id)}/steer`,
      { note, ref_fact: refFact },
    ),
  // say delivers into the live run through the host's IOA bridge. It does not
  // cancel or replace the run; accepted means IOA took the message, not that
  // the model has already read it (D69).
  sayIntent: (id: string, text: string, interrupt = false, refFact = '') =>
    post<{ message_id: string; intent_id: string; accepted: boolean }>(
      `${pbase()}/api/intents/${encodeURIComponent(id)}/say`,
      { text, interrupt, ref_fact: refFact },
    ),
  // chat is the operator side of the project conversation, typed in the 通信
  // page: one sentence to the commander alone, or to the commander plus every
  // executor that can still receive it. The commander's next round reads it and
  // finished directions are skipped instead of revived.
  chat: (body: { to: ChatTarget; text: string; idempotency_key?: string }) =>
    post<ChatResult>(`${pbase()}/api/chat`, body),
  // One operator directive entry: a durable message to the commander or to one
  // direction. The 通信 page's composer never composes a lifetime, so it always
  // sends persistent=false / steer=false; the 操作员指令 surface composes
  // persistent=true through this same endpoint (a persistent directive is a
  // versioned instruction, not a message).
  directive: (body: DirectiveRequest) =>
    post<DirectiveResponse>(`${pbase()}/api/directives`, body),

  // ---- console assistant round (docs/04) ----
  // Adoption is the operator's confirm on a draft — the operator's dispatch
  // decision, so the server starts the intent in the same request
  // (`dispatched` + `run_id`). A refused start (no slot, project paused)
  // answers `dispatched: false` with the reason and leaves the intent queued;
  // the scheduler runs it when the refusal lifts. Non-draft is 409
  // intent_not_draft; a premise that is absent or withdrawn is 400
  // fact_ref_missing / fact_ref_unusable and the draft stays a draft.
  adoptIntent: (id: string) =>
    post<{ intent: Intent; dispatched?: boolean; run_id?: string; reason?: string }>(
      `${pbase()}/api/intents/${encodeURIComponent(id)}/adopt`,
    ),
  // Dropping is the operator's rejection of a draft: the second exit from
  // draft, a ledger state (dropped) so a reload cannot resurrect it.
  dropIntent: (id: string) =>
    post<{ intent: Intent }>(`${pbase()}/api/intents/${encodeURIComponent(id)}/drop`).then((r) => r.intent),
  // One operator message → one assistant round (Purpose:"console" run). The
  // reply streams from that run's journal via runEventsStreamURL.
  consoleMessage: (body: ConsoleMessageRequest, options?: RequestOptions) =>
    post<ConsoleMessageResponse>(`${pbase()}/api/console/messages`, body, options),
  // Multipart attachment upload. Files land in cases/_console/uploads; the
  // returned paths are case-root relative and go back as round attachments.
  uploadAttachments: (files: File[], options?: RequestOptions) => {
    const form = new FormData()
    for (const f of files) form.append('files', f, f.name)
    return request<UploadFilesResponse>(`${pbase()}/api/uploads`, { method: 'POST', body: form }, false, options)
  },
  // SSE tail of a run journal. The server sends `append` frames whose SSE `id`
  // is the journal line number, so EventSource's native Last-Event-ID replay
  // resumes without loss or duplication.
  runEventsStreamURL: (runID: string) =>
    `${pbase()}/api/runs/${encodeURIComponent(runID)}/events/stream`,

  // The three project documents. One call returns all three with their revision;
  // a save carries the revision it read, so a newer write cannot be overwritten
  // silently (the server answers 409 document_conflict).
  documents: () => get<DocumentsResponse>(`${pbase()}/api/documents`),
  /** The same three documents of another project, read from the instance-wide
   *  project list: `documents()` follows the URL's project, so a row in that list
   *  needs its own read. Read-only — the write path stays on the project's page. */
  projectDocuments: (id: string) =>
    get<DocumentsResponse>(`/p/${encodeURIComponent(id)}/api/documents`),
  documentHistory: (kind: DocumentKind, limit = 20) =>
    get<DocumentHistoryResponse>(`${pbase()}/api/documents/${kind}/history${queryString({ limit })}`),
  saveDocument: (kind: DocumentKind, body: { text: string; revision: number; goal_id?: string }) =>
    put<DocumentSaveResponse>(`${pbase()}/api/documents/${kind}`, body),

  // 范围围栏：项目范围规则表与每项目出口代理。保存都带回它读到的 revision
  //（服务器 409 document_conflict）；写入被整份拒绝时 400 的 body 带
  // errors: FieldError[]，field 指到出错的那一行。
  scopeRules: () => get<ScopeRulesView>(`${pbase()}/api/scope-rules`),
  saveScopeRules: (body: { revision: number; set: ScopeRulesSet }) =>
    put<DocumentSaveResponse>(`${pbase()}/api/scope-rules`, body),
  egressProxy: () => get<EgressProxyView>(`${pbase()}/api/egress-proxy`),
  saveEgressProxy: (body: { revision: number; enabled: boolean; url: string }) =>
    put<DocumentSaveResponse>(`${pbase()}/api/egress-proxy`, body),

  // 实例红线（设置页）：GET 返回 {configured, fence?}，PUT 收整份红线配置。
  redlines: () => get<RedlinesView>('/api/settings/redlines'),
  saveRedlines: (fence: FenceConfig) => put<RedlinesView>('/api/settings/redlines', fence),

  // Stop / park a direction. Reason is mandatory on both sides: an unexplained
  // park loses work, so an empty reason never reaches the wire. For a running
  // intent the server cancels the live run (202) and settlement moves it to
  // parked; for a quiet intent it settles parked directly (200).
  parkIntent: (id: string, reason: string) => {
    const text = reason.trim()
    if (!text) {
      return Promise.reject(new ApiError(400, '停放必须写理由：没有理由的停放等于丢工作'))
    }
    return post<Intent>(`${pbase()}/api/intents/${encodeURIComponent(id)}/park`, { reason: text })
  },
  reopenIntent: (id: string) =>
    post<Intent>(`${pbase()}/api/intents/${encodeURIComponent(id)}/reopen`),

  // Retry has two shapes, chosen from a preview: resume the failed run's harness
  // session (memory kept) or start a fresh session (memory dropped). Both
  // re-inject unconfirmed messages; the preview says how many each would redeliver.
  retryPreview: (id: string) =>
    get<RetryPreview>(`${pbase()}/api/intents/${encodeURIComponent(id)}/retry-preview`),
  retryIntent: (id: string, opts: { note?: string; resume: boolean }) =>
    post<RetryResult>(`${pbase()}/api/intents/${encodeURIComponent(id)}/retry`, {
      note: opts.note || undefined,
      resume: opts.resume,
    }),

  retrievalStatus: () => get<{configured:boolean;model?:string}>(`${pbase()}/api/retrieval/status`),
  indexFacts: (cursor = '') => post<ReadPage & {indexed_this_page:number;remaining_to_visit:number}>(`${pbase()}/api/retrieval/index`,{cursor}),
  // Light journal probe: the page is a fixed snapshot, so the console compares
  // high_watermark with data.snapshot_version instead of merging live writes in.
  // `since` asks "did any ledger *content* change after this seq?" (run/message
  // bookkeeping advances the durable seq without a versions row, so a raw
  // watermark comparison would report changes that never touched the graph).
  changes: (params: {cursor?:string;limit?:number;since?:number} = {}) =>
    get<ChangePage>(`${pbase()}/api/changes${queryString(params)}`),
  // order/projection are explicit optimizations for the map's snapshot read
  // (structural ids + graph projection); omitting them keeps the legacy page.
  graph: (params: {root?:string;cursor?:string;limit?:number;depth?:number;order?:'structural'|'recent';projection?:'full'|'graph'} = {}, options?: RequestOptions) =>
    get<GraphRead>(`${pbase()}/api/graph${queryString(params)}`, options),
  // The remaining fact filter keeps the `status` query name but its only values
  // are `active|withdrawn` (internal/api/retrieval.go factQuery): withdrawn rows
  // are audit material, active rows are everything still in the ledger. There is
  // no verification-status filter any more.
  factsPage: (params: {mode?:string;q?:string;kind?:string;intent?:string;status?:'active'|'withdrawn';tag?:string;cursor?:string;limit?:number} = {}, options?: RequestOptions) =>
    get<FactRead>(`${pbase()}/api/facts${queryString(params)}`, options),
  facts: (params: { q?: string; kind?: string; intent?: string; limit?: number } = {}) => {
    const suffix = queryString({
      q: params.q,
      kind: params.kind,
      intent: params.intent,
      limit: params.limit || undefined,
    })
    return get<{ facts: Fact[] }>(`${pbase()}/api/facts${suffix}`).then((r) => r.facts ?? [])
  },
  fact: (id: string) =>
    get<{ fact: Fact; version?: number; evidence: Evidence[]; reviews: FactReview[] }>(
      `${pbase()}/api/facts/${encodeURIComponent(id)}`,
    ),
  // Verification is an append-only record: the 202 queues a real verifier run
  // and the verdict lands in reviews[]; no fact field changes.
  verifyFact: (id: string) =>
    post<{ queued: boolean; fact_id: string }>(`${pbase()}/api/facts/${encodeURIComponent(id)}/verify`),
  // The vulnerability library is instance-level, so its rows carry project_id
  // and the URL has no /p/ prefix: these two take the project explicitly instead
  // of reading it from the address bar.
  verifyFactInProject: (projectId: string, factId: string) =>
    post<{ queued: boolean; fact_id: string }>(
      `/p/${encodeURIComponent(projectId)}/api/facts/${encodeURIComponent(factId)}/verify`,
    ),
  // 按证据补写：一次只读辅助运行，按写作规则重写标题/摘要/正文并写全剖面与
  // 定级依据。落账即新的断言版本：已有的核验记录不再对它生效（详情面板里
  // 如实标注）。409 带资格与互斥的可读原因。
  backfillFactInProject: (projectId: string, factId: string) =>
    post<{ queued: boolean; fact_id: string }>(
      `/p/${encodeURIComponent(projectId)}/api/facts/${encodeURIComponent(factId)}/backfill`,
    ),
  // Queue a verifier run for every eligible (withdrawn rows excluded) vuln/cred
  // of the project. 202 and {queued, skipped}; 409 when a batch is already
  // running, 503 when no verifier is configured. The verdicts are appended
  // records, so the batch changes no fact and wakes no direction.
  verifyPendingFacts: (projectId: string) =>
    post<VerifyPendingResult>(
      `/p/${encodeURIComponent(projectId)}/api/facts/verify-pending`,
    ),
  // A human verdict is an append-only record too: it says who judged which
  // assertion version with what notes. The fact row and its version stay as
  // written. A human verdict binds to the assertion version the operator
  // actually read: the server refuses (409) when the claim changed meanwhile, so
  // a stale page cannot silently judge a conclusion nobody saw.
  reviewFact: (id: string, verdict: 'reject' | 'needs_evidence', notes: string, claimVersion?: number) =>
    post<{ review: FactReview }>(`${pbase()}/api/facts/${encodeURIComponent(id)}/review`, {
      verdict,
      notes,
      ...(claimVersion ? { claim_version: claimVersion } : {}),
    }),
  // Withdrawal is neither a delete nor a verdict: the row stays in the ledger,
  // and a reason is mandatory. It is the only state a fact records.
  withdrawFact: (id: string, reason: string) =>
    post<{ fact: Fact }>(`${pbase()}/api/facts/${encodeURIComponent(id)}/withdraw`, { reason }),
  reviews: (fact?: string) =>
    get<{ reviews: FactReview[] }>(`${pbase()}/api/reviews${queryString({ fact })}`).then(
      (r) => r.reviews ?? [],
    ),

  // Project knowledge, not facts: an executor declares the tactic in the run
  // that used it (confirmed); the commander can only nominate a candidate, and
  // a same-titled declaration promotes it (D70). There is no create here on
  // purpose — a human writes through a run, not by typing a recipe.
  playbooksPage: (params: {q?:string;tag?:string;status?:string;archived?:string;cursor?:string}={}) => {
    const suffix = queryString({ limit: 50, ...params })
    return get<ReadPage & PlaybooksResponse & {counts:Record<string,number>}>(`${pbase()}/api/playbooks${suffix}`)
  },
  archivePlaybook: (p:Playbook,archived:boolean) => post<Playbook>(`${pbase()}/api/playbooks/${encodeURIComponent(p.id)}/archive`,{updated_at:p.updated_at,archived}),
  playbookHistory: (id:string,cursor='') => get<ReadPage & {history:{seq:number;version:number;operation:string;at:string;value?:Playbook}[]}>(`${pbase()}/api/playbooks/${encodeURIComponent(id)}/history${queryString({ limit: 20, cursor })}`),
  retirePlaybook: (id: string) =>
    post<Playbook>(`${pbase()}/api/playbooks/${encodeURIComponent(id)}/retire`),
  deletePlaybook: (id: string, updated_at: string) => request<{deleted: boolean}>(`${pbase()}/api/playbooks/${encodeURIComponent(id)}`, {method:'DELETE', body:JSON.stringify({updated_at})}),

  evidencePage: (params: { limit: number; cursor?: string; intent?: string; run?: string; referenced?: boolean }) =>
    get<{ evidence: Evidence[]; total: number; total_bytes: number; next_cursor?: string }>(
      `${pbase()}/api/evidence${queryString(params)}`,
    ),
  // Opening this URL previews (Content-Disposition: inline); saving the original
  // is a separate, explicit request. The distinction matters for binary captures
  // that the browser would otherwise dump straight into the download tray.
  evidenceURL: (id: string) => `${pbase()}/api/evidence/${encodeURIComponent(id)}`,
  evidenceDownloadURL: (id: string) =>
    `${pbase()}/api/evidence/${encodeURIComponent(id)}${queryString({ download: 1 })}`,

  goals: () => get<{ goals: Goal[] }>(`${pbase()}/api/goals`).then((r) => r.goals ?? []),
  // The statement is the `goal` document, so an edit must carry the revision it
  // read; without one the server answers 409 instead of overwriting a newer save.
	updateGoal: (id: string, statement: string, start: string, revision: number) => post<Goal>(`${pbase()}/api/goals/${encodeURIComponent(id)}/update`, {statement,start,revision}),
	closeGoal: (id: string, reason: string) => post<Goal>(`${pbase()}/api/goals/${encodeURIComponent(id)}/close`, {reason}),
  // Operator-defined endpoint: 起点 (where we start) + 终点 (falsifiable end
  // state). There is no quantified-criterion input any more.
  createGoal: (statement: string, start: string) =>
    post<Goal>(`${pbase()}/api/goals`, { statement, start }),

  state: () => get<Notebook>(`${pbase()}/api/state`),
  putState: (state: string, version: number) => put<{ saved: boolean; bytes: number; version: number; receipt: NoteRef; projection_warning?: string }>(`${pbase()}/api/state`, { state, version }),

  decisions: (limit = 50) =>
    get<{ decisions: Decision[] }>(`${pbase()}/api/decisions${queryString({ limit })}`).then(
      (r) => r.decisions ?? [],
    ),
  decide: (reason = 'operator') => post<{ queued: boolean }>(`${pbase()}/api/decide`, { reason }),
  // One explicit planning round. dispatch=true registers the proposals and
  // starts them up to the free slots; the server refuses (409) when no slot is
  // free, so the proposals never pile up in the pending queue.
  plan: (dispatch = true) =>
    post<{ reason: string; intents?: { id: string }[]; skipped?: boolean }>(
      `${pbase()}/api/planner/plan`,
      { dispatch },
    ),
  pauseDecider: () => post<DeciderStatus>(`${pbase()}/api/decider/pause`),
  resumeDecider: () => post<DeciderStatus>(`${pbase()}/api/decider/resume`),
  // The whole-project switch: pause the commander and cancel every live run.
  // Canceled directions go back to pending, so Resume lets the commander pick
  // them up again.
  closeoutProject: () => post<{ paused: boolean; completed: boolean }>(`${pbase()}/api/project/closeout`),
  pauseProject: () =>
    post<{ paused: boolean; canceled: number }>(`${pbase()}/api/project/pause`),
  // goal_id attaches the open goal to the next commander round: the explicit
  // "continue current goal" scope. It is not a new goal and not a chat message.
  resumeProject: (goal_id?: string) =>
    post<{ paused: boolean; scope_goal_id?: string }>(
      `${pbase()}/api/project/resume`,
      goal_id ? { goal_id } : {},
    ),
  // The explicit operator action for a finished or parked engagement: append a
  // new independent goal and, when the project is in a resumable stand-by
  // (completion or manual pause), clear the pause and wake the commander. It is
  // NOT ordinary chat: a plain message never resumes a paused project. The
  // idempotency_key is required so a retry (lost response / failed resume) finds
  // the goal it already created instead of appending a second one.
  appendGoal: (body: AppendGoalRequest) =>
    post<AppendGoalResult>(`${pbase()}/api/project/append-goal`, body),

  runs: () => get<{ runs: Run[] }>(`${pbase()}/api/runs`).then((r) => r.runs ?? []),
  // Project-level token accounting: commander / executor(+support) / judge,
  // plus the combined and all-in totals. Absent fields are unknown, not zero.
  usageBreakdown: (options?: RequestOptions) =>
    get<UsageBreakdown>(`${pbase()}/api/usage/breakdown`, options),

  // Participant conversation is IOA-native: the console reads the project
  // projection, not a ledger message table. There is no queue or ack cursor.
  ioaObservations: () => get<IOAObservations>(`${pbase()}/api/ioa/events`),
  ioaStreamURL: () => `${pbase()}/api/ioa/stream`,
  instanceIOAObservations: () => get<IOAObservations>('/api/ioa/events'),
  participants: () =>
    get<{ participants: Participant[] }>(`${pbase()}/api/participants`).then(
      (r) => r.participants ?? [],
    ),

  // The executor's view: the brief, the graph it was handed, and what it
  // declared/asked. Read from the case dir, nothing extra is stored.
  runContext: (id: string, options?: RequestOptions) =>
    get<RunContext>(`${pbase()}/api/runs/${encodeURIComponent(id)}/context`, options),

  // Tool-call leaderboard + installed arsenal binaries (api/tools.go).
  tools: () => get<ToolsResponse>(`${pbase()}/api/tools`),
  runtimeTools: () => get<RuntimeToolsResponse>(`${pbase()}/api/tools/runtime`),
  events: (id: string, limit = 300, includeInput = false, options?: RequestOptions) =>
    get<{ events: Event[] }>(
      `${pbase()}/api/runs/${encodeURIComponent(id)}/events${queryString({ limit, include_input: includeInput })}`,
      options,
    ).then((r) => r.events ?? []),
  cancelRun: (id: string) =>
    post<{ canceled: string }>(`${pbase()}/api/runs/${encodeURIComponent(id)}/cancel`),
  // The live native subagents of a run's harness session (the node's own
  // answer; an empty list means none are alive). Stopping one is an explicit
  // supervision action: 403 operator_only / 409 subagent_stop_refused carry
  // the reason, never a silent success.
  runSubagents: (id: string, options?: RequestOptions) =>
    get<RunSubagentsResponse>(
      `${pbase()}/api/runs/${encodeURIComponent(id)}/subagents`,
      options,
    ),
  stopRunSubagent: (id: string, sid: string) =>
    post<{ stopped: boolean }>(
      `${pbase()}/api/runs/${encodeURIComponent(id)}/subagents/${encodeURIComponent(sid)}/stop`,
    ),
  // Operator "ignore" for a finished direction's non-fatal handoff warnings.
  // The run rows stay in the ledger; the status-page count and board stop
  // counting this run. Refused by the server for a still-running/failed intent.
  dismissRunWarnings: (id: string) =>
    post<Run>(`${pbase()}/api/runs/${encodeURIComponent(id)}/warnings/dismiss`),

  reports: () => get<{ reports: ReportMeta[] }>(`${pbase()}/api/reports`).then((r) => r.reports ?? []),
  // Advisory precheck run before a report is queued: how many live conclusions
  // would land, how many were withdrawn, and whether a report is already being
  // written (D100). There is no verification count: a fact has no verdict state.
  reportPrecheck: () => get<ReportPrecheck>(`${pbase()}/api/reports/precheck`),
  /** Generation-time check: the same evidence verification the report itself
   *  runs, so a missing original or altered digest is shown before the run. */
  reportPrecheckEvidence: () => get<ReportPrecheck>(`${pbase()}/api/reports/precheck?evidence=1`),
  /** 自动报告开关是项目清单里的字段（不是某条通知通道的配置）：开着的项目在
   *  漏洞入库（达到通道级别门槛）与目标达成时自己出稿；关着只手动生成。 */
  reportSettings: () => get<{ auto_report: boolean }>(`${pbase()}/api/reports/settings`),
  setReportSettings: (auto_report: boolean) =>
    put<{ auto_report: boolean }>(`${pbase()}/api/reports/settings`, { auto_report }),
  /** push=true 走自动入口：落盘后由自动报告编排发布到能接收报告的通知通道。
   *  instructions 是生成前的写侧要求：落进 report.json 留痕，并附在写侧 prompt
   *  末尾；不改可写事实、体例与校验。 */
  createReport: (push?: boolean, instructions?: string) =>
    post<{ queued: boolean; run_id: string }>(
      `${pbase()}/api/reports`,
      push || instructions?.trim()
        ? { ...(push ? { push: true } : {}), ...(instructions?.trim() ? { instructions: instructions.trim() } : {}) }
        : undefined,
    ),
  report: (id: string) => get<ReportMeta>(`${pbase()}/api/reports/${encodeURIComponent(id)}`),
  // A body is only served for a report that passed its own checks and still
  // matches the ledger; anything else comes back as 409 with the reason, which
  // is shown as-is. checks.json is readable in every state.
  reportFileText: async (id: string, path: string, options?: RequestOptions) => {
    const url = `${pbase()}/api/reports/${encodeURIComponent(id)}/file${queryString({ path })}`
    const res = await fetch(url, { signal: abortSignalFor(options) })
    if (!res.ok) throw await refusal(res, `无法读取 ${path}`)
    return res.text()
  },
  reportFileURL: (id: string, path: string) =>
    `${pbase()}/api/reports/${encodeURIComponent(id)}/file${queryString({ path })}`,
  // 复现包：report.json 的 has_replay 为真才值得点；服务端组装时没有完整
  // 请求会回 404，前端不预检第二次。
  reportReplayURL: (id: string) => `${pbase()}/api/reports/${encodeURIComponent(id)}/replay.zip`,
  // 修复后复测：发起是 202 排队（409/404 带原因）；台账按事实读回。
  factRetests: (id: string) =>
    get<{ retests: FactRetest[] }>(`${pbase()}/api/facts/${encodeURIComponent(id)}/retests`).then(r => r.retests),
  startFactRetest: (id: string) =>
    post<{ queued: boolean; fact_id: string }>(`${pbase()}/api/facts/${encodeURIComponent(id)}/retest`),
  // The narrowed rows a ready report actually carries — description,
  // reproduction, evidence paths and the assertion's review record — read from
  // the same deliverable file the operator can download. The console shows those
  // four and does not grade. Only a ready report has this file readable (the
  // delivery gate returns 409 otherwise), so callers gate on status before asking.
  reportFindings: async (id: string, options?: RequestOptions): Promise<ReportFinding[]> => {
    const url = `${pbase()}/api/reports/${encodeURIComponent(id)}/file${queryString({ path: 'findings.json' })}`
    const res = await fetch(url, { signal: abortSignalFor(options) })
    if (!res.ok) throw await refusal(res, '无法读取 findings.json')
    const body = await res.json().catch(() => null)
    return Array.isArray(body) ? (body as ReportFinding[]) : []
  },

  // The rule library (docs/rules.md): twelve kinds, filtered and paged by the
  // server. matched counts the rows q keeps, before offset and limit. The list
  // also carries fallback_kinds and the per-kind built-in counts, so a kind
  // with no manifest is shown as not reported rather than zero.
  rules: (params: { kind?: string; source?: string; q?: string; offset?: number; limit?: number } = {}) =>
    get<RulesListing>(
      `/api/rules${queryString({
        kind: params.kind,
        source: params.source,
        q: params.q,
        offset: params.offset || undefined,
        limit: params.limit || undefined,
      })}`,
    ),
  // The kinds registry: the console's only list of kinds.
  ruleKinds: () => get<RuleKinds>('/api/rules/kinds'),
  // An instance rule by path, a built-in by kind and name.
  ruleContent: (ref: { kind?: string; source?: string; path?: string; name?: string }) =>
    get<RuleContent>(`/api/rules/content${queryString(ref)}`),
  // A pasted rule has no path: its kind and name (or content) name the file. A
  // rewrite carries the revision the console read.
  saveRule: (
    body: { path?: string; kind?: string; name?: string; category?: string; content: string; revision?: string },
    rewrite = false,
  ) =>
    rewrite
      ? put<{ rules: Rule[] }>('/api/rules/file', body)
      : post<{ rules: Rule[] }>('/api/rules/file', body),
  deleteRule: (path: string, revision: string) =>
    request<{ deleted: boolean }>('/api/rules/file', {
      method: 'DELETE',
      body: JSON.stringify({ path, revision }),
    }, true),
  // An explicit operator action: move an executioner's entry out of
  // <kind>/gen/. The revision guards against a stale list; a target with
  // different bytes comes back as a conflict.
  promoteRule: (path: string, revision: string) =>
    post<RulePromotion>('/api/rules/promote', { path, revision }),
  importRules: (path: string, kind?: string) => post<ImportResult>('/api/rules/import', { path, kind }),
  // The body is the raw file; name, kind, category and overwrite travel in the
  // query. A conflict comes back as a per-file verdict the operator resolves,
  // never a silent overwrite.
  uploadRules: (file: File, opts?: { kind?: string; category?: string; overwrite?: boolean }) => {
    const query = queryString({
      name: file.name,
      kind: opts?.kind,
      category: opts?.category,
      overwrite: opts?.overwrite ? 'true' : undefined,
    })
    return upload<RuleUploadReport>(`/api/rules/upload${query}`, file)
  },
  rulesStatus: () => get<RulesStatus>('/api/rules/status'),
  // The GitHub rule source: its settings and the one pass the console triggers.
  // The pass checks the head first and applies a change; the server answers 409
  // with its live status when a pass is already running.
  ruleSource: () => get<RuleSourceResponse>('/api/rules/source'),
  saveRuleSource: (body: {
    repo: string
    ref: string
    token?: string
    clear_token?: boolean
    proxy?: string
    interval_hours: number
  }) => put<RuleSourceResponse>('/api/rules/source', body),
  syncRuleSource: () => post<RuleSourceSyncResponse>('/api/rules/source/sync', {}),
  cancelRuleSource: () => post<RuleSourceSyncResponse>('/api/rules/source/cancel', {}),
  rollbackRuleSource: () => post<RuleSourceSyncResponse>('/api/rules/source/rollback', {}),
  importTraffic: (path: string) => post<ImportResult>(`${pbase()}/api/traffic/import`, { path }),
  // verdict narrows the list by the fence's judgment: block / review / record
  // name the enforced or observed actions (shadow rows excluded), shadow
  // catches shadow-rollout judgments whatever their action.
  httpFlows: (q = '', offset = 0, verdict = '', options?: RequestOptions) =>
    get<{flows: HTTPFlowRecord[]; total: number}>(
      `${pbase()}/api/traffic/flows${queryString({ q, offset, limit: 100, verdict })}`,
      options,
    ),
  httpFlow: (ref: string) => get<HTTPFlow>(`${pbase()}/api/traffic/flow${queryString({ ref })}`),
  httpFlowURL: (ref: string) =>
    `${pbase()}/api/traffic/flow${queryString({ ref, download: 1 })}`,
  importAssets: (path: string) => post<ImportResult>(`${pbase()}/api/assets/import`, { path }),

  // ---- 扫描作业：操作员直接对 Hub 下发。列表只出
  // 本项目的提交记录；hub_error 表示 Hub 此刻读不到，行保持账本里的状态。----
  scans: (options?: RequestOptions) =>
    get<{ scans: ScanJob[]; hub_error?: string }>(`${pbase()}/api/scans`, options),
  createScan: (body: { target: string; mode: string; verify?: boolean; sniper?: boolean }) =>
    post<{ job: ScanJob }>(`${pbase()}/api/scans`, body),
  cancelScan: (id: string) =>
    post<{ job: ScanJob }>(`${pbase()}/api/scans/${encodeURIComponent(id)}/cancel`),
  // 已拉回的产物（案例目录切片），不触 Hub。
  scanArtifacts: (id: string, options?: RequestOptions) =>
    get<{ artifacts: ScanJobArtifact[] }>(
      `${pbase()}/api/scans/${encodeURIComponent(id)}/artifacts`,
      options,
    ),
  // 拉一次 Hub 归档的新产物并返回全量视图。
  pullScanArtifacts: (id: string) =>
    post<{ artifacts: ScanJobArtifact[] }>(
      `${pbase()}/api/scans/${encodeURIComponent(id)}/artifacts`,
      {},
    ),
  // 把拉回的 gogo 服务记录导入为资产（事实 + 证据）。
  importScanAssets: (id: string) =>
    post<ScanAssetImportResult>(`${pbase()}/api/scans/${encodeURIComponent(id)}/import`),

  // 节点上的 JEV 经验库（只读投影）。session 为空时服务端用在跑会话路由；
  // 节点没配 JEV 或会话不在节点上时 state=unavailable，reason 是节点的原话。
  jevLibrary: (session = '', options?: RequestOptions) =>
    get<JevLibraryView>(`${pbase()}/api/jev/library${queryString({ session })}`, options),

  exportBundle: () =>
    post<{ name: string; path: string; size: number; files: number; missing: number }>(
      `${pbase()}/api/bundles/export`,
    ),
  bundleURL: (name: string) => `${pbase()}/api/bundles/${encodeURIComponent(name)}`,
  // ---- IM 通知中心（docs/notify.md）。凭据经掩码回显，更新时掩码值
  // 原样回传 = 保留服务端原值（notify.PrepareConfigUpdate）。----
  notifyMeta: (options?: RequestOptions) => get<NotifyMeta>('/api/notify/meta', options),
  notifyChannels: (options?: RequestOptions) =>
    get<{ channels: NotifyChannel[] }>('/api/notify/channels', options).then((r) => r.channels ?? []),
  notifyCreateChannel: (body: Partial<NotifyChannel>) => post<NotifyChannel>('/api/notify/channels', body),
  notifyUpdateChannel: (id: string, body: Partial<NotifyChannel>) =>
    put<NotifyChannel>(`/api/notify/channels/${encodeURIComponent(id)}`, body),
  notifyDeleteChannel: (id: string) =>
    del<{ ok: boolean }>(`/api/notify/channels/${encodeURIComponent(id)}`),
  notifyTestChannel: (id: string) =>
    post<{ ok: boolean }>(`/api/notify/channels/${encodeURIComponent(id)}/test`),
  notifyDeliveries: (options?: RequestOptions) =>
    get<{ deliveries: NotifyDelivery[] }>('/api/notify/deliveries', options).then((r) => r.deliveries ?? []),
  notifyRetryDelivery: (id: string) =>
    post<{ ok: boolean }>(`/api/notify/deliveries/${encodeURIComponent(id)}/retry`),
  notifySaveSettings: (body: { enabled?: boolean; base_url?: string; digest_minutes?: number }) =>
    put<{ ok: boolean }>('/api/notify/settings', body),
  // IM 双向网关（docs/notify.md）：实例级配置与通知设置同在 notify.json。
  // 读回只给 *_set 布尔，掩码值原样回传 = 保留服务端原凭据。
  notifyIM: (options?: RequestOptions) => get<IMConfigView>('/api/notify/im', options),
  notifySaveIM: (body: Record<string, unknown>) => put<IMConfigView>('/api/notify/im', body),
  notifyTestIM: (body: { platform: IMPlatform; chat: string; text: string }) =>
    post<{ ok: boolean }>('/api/notify/im/test', body),

  // ---- GitHub 情报（全局页 ?view=github）。令牌只回掩码，保存是 add/remove
  // 增量而不是整表覆盖，删掉的令牌不会因为漏传而被静默保留。----
  githubMeta: (options?: RequestOptions) => get<GithubMeta>('/api/github/meta', options),
  githubSaveSettings: (body: GithubSettings) => put<{ ok: boolean }>('/api/github/settings', body),
  githubQueries: (options?: RequestOptions) =>
    get<{ queries: GithubQuery[] }>('/api/github/queries', options).then((r) => r.queries ?? []),
  githubCreateQuery: (body: GithubQueryInput) => post<GithubQuery>('/api/github/queries', body),
  githubUpdateQuery: (id: string, body: GithubQueryInput) =>
    put<GithubQuery>(`/api/github/queries/${encodeURIComponent(id)}`, body),
  githubDeleteQuery: (id: string) => del<{ ok: boolean }>(`/api/github/queries/${encodeURIComponent(id)}`),
  githubRun: () => post<{ running: true }>('/api/github/run', {}),
  githubCancel: () => post<{ running: boolean }>('/api/github/run/cancel', {}),
  githubFindings: (
    filters: { category?: string; state?: string; query?: string; q?: string; limit?: number } = {},
    options?: RequestOptions,
  ) =>
    get<GithubFindingPage>(
      `/api/github/findings${queryString({ ...filters, limit: filters.limit ?? 100 })}`,
      options,
    ),
  githubSetFindingStatus: (id: string, status: GithubFindingStatus) =>
    post<GithubFinding>(`/api/github/findings/${encodeURIComponent(id)}`, { status }),
  githubAuditFinding: (id: string) =>
    post<GithubAuditResult>(`/api/github/findings/${encodeURIComponent(id)}/audit`, {}),
  githubConnectionCandidates: (id: string) =>
    get<GithubConnectionCandidatePage>(
      `/api/github/findings/${encodeURIComponent(id)}/connection-candidates`,
    ),
  /** Confirmation is the operator's act: the global page calls the selected
   *  project's operator-face ledger, not a separate model-facing endpoint. */
  githubRegisterConnection: (projectID: string, candidate: GithubConnectionCandidate) =>
    post<{ connection: { id: string } }>(
      `/p/${encodeURIComponent(projectID)}/api/ops/connections`,
      {
        kind: candidate.kind,
        host: candidate.host,
        port: candidate.port,
        username: candidate.username,
        auth: candidate.auth,
        database: candidate.database,
        fingerprint: candidate.fingerprint,
        allow_write: candidate.allow_write,
        tls: candidate.tls,
        credential: candidate.credential,
      },
    ),
  githubResetBaseline: (queryID?: string) =>
    post<{ ok: boolean }>('/api/github/baseline/reset', queryID ? { query_id: queryID } : {}),
  githubTokens: (options?: RequestOptions) => get<GithubTokens>('/api/github/tokens', options),
  githubSaveTokens: (body: { add?: { label: string; token: string }[]; remove?: string[] }) =>
    put<GithubTokens>('/api/github/tokens', body),
  // 检测规则是实例数据：整条可编辑，改动立即作用于下一次巡检。
  githubRules: (options?: RequestOptions) => get<GithubRulesPage>('/api/github/rules', options),
  githubCreateRule: (body: GithubRuleInput) => post<GithubRule>('/api/github/rules', body),
  githubUpdateRule: (id: string, body: GithubRuleInput) =>
    put<GithubRule>(`/api/github/rules/${encodeURIComponent(id)}`, body),
  githubDeleteRule: (id: string) => del<{ ok: boolean }>(`/api/github/rules/${encodeURIComponent(id)}`),
  githubSetRuleEnabled: (id: string, enabled: boolean) =>
    put<GithubRule>(`/api/github/rules/${encodeURIComponent(id)}/enabled`, { enabled }),
  githubTestRule: (body: { pattern: string; entropy: number; text: string }) =>
    post<{ hits: GithubRuleHit[] }>('/api/github/rules/test', body),
  githubRestoreRules: () => post<{ ok: boolean }>('/api/github/rules/restore', {}),
  githubSyncRules: () => post<{ added: number }>('/api/github/rules/sync', {}),
}

/** Switch the page to another project. A full navigation keeps one source of
 *  truth: the project lives in the URL, not in client state. */
export function gotoProject(id: string) {
  window.location.assign(`/p/${encodeURIComponent(id)}/`)
}
