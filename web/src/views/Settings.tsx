import { useCallback, useEffect, useId, useRef, useState, type ChangeEvent, type FormEvent, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from 'react'
import { Cable, Check, Eye, EyeOff, FolderCog, KeyRound, Plus, Trash2, TriangleAlert, Upload, X } from 'lucide-react'
import { Badge, Button, Callout, Checkbox, EmptyState, Input, Select, SelectContent, SelectGroup, SelectItem, SelectLabel, SelectTrigger, SelectValue, Skeleton, SkeletonList, Spinner, Textarea, useConfirm } from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { GuardrailPolicyCard } from '@/components/GuardrailPolicyCard'
import { RedlinesPanel } from '@/components/RedlinesPanel'
import { ProjectSettingsCard } from '@/components/ProjectSettingsCard'
import { RouteChainCard } from '@/components/RouteChainCard'
import { ApiError, api } from '@/lib/api'
import { useLoad, usePoll, type AsyncState } from '@/lib/hooks'
import {
  checkProbeSummary,
  concurrencyProblem,
  connectionProblems,
  hubCheckLine,
  hubConfigRows,
  mcpServersDraftText,
  optionalToolsPayload,
  optionalToolsProblem,
  otelEnvProblem,
  parseMCPServersDraft,
  retentionBytesFromDraft,
  retentionDraft,
  retentionProblem,
  retentionStatusText,
  searchKeyStatus,
  settingsApplyNotice,
  settingsModelPayload,
  sortedOtelEntries,
  TRAFFIC_RETENTION_MAX_MIB,
  TRAFFIC_RETENTION_MIN_MIB,
  type ConnectionNumberField,
} from '@/lib/settings'
import type { EgressStatus, HubConnectionCheck, RuntimeSettings, SettingsCheck, SettingsView } from '@/lib/types'

const SETTINGS_TABS = [
  { id: 'model', label: '模型连接', icon: Cable },
  { id: 'projects', label: '项目设置', icon: FolderCog },
  { id: 'account', label: '账号', icon: KeyRound },
] as const

/**
 * Vendor aliases the harness resolves to the OpenAI wire protocol with their own
 * default endpoint (agent/provider/protocol.go). They are not protocols: the
 * alias only names a default base_url, so the interface address above still
 * wins when it is filled in.
 */

type SettingsTab = (typeof SETTINGS_TABS)[number]['id']

export function SettingsPage() {
 const settings = useLoad(api.settings, [])
 const index = useLoad(api.projectIndex, [])
 const runtime = useLoad(api.runtimeSettings, [])
 // 路由的 run 是运行态（当前号、冷却、休眠、待应用）：设置卡与页头面板一样
 // 轮询，重新采用/在线切换的确认不需要手动刷新页面。
 const route = usePoll(api.llmRoute, 15000)
 const [tab, setTab] = useState<SettingsTab>('model')
 const [dirtyProjects, setDirtyProjects] = useState<Set<string>>(new Set())
 const onDirty = useCallback((id: string, dirty: boolean) => {
  setDirtyProjects(current => {
   if (current.has(id) === dirty) return current
   const next = new Set(current)
   if (dirty) next.add(id)
   else next.delete(id)
   return next
  })
 }, [])
 const hasProjectDrafts = dirtyProjects.size > 0
 useEffect(() => {
  if (!hasProjectDrafts) return
  const prevent = (event: BeforeUnloadEvent) => {
   event.preventDefault()
   event.returnValue = ''
  }
  window.addEventListener('beforeunload', prevent)
  return () => window.removeEventListener('beforeunload', prevent)
 }, [hasProjectDrafts])
 return <Page title="设置" subtitle="管理模型网关、扩展工具和各项目的运行参数。">
  <div className="zrcin-settings @container mx-auto w-full max-w-[104rem] space-y-6">
   <SettingsTabs tab={tab} onTab={setTab} />
   <div role="tabpanel" id="settings-panel-model" aria-labelledby="settings-tab-model" hidden={tab !== 'model'} className="space-y-7">
    <section aria-label="模型与扩展" className="space-y-3">
     <h2 className="text-h4 font-semibold text-ink">模型与扩展</h2>
     {/* 模型半区由账号链卡承载：无链时它是预填当前连接的起始表单，有链时
         托管连接与账号（服务端拒绝模型字段直改）。页头面板负责运行中切换。 */}
     <RouteChainCard route={route} settings={settings} />
     <HubConfigPanel settings={settings} />
     <div className="grid items-start gap-4 @min-[70rem]:grid-cols-2">
      <ExtensionsPanel settings={settings} />
      {settings.data && <OptionalToolsPanel settings={settings} />}
      {settings.data?.gateway && <GatewayPanel settings={settings} />}
      {settings.data && <ReconCard settings={settings} />}
      <SkillsPanel />
     </div>
     <EgressStatusPanel />
    </section>
    <section aria-label="运行默认值" className="space-y-3">
     <h2 className="text-h4 font-semibold text-ink">运行默认值</h2>
     <div className="grid items-start gap-4 @min-[58rem]:grid-cols-2">
      <RuntimeConcurrencyPanel runtime={runtime} />
      <TrafficRetentionPanel settings={settings} />
      {settings.data && <ObservabilityPanel settings={settings} />}
      <RedlinesPanel />
      {settings.data?.guardrail && <GuardrailPolicyCard
       guardrail={settings.data.guardrail}
       onSaved={settings.data.guardrail_editable ? settings.setData : undefined}
      />}
     </div>
    </section>
   </div>
   <div role="tabpanel" id="settings-panel-projects" aria-labelledby="settings-tab-projects" hidden={tab !== 'projects'} className="space-y-4">
    {index.error && <Callout tone="destructive">{index.error}</Callout>}
    {index.loading && !index.data && <Skeleton className="h-36 w-full rounded-xl" />}
    {index.data && index.data.projects.length === 0 && <EmptyState title="暂无项目" description="创建项目后，可在这里调整它的运行参数。" />}
    {index.data && (
     <div className="grid items-start gap-4 @min-[70rem]:grid-cols-2">
      {index.data.projects.map(project => <ProjectSettingsCard key={project.id} project={project} defaults={index.data!} onSaved={index.reload} onDirty={onDirty} />)}
     </div>
    )}
   </div>
   <div role="tabpanel" id="settings-panel-account" aria-labelledby="settings-tab-account" hidden={tab !== 'account'} className="space-y-4">
    <AccountPanel />
   </div>
  </div>
 </Page>
}

/**
 * 工具 API 网关: the scan node's in-process bindings from its own tools to
 * external APIs (`gateway.<instance>` + `cyberhub.proxy`).
 *
 * It is edited as YAML because the harness owns the service schemas and every
 * instance differs (base_url/key, office url/refresh/strategy, shodan-idb
 * enabled only). A row editor would still serialise back to the same shape.
 * The secret semantics are the server's: key/url/proxy read back as "***" and a
 * save keeps the stored value. The scan reads this section at process start, so
 * a changed save reports the restart instead of claiming it is already live.
 */
function GatewayPanel({ settings }: { settings: AsyncState<SettingsView> }) {
 const gateway = settings.data?.gateway
 const editable = !!gateway?.editable
 const baseline = useRef<string>()
 const [draft,setDraft] = useState('')
 const [busy,setBusy] = useState(false)
 const [error,setError] = useState('')
 const [apply,setApply] = useState<{tone:'success'|'warning'|'info';text:string}|null>(null)
 const lock = useRef(false)
 const uid = useId()
 const docID = `${uid}-gateway`
 const hintID = `${uid}-gateway-hint`
 const errorID = `${uid}-gateway-error`
 useEffect(()=>{
  if(!gateway) return
  const next = gateway.document ?? ''
  const old = baseline.current
  baseline.current = next
  setDraft(current => (old === undefined || current === old) ? next : current)
 },[gateway])
 const dirty = baseline.current !== undefined && draft !== baseline.current
 useEffect(()=>{if(!dirty)return; const prevent=(e:BeforeUnloadEvent)=>{e.preventDefault();e.returnValue=''}; window.addEventListener('beforeunload',prevent); return()=>window.removeEventListener('beforeunload',prevent)},[dirty])
 function acceptSaved(next: SettingsView) {
  settings.setData(next)
  const saved = next.gateway?.document ?? ''
  baseline.current = saved
  setDraft(saved)
 }
 async function save(){
  if(lock.current || !dirty || !editable) return
  lock.current=true;setBusy(true);setError('');setApply(null)
  try{
   const next = await api.saveGateway({ document: draft })
   acceptSaved(next)
   setApply(settingsApplyNotice(next) ?? { tone: 'info', text: '配置与已保存内容一致。' })
  }catch(e){
   const message = e instanceof Error ? e.message : String(e)
   if (e instanceof ApiError && e.code === 'settings_saved_apply_failed' &&
       e.body && typeof e.body === 'object' && 'settings' in e.body) {
    acceptSaved(e.body.settings as SettingsView)
    setApply({ tone: 'warning', text: message })
   } else {
    setError(message)
   }
  }finally{
   lock.current=false;setBusy(false)
  }
 }
 return <Panel
  title="工具 API 网关"
  extra={<Badge variant="outline" size="sm">{editable ? '已保存配置 · 可编辑' : '已保存配置 · 只读'}</Badge>}
  bodyClassName="@container space-y-3"
  data-testid="gateway-settings"
 >
  <p className="text-body text-ink-2">
   外部 API 的进程内绑定：按实例名配置测绘源、搜索与代理的上游地址、kind 和凭据，<code className="rounded bg-surface-2 px-1 font-mono text-caption">cyberhub.proxy</code> 选择代理实例或填写代理 URL。
  </p>
  {gateway?.reason ? <Callout tone="warning">{gateway.reason}</Callout> : (
   <dl className="grid grid-cols-1 gap-3 text-[12px] sm:grid-cols-2">
    <div>
     <dt className="text-ink-3">网关实例</dt>
     <dd className="text-ink-2">{!gateway || gateway.instances === 0 ? '未配置' : `${gateway.instances} 个实例，${gateway.enabled} 个启用`}</dd>
    </div>
    <div>
     <dt className="text-ink-3">Cyberhub 代理（工具出站）</dt>
     <dd className="text-ink-2">{gateway?.proxy_configured ? '已配置' : '未指定'}</dd>
    </div>
   </dl>
  )}
  {editable ? (
   <form noValidate onSubmit={(event) => { event.preventDefault(); void save() }} className="space-y-3">
    <div className="block space-y-1.5">
     <label htmlFor={docID} className="block text-[12px] font-medium leading-4 text-ink-2">gateway 与 cyberhub.proxy（YAML）</label>
     <Textarea
      id={docID}
      aria-label="工具 API 网关配置"
      aria-describedby={[hintID, error ? errorID : ''].filter(Boolean).join(' ')}
      aria-invalid={error ? true : undefined}
      data-user-invalid={error ? 'true' : undefined}
      rows={10}
      spellCheck={false}
      autoComplete="off"
      className="font-mono text-caption"
      value={draft}
      onChange={(e) => { setDraft(e.target.value); setError('') }}
      placeholder={'gateway:\n  fofa:\n    base_url: https://gateway.example/fofa\n    key: "***"\ncyberhub:\n  proxy: office'}
     />
     {error ? (
      <span id={errorID} className="flex items-start gap-1 text-[11px] leading-4 text-destructive">
       <TriangleAlert aria-hidden="true" className="mt-0.5 h-3 w-3 shrink-0" />
       <span className="zrcin-break">{error}</span>
      </span>
     ) : (
      <span id={hintID} className="block text-[11px] leading-4 text-ink-3">
       只接受 gateway 与 cyberhub.proxy 两段。key、url、proxy 读回为 ***，保存时保留已保存的值；删除整行即清除。保存前由执行节点做离线校验；有变更时会重启本机宿主并结束其当前会话。
      </span>
     )}
    </div>
    <div className="zrcin-settings-actions flex flex-wrap items-center gap-2">
     <Button type="button" onClick={() => void save()} disabled={busy || !dirty} aria-busy={busy}>
      {busy && <Spinner size="sm" />}
      保存并应用网关配置
     </Button>
     {dirty && <span className="text-caption text-ink-3">有未保存的修改</span>}
    </div>
   </form>
  ) : <p className="text-[11px] text-ink-3">配置由操作员直接写在 cyber.yaml。</p>}
  <div aria-live="polite" className="space-y-2">
   {apply && <Callout tone={apply.tone}>{apply.text}</Callout>}
   {settings.error && <Callout tone="destructive">读取设置失败：{settings.error}</Callout>}
  </div>
 </Panel>
}

/**
 * 出口状态: the saved tool egress plus one probe through a throwaway scan
 * process. It answers the operator's question ("can this machine still get out
 * through this egress?") without touching the running host: a settings read must
 * not depend on run state, and the node has no "test the current egress" command.
 *
 * The probe is a measurement, not a verdict about the target: a red light means
 * this machine cannot reach the probe target through the saved egress. A check
 * that cannot run (`probe_error`) is reported separately, never as red.
 */
function EgressStatusPanel() {
  const status = usePoll(() => api.egress('cached'), 30_000, [])
  const [probing, setProbing] = useState(false)
  const [error, setError] = useState('')
  const probedOnMount = useRef(false)
  const data: EgressStatus | undefined = status.data
  const probe = data?.probe
  const mode = !data ? '读取中…'
    : data.mode === 'direct' ? '直连 · 本机网络'
    : data.mode === 'single' ? `单节点 · ${data.egress || '未指定'}`
    : data.mode === 'subscription' ? `订阅 · ${data.egress || '未指定实例'}`
    : '未知'
  const failed = !!(probe && !probe.ok)
  // A check that could not run is not a verdict about the network: it gets a
  // warning, while a measured failure is the only destructive state. A saved
  // shape the scan refuses has its own warning line below.
  const tone: 'success' | 'destructive' | 'warning' | 'info' =
    data?.probe_error ? 'warning' : failed ? 'destructive' : probe?.ok ? 'success' : 'info'
  const summary = !data ? '正在读取出口配置'
    : data.probe_error ? `检测无法运行：${data.probe_error}`
    : !probe ? '尚未检测'
    : probe.ok ? `通 · HTTP ${probe.http_code} · ${probe.duration_ms}ms`
    : `不通 · ${probe.error || `HTTP ${probe.http_code}`}`
  async function probeNow() {
    if (probing) return
    setProbing(true)
    setError('')
    try {
      status.setData(await api.egress('probe'))
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setProbing(false)
    }
  }
  // One measure when the operator opens settings, then cache-only reads: the
  // page must not turn a 30-second poll into continuous outbound traffic.
  useEffect(() => {
    if (probedOnMount.current) return
    probedOnMount.current = true
    void probeNow()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])
  return <Panel
    title="出口状态"
    extra={<Badge variant="outline" size="sm">操作员视图</Badge>}
    bodyClassName="@container space-y-3"
    data-testid="egress-status"
  >
    <dl className="grid grid-cols-1 gap-2 text-[12px] sm:grid-cols-2">
      <div>
        <dt className="text-ink-3">当前出口</dt>
        <dd className="zrcin-break text-ink-2">{mode}</dd>
      </div>
      <div>
        <dt className="text-ink-3">流量捕获</dt>
        <dd className="text-ink-2">{data ? (data.capture ? '开启（HTTPS 解密后记录）' : '关闭（纯路由，不解密）') : '—'}</dd>
      </div>
    </dl>
    {data?.invalid && <Callout tone="warning">{data.invalid}</Callout>}
    <Callout tone={tone}>{summary}</Callout>
    {probe && <p className="text-caption text-ink-3">最近检测 {new Date(probe.at).toLocaleString()} · 目标 {probe.target}</p>}
    {error && <Callout tone="destructive">检测请求失败：{error}</Callout>}
    <div className="flex flex-wrap items-center gap-2">
      <Button
        size="sm"
        variant="outline"
        onClick={() => void probeNow()}
        disabled={probing || Boolean(data?.refused)}
        aria-busy={probing}
        title={data?.refused ? '配置会被 scan 拒绝：先修正上方问题再检测' : '按当前配置启动一次临时 scan 并发起真实外连'}
      >
        {probing ? <Spinner /> : null}检测
      </Button>
      <span className="text-caption text-ink-3">
        打开本页时检测一次；之后只取回上次结果，不会自动重探。点「检测」才会再发一次真实外连（默认 {probe?.target ?? 'https://example.com/'}）。
      </span>
    </div>
  </Panel>
}

/**
 * Two tabs, one keyboard stop: the standard tablist roving-tabindex pattern.
 * The panels stay in the DOM (`hidden` removes them from the tab order and the
 * accessibility tree), so switching never refetches and a half-written form is
 * not unmounted. Arrow keys move and activate, Home/End jump to the ends.
 */
function SettingsTabs({ tab, onTab }: { tab: SettingsTab; onTab: (tab: SettingsTab) => void }) {
 const buttons = useRef<(HTMLButtonElement | null)[]>([])
 function select(index: number) {
  const next = ((index % SETTINGS_TABS.length) + SETTINGS_TABS.length) % SETTINGS_TABS.length
  onTab(SETTINGS_TABS[next].id)
  buttons.current[next]?.focus()
 }
 function onKeyDown(event: ReactKeyboardEvent<HTMLDivElement>) {
  const current = SETTINGS_TABS.findIndex((item) => item.id === tab)
  switch (event.key) {
   case 'ArrowRight': event.preventDefault(); select(current + 1); break
   case 'ArrowLeft': event.preventDefault(); select(current - 1); break
   case 'Home': event.preventDefault(); select(0); break
   case 'End': event.preventDefault(); select(SETTINGS_TABS.length - 1); break
   default: break
  }
 }
 return <div role="tablist" aria-label="设置分栏" onKeyDown={onKeyDown} className="zrcin-settings-tabs inline-flex max-w-full gap-1 rounded-xl border border-hairline bg-surface-2/60 p-1">
  {SETTINGS_TABS.map(({ icon: Icon, ...item }, index) => (
   <Button
    key={item.id}
    ref={(node) => { buttons.current[index] = node }}
    role="tab"
    id={`settings-tab-${item.id}`}
    aria-selected={tab === item.id}
    aria-controls={`settings-panel-${item.id}`}
    tabIndex={tab === item.id ? 0 : -1}
    variant="ghost"
    className="min-w-0 gap-2 px-3.5"
    onClick={() => onTab(item.id)}
   ><Icon className="size-4 shrink-0" aria-hidden="true" />{item.label}</Button>
  ))}
 </div>
}

/**
 * The <Field> from web/packages/ui is a label wrapper with an implicit association; these
 * settings fields need explicit for/id plus hint and error ids so the control's
 * `aria-describedby` can point at the hint and only at the error while it is
 * shown. Same type ramp and spacing as Field, so the panel keeps its look.
 */
function SettingsField({ id, label, hint, hintID, error, errorID, children }: {
 id: string
 label: ReactNode
 hint?: ReactNode
 hintID?: string
 error?: ReactNode
 errorID?: string
 children: ReactNode
}) {
 return <div className="block space-y-1.5">
  <label htmlFor={id} className="block text-ui font-medium text-ink-2">{label}</label>
  {children}
  {error ? (
   <span id={errorID} className="flex items-start gap-1 text-[11px] leading-4 text-destructive">
    <TriangleAlert aria-hidden="true" className="mt-0.5 h-3 w-3 shrink-0" />
    <span>{error}</span>
   </span>
  ) : hint ? <span id={hintID} className="block text-[11px] leading-4 text-ink-3">{hint}</span> : null}
 </div>
}

/**
 * 扩展工具: the scan node's product sections (MCP servers, Tavily search keys).
 *
 * They are edited as JSON because the harness shape is nested (command/url,
 * args, env, headers, timeouts) and a row editor would still serialise it. The
 * secret semantics are the server's: env/header values read back as "***" and a
 * save keeps the stored value; a typed Tavily key is write-only (only has_key /
 * count are ever returned). Product sections are read when the scan starts, so
 * a changed save says "needs restart" instead of claiming it is already live.
 */
export function ExtensionsPanel({ settings }: { settings: AsyncState<SettingsView> }) {
 const data = settings.data
 const baseline = useRef<string>()
 const [draft,setDraft] = useState('')
 const [touched,setTouched] = useState(false)
 const [searchKey,setSearchKey] = useState('')
 const [revealKey,setRevealKey] = useState(false)
 const [clearKey,setClearKey] = useState(false)
 const [busy,setBusy] = useState(false)
 const [error,setError] = useState('')
 const [warnings,setWarnings] = useState<string[]>([])
 const [apply,setApply] = useState<{tone:'success'|'warning'|'info';text:string}|null>(null)
 const lock = useRef(false)
 const uid = useId()
 const jsonID = `${uid}-mcp`
 const jsonHintID = `${uid}-mcp-hint`
 const jsonErrorID = `${uid}-mcp-error`
 const keyID = `${uid}-tavily`
 const keyHintID = `${uid}-tavily-hint`
 // Stored (masked) count, not the draft's: it reports what the scan will load.
 const mcpCount = Object.keys(data?.mcp_servers ?? {}).length
 useEffect(()=>{
  if(!data) return
  const next = mcpServersDraftText(data.mcp_servers)
  const old = baseline.current
  baseline.current = next
  setDraft(current => (old === undefined || current === old) ? next : current)
 },[data])
 const dirty = !!data && (touched || (baseline.current !== undefined && draft !== baseline.current) || searchKey.trim() !== '' || clearKey)
 useEffect(()=>{if(!dirty)return; const prevent=(e:BeforeUnloadEvent)=>{e.preventDefault();e.returnValue=''}; window.addEventListener('beforeunload',prevent); return()=>window.removeEventListener('beforeunload',prevent)},[dirty])
 async function save(){
  if(lock.current || !data || !dirty) return
  const parsed = parseMCPServersDraft(draft)
  setWarnings(parsed.warnings)
  if(parsed.error || parsed.value == null){
   setError(parsed.error ?? 'MCP 服务器配置无效')
   setApply(null)
   return
  }
  lock.current=true;setBusy(true);setError('');setApply(null)
  try{
   // A PUT applies the whole request view, so the model half must ride along:
   // sending only the product fields would clear the gateway connection.
   const body: Partial<SettingsView> = { ...settingsModelPayload(data), mcp_servers: parsed.value }
   if(searchKey.trim()) body.search_tavily_key = searchKey.trim()
   if(clearKey) body.clear_search_key = true
   const next = await api.saveSettings(body)
   settings.setData(next)
   baseline.current = mcpServersDraftText(next.mcp_servers)
   setDraft(baseline.current)
   setTouched(false); setSearchKey(''); setClearKey(false)
   setApply(settingsApplyNotice(next))
  }catch(e){setError(e instanceof Error?e.message:String(e))}finally{lock.current=false;setBusy(false)}
 }
 return <Panel title="扩展工具" extra={<Badge variant="outline" size="sm">实例级</Badge>} bodyClassName="@container space-y-4">
  <p className="text-body text-ink-2">
   配置 scan 节点上的 MCP 服务器和 Tavily 搜索。节点启动时读取配置，保存后会提示是否需要重启。
  </p>
  {/* Visibility model: MCP is a process-level command registry on the scan
      node. It is not a per-role switch, so the commander and executor sessions
      on the same node see the same servers. */}
  <div className="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border border-hairline bg-surface-2/30 px-3 py-2 text-caption text-ink-3">
   <Badge size="sm" variant={mcpCount > 0 ? 'success' : 'muted'}>
    {mcpCount > 0 ? `已配置 ${mcpCount} 个 MCP 服务器` : 'MCP 未启用'}
   </Badge>
   <span className="min-w-0 basis-60 grow">
    同一 scan 节点上的指挥官和执行者共享这些服务器。
   </span>
  </div>
  {data?.product_error && <Callout tone="destructive">已保存的产品配置无法解析：<span className="zrcin-break">{data.product_error}</span></Callout>}
  {settings.error && <Callout tone="destructive">读取设置失败：{settings.error}</Callout>}
  <form noValidate onSubmit={(event) => { event.preventDefault(); void save() }} className="space-y-4">
   <fieldset disabled={busy||settings.loading||!data} className="space-y-4">
    <div className="block space-y-1.5">
     <label htmlFor={jsonID} className="block text-[12px] font-medium leading-4 text-ink-2">MCP 服务器（JSON）</label>
     <Textarea
      id={jsonID}
      aria-label="MCP 服务器 JSON"
      aria-describedby={[jsonHintID, error ? jsonErrorID : ''].filter(Boolean).join(' ')}
      aria-invalid={error ? true : undefined}
      data-user-invalid={error ? 'true' : undefined}
      rows={8}
      spellCheck={false}
      autoComplete="off"
      className="font-mono text-caption"
      value={draft}
      onChange={(e) => { setDraft(e.target.value); setTouched(true); setError('') }}
      placeholder={'{\n  "playwright": {\n    "command": "npx",\n    "args": ["-y", "@playwright/mcp"],\n    "env": { "TOKEN": "***" }\n  }\n}'}
     />
     {error ? (
      <span id={jsonErrorID} className="flex items-start gap-1 text-[11px] leading-4 text-destructive">
       <TriangleAlert aria-hidden="true" className="mt-0.5 h-3 w-3 shrink-0" />
       <span className="zrcin-break">{error}</span>
      </span>
     ) : (
      <span id={jsonHintID} className="block text-[11px] leading-4 text-ink-3">
       别名可用字母、数字、- 和 _。每个服务器填写 command 或 url 中的一项。留空或填写 {'{}'} 会清空配置，保留 *** 会沿用已保存的密钥。
      </span>
     )}
    </div>
    {warnings.length > 0 && (
     <Callout tone="warning">
      <ul role="list" className="space-y-0.5">
       {warnings.map((warning) => <li key={warning} className="zrcin-break">{warning}</li>)}
      </ul>
     </Callout>
    )}
    <div className="block space-y-1.5">
     <label htmlFor={keyID} className="block text-[12px] font-medium leading-4 text-ink-2">Tavily 搜索 Key</label>
     <div className="flex flex-wrap gap-1.5">
      <div className="flex min-w-0 flex-1 gap-1.5">
       <Input
        id={keyID}
        aria-label="Tavily 搜索 Key"
        aria-describedby={keyHintID}
        type={revealKey ? 'text' : 'password'}
        autoComplete="new-password"
        spellCheck={false}
        autoCapitalize="none"
        enterKeyHint="next"
        value={searchKey}
        onChange={(e) => { setSearchKey(e.target.value); if (e.target.value) setClearKey(false) }}
        placeholder={data?.search_has_key ? '留空保留已保存的 key' : '填写 Tavily key（多个用逗号分隔）'}
        className="min-w-0 flex-1"
       />
       <Button
        type="button"
        size="icon-sm"
        variant="ghost"
        aria-pressed={revealKey}
        aria-label={revealKey ? '隐藏 Tavily Key' : '显示新输入的 Tavily Key'}
        title={revealKey ? '隐藏 Tavily Key' : '显示新输入的 Tavily Key'}
        onClick={() => setRevealKey((current) => !current)}
       >
        {revealKey ? <EyeOff className="h-4 w-4" aria-hidden="true" /> : <Eye className="h-4 w-4" aria-hidden="true" />}
       </Button>
      </div>
      <Button
       type="button"
       size="sm"
       variant={clearKey ? 'destructive' : 'outline'}
       disabled={!data?.search_has_key}
       aria-pressed={clearKey}
       onClick={() => { setClearKey((current) => !current); setSearchKey('') }}
      >
       <KeyRound className="h-3.5 w-3.5" aria-hidden="true" /> {clearKey ? '取消清除' : '清除已保存 Key'}
      </Button>
     </div>
     <span id={keyHintID} className="block text-[11px] leading-4 text-ink-3">
      {clearKey ? '保存后会清除 Tavily Key。' : `${searchKeyStatus(data ?? { search_has_key: false })}。留空会保留当前密钥。`}
     </span>
    </div>
   </fieldset>
   <button type="submit" tabIndex={-1} aria-hidden="true" className="hidden" />
  </form>
  <div aria-live="polite" className="space-y-2">
   {apply && <Callout tone={apply.tone}>{apply.text}</Callout>}
   {error && <Callout tone="destructive">{error}</Callout>}
  </div>
  <div className="zrcin-settings-actions flex flex-wrap items-center gap-2">
   <Button onClick={() => void save()} disabled={busy||!data||!dirty}>
    {busy && <Spinner size="sm" />} 保存扩展工具
   </Button>
   <Button type="button" variant="outline" onClick={() => settings.reload()} disabled={busy||settings.refreshing}>
    刷新配置
   </Button>
  </div>
 </Panel>
}

/**
 * 流量捕获：the scan node's capture-directory retention cap.
 *
 * One number for the whole node — the capture directory is shared by every
 * project on that machine, so this is not a per-project body quota and zrcin
 * keeps no project-level copy of capture bodies. The wire field is bytes
 * (`traffic_body_retention_bytes`); the operator edits MiB. 0/absent means the
 * generated default applies and is shown as "默认 2 GiB（未显式设置）", never 0.
 * The runtime yaml is read when the scan starts, so a changed value needs the
 * scan node restart the save response reports.
 */
export function TrafficRetentionPanel({ settings }: { settings: AsyncState<SettingsView> }) {
 const data = settings.data
 const [draft,setDraft] = useState('')
 const [busy,setBusy] = useState(false)
 const [error,setError] = useState('')
 const [fieldError,setFieldError] = useState('')
 const [apply,setApply] = useState<{tone:'success'|'warning'|'info';text:string}|null>(null)
 const baseline = useRef<string>()
 const lock = useRef(false)
 const uid = useId()
 const inputID = `${uid}-retention`
 const hintID = `${uid}-retention-hint`
 const errorID = `${uid}-retention-error`
 const inputRef = useRef<HTMLInputElement>(null)
 useEffect(()=>{
  if(!data) return
  const next = retentionDraft(data.traffic_body_retention_bytes)
  const old = baseline.current
  baseline.current = next
  setDraft(current => (old === undefined || current === old) ? next : current)
 },[data])
 const dirty = !!data && baseline.current !== undefined && draft !== baseline.current
 async function save(){
  if(lock.current || !data || !dirty) return
  const problem = retentionProblem(draft)
  if(problem){
   setFieldError(problem); setError(''); setApply(null)
   inputRef.current?.focus()
   return
  }
  lock.current=true;setBusy(true);setError('');setFieldError('');setApply(null)
  try{
   // A PUT applies the whole settings view, so the model half rides along; only
   // this one traffic field is added on top of it.
   const next = await api.saveSettings({
    ...settingsModelPayload(data),
    traffic_body_retention_bytes: retentionBytesFromDraft(draft),
   })
   settings.setData(next)
   baseline.current = retentionDraft(next.traffic_body_retention_bytes)
   setDraft(baseline.current)
   setApply(settingsApplyNotice(next))
  }catch(e){setError(e instanceof Error?e.message:String(e))}finally{lock.current=false;setBusy(false)}
 }
 const storedBytes = data?.traffic_body_retention_bytes
 return <Panel
  title="流量捕获"
  extra={<Badge variant="outline" size="sm">scan 节点 · 所有项目共享</Badge>}
  bodyClassName="@container space-y-3"
  data-testid="traffic-retention"
 >
  <p className="text-body text-ink-2">
   设置 scan 节点 <code className="rounded bg-surface-2 px-1 font-mono text-caption">.http</code> 捕获目录的总容量。该节点上的项目共享这个上限。
  </p>
  <form noValidate onSubmit={(event) => { event.preventDefault(); void save() }} className="grid min-w-0 gap-3 @md:grid-cols-[minmax(0,280px)_auto] @md:items-start">
   <div className="block space-y-1.5">
    <label htmlFor={inputID} className="block text-ui font-medium text-ink-2">捕获保留上限（MiB）</label>
    <div className="flex items-center gap-1.5">
     <Input
      id={inputID}
      ref={inputRef}
      aria-label="捕获保留上限（MiB）"
      aria-describedby={[hintID, fieldError ? errorID : ''].filter(Boolean).join(' ')}
      aria-invalid={fieldError ? true : undefined}
      data-user-invalid={fieldError ? 'true' : undefined}
      type="number"
      min={TRAFFIC_RETENTION_MIN_MIB}
      max={TRAFFIC_RETENTION_MAX_MIB}
      step={1}
      inputMode="numeric"
      enterKeyHint="done"
      value={draft}
      onChange={(e) => { setDraft(e.target.value); setFieldError('') }}
      placeholder="2048"
      disabled={busy || settings.loading || !data}
      className="min-w-0 flex-1"
     />
     <span className="shrink-0 text-[11px] text-ink-3">MiB</span>
     <span className="zrcin-nums shrink-0 font-mono text-[11px] text-ink-3">{retentionStatusText(storedBytes)}</span>
    </div>
    {fieldError ? (
     <span id={errorID} className="flex items-start gap-1 text-[11px] leading-4 text-destructive">
      <TriangleAlert aria-hidden="true" className="mt-0.5 h-3 w-3 shrink-0" />
      <span>{fieldError}</span>
     </span>
    ) : (
     <span id={hintID} className="block text-[11px] leading-4 text-ink-3">
      范围为 {TRAFFIC_RETENTION_MIN_MIB}–1,048,576 MiB。留空恢复默认值（2 GiB）。
     </span>
    )}
   </div>
   <div className="flex flex-wrap items-center gap-2 @md:pt-[26px]">
    <Button
     type="button"
     size="sm"
     variant="secondary"
     onClick={() => void save()}
     disabled={busy || !data || !dirty}
     aria-busy={busy}
     aria-label="保存捕获保留上限"
    >
     {busy && <Spinner size="sm" className="h-3.5 w-3.5" />}
     {busy ? '保存中…' : '保存保留上限'}
    </Button>
   </div>
  </form>
  <p className="text-[11px] leading-relaxed text-ink-3">
   保存后需重启 scan 节点生效。单条正文默认上限 8 MiB，可通过 <code className="rounded bg-surface-2 px-1 font-mono text-[11px]">traffic.body_max_bytes</code> 调整。
  </p>
  <div aria-live="polite" className="space-y-2">
   {apply && <Callout tone={apply.tone}>{apply.text}</Callout>}
   {error && <Callout tone="destructive">{error}</Callout>}
   {settings.error && <Callout tone="warning">读取设置失败：{settings.error}</Callout>}
  </div>
 </Panel>
}

/**
 * Hub 实际生效的配置: the running host's own configuration view next to the
 * file's values, plus one 测试连接 for the host's external dependencies. This is
 * the「我改了配置但节点没生效」answer: the hub view is the engine's own protojson
 * relayed verbatim, so a drift between file and host is visible instead of
 * guessed. Unreachable host is a state (info), a refused check is the host's
 * verbatim error.
 */
function HubConfigPanel({ settings }: { settings: AsyncState<SettingsView> }) {
 const view = useLoad(api.hubConfig, [])
 const [checking, setChecking] = useState(false)
 const [checks, setChecks] = useState<HubConnectionCheck[] | null>(null)
 const [testError, setTestError] = useState('')
 const uid = useId()
 const file = settings.data
 const rows = file ? hubConfigRows(file, view.data) : []
 const mismatch = rows.some((row) => !row.match)
 const hubUnavailable = !!view.error && /host_unavailable|宿主管理端点/.test(view.error)
 async function test() {
  if (checking) return
  setChecking(true); setTestError('')
  try {
   setChecks(await api.testHubConnection())
  } catch (e) {
   setTestError(e instanceof Error ? e.message : String(e))
  } finally {
   setChecking(false)
  }
 }
 return <Panel
  title="Hub 实际生效的配置"
  extra={<Badge variant="outline" size="sm">{view.loading && !view.data ? '读取中…' : view.data ? (view.data.loaded ? `已加载 · ${view.data.llm?.active?.model || '无模型'}` : '未加载') : '宿主不可达'}</Badge>}
  bodyClassName="@container space-y-3"
  data-testid="hub-config"
 >
  <p className="text-body text-ink-2">
   左右对照文件里的值与运行中 Hub 眼里的生效值；排查「改了配置但节点没生效」从这里看起。
  </p>
  {view.error ? (
   <Callout tone={hubUnavailable ? 'info' : 'destructive'}>
    {hubUnavailable ? '本机没有运行中的宿主（或管理端点不可拨号），生效值暂不可读。' : `读取 Hub 配置失败：${view.error}`}
   </Callout>
  ) : view.loading && !view.data ? (
   <Skeleton className="h-28 w-full rounded-xl" />
  ) : view.data ? (
   <div className="overflow-x-auto">
    <table className="w-full min-w-[26rem] border-collapse text-ui">
     <thead>
      <tr className="text-left text-caption text-ink-3">
       <th scope="col" className="py-1.5 pr-3 font-medium">字段</th>
       <th scope="col" className="py-1.5 pr-3 font-medium">文件里的值</th>
       <th scope="col" className="py-1.5 pr-3 font-medium">Hub 生效值</th>
      </tr>
     </thead>
     <tbody>
      {rows.map((row) => (
       <tr key={row.field} className="border-t border-hairline">
        <th scope="row" className="py-1.5 pr-3 text-left font-mono text-caption text-ink-2">{row.field}</th>
        <td className="zrcin-break py-1.5 pr-3 text-ink-2">{row.file}</td>
        <td className="zrcin-break py-1.5 pr-3">
         <span className={row.match ? 'text-ink-2' : 'text-warning'}>{row.hub}</span>
         {!row.match && <Badge size="sm" variant="warning" className="ml-2">不一致</Badge>}
        </td>
       </tr>
      ))}
     </tbody>
    </table>
   </div>
  ) : null}
  <div className="flex flex-wrap items-center gap-2">
   <Button size="sm" variant="outline" onClick={() => void test()} disabled={checking || !view.data} aria-busy={checking}>
    {checking ? <Spinner size="sm" className="h-3.5 w-3.5" /> : <Cable className="h-3.5 w-3.5" aria-hidden="true" />}
    测试连接
   </Button>
   {mismatch && view.data && <span className="text-caption text-warning">文件与 Hub 生效值不一致：保存设置或重启宿主后核对。</span>}
   <Button size="sm" variant="ghost" onClick={() => view.reload()} disabled={view.refreshing}>
    刷新
   </Button>
  </div>
  {checks && checks.length > 0 && (
   <ul className="space-y-1.5" aria-label="连通性检查结果">
    {checks.map((check) => (
     <li key={check.name} className="flex items-start gap-2 rounded-lg border border-hairline px-3 py-1.5">
      <span className="min-w-0 flex-1">
       <span className="block font-mono text-caption text-ink-1">{check.name}</span>
       <span className={`zrcin-break block text-caption ${check.ok ? 'text-success' : 'text-destructive'}`}>{hubCheckLine(check)}</span>
      </span>
      <Badge size="sm" variant={check.ok ? 'success' : 'danger'}>{check.ok ? '通过' : '失败'}</Badge>
     </li>
    ))}
   </ul>
  )}
  {checks && checks.length === 0 && <Callout tone="info">宿主没有返回任何检查项。</Callout>}
  <div aria-live="polite" className="space-y-2">
   {testError && <Callout tone="destructive">测试请求失败：{testError}</Callout>}
  </div>
 </Panel>
}

/** harness 约定：agent.tools 键不存在与显式空数组都等于全部可选组启用；
 *  面板按这个语义显示勾选与数量。 */
function optionalToolsEnabled(data: SettingsView | undefined): string[] {
 if (!data) return []
 const all = (data.optional_tools_all ?? []).map(tool => tool.name)
 if (!data.optional_tools || data.optional_tools.length === 0) return all
 // 旧配置里已存的目录外名字（如已移除的 record）不显示，下次保存自然去掉。
 return data.optional_tools.filter(name => all.includes(name))
}

/**
 * 可选工具组: the harness's agent.tools. The registry comes from the server
 * (the engine's assembly call sites); the selection is the full list on the
 * wire, so unchecking everything writes an empty agent.tools — the harness's
 * "all groups enabled" default. Tool groups are assembled at scan start, so a
 * changed save reports the restart like the product sections do.
 */
export function OptionalToolsPanel({ settings }: { settings: AsyncState<SettingsView> }) {
 const data = settings.data
 const registry = data?.optional_tools_all ?? []
 const [selected, setSelected] = useState<string[]>([])
 const baseline = useRef<string[] | null>(null)
 const [busy, setBusy] = useState(false)
 const [error, setError] = useState('')
 const [apply, setApply] = useState<{ tone: 'success' | 'warning' | 'info'; text: string } | null>(null)
 const lock = useRef(false)
 useEffect(() => {
  if (!data) return
  const enabled = optionalToolsEnabled(data)
  const old = baseline.current
  baseline.current = [...enabled].sort()
  setSelected(current => (old === null ? [...enabled].sort() : current))
 }, [data])
 const dirty = !!data && baseline.current !== null && JSON.stringify([...selected].sort()) !== JSON.stringify(baseline.current)
 const enabledCount = data ? optionalToolsEnabled(data).length : 0
 function toggle(name: string, on: boolean) {
  setSelected(current => (on ? [...current, name] : current.filter(n => n !== name)))
  setError(''); setApply(null)
 }
 async function save() {
  if (lock.current || !data || !dirty) return
  const problem = optionalToolsProblem(selected, registry)
  if (problem) { setError(problem); return }
  lock.current = true
  setBusy(true); setError(''); setApply(null)
  try {
   const next = await api.saveSettings({
    ...settingsModelPayload(data),
    optional_tools: optionalToolsPayload(selected),
   })
   settings.setData(next)
   const enabled = optionalToolsEnabled(next)
   baseline.current = [...enabled].sort()
   setSelected([...enabled].sort())
   setApply(settingsApplyNotice(next))
  } catch (e) { setError(e instanceof Error ? e.message : String(e)) } finally { lock.current = false; setBusy(false) }
 }
 return <Panel
  title="可选工具"
  extra={<Badge variant="outline" size="sm">{enabledCount > 0 ? `启用 ${enabledCount}/${registry.length}` : '全部启用'}</Badge>}
  bodyClassName="@container space-y-3"
  data-testid="optional-tools-settings"
 >
  <p className="text-body text-ink-2">
   选择宿主开放给会话的可选能力组。不勾选任何组 = 全部启用（harness 缺省）。
  </p>
  {registry.length === 0 ? (
   <EmptyState compact title="没有可配置的工具组" description="上游引擎没有声明可选工具组。" />
  ) : (
   <fieldset disabled={busy || !data} className="space-y-2">
    {registry.map(tool => (
     <label key={tool.name} className="flex cursor-pointer items-start gap-2.5 rounded-lg border border-hairline bg-surface-2/30 px-3 py-2 text-ui text-ink-2 hover:border-ink-3/40">
      <Checkbox
       aria-label={`启用工具组 ${tool.name}`}
       className="mt-0.5"
       checked={selected.includes(tool.name)}
       onCheckedChange={(on) => toggle(tool.name, on === true)}
      />
      <span className="min-w-0">
       <span className="font-mono text-caption text-ink-1">{tool.name}</span>
       <span className="block text-caption text-ink-3">{tool.label}</span>
      </span>
     </label>
    ))}
   </fieldset>
  )}
  <div className="zrcin-settings-actions flex flex-wrap items-center gap-2">
   <Button onClick={() => void save()} disabled={busy || !data || !dirty} aria-busy={busy}>
    {busy && <Spinner size="sm" />} 保存工具组
   </Button>
   <span className="text-caption text-ink-3">保存后随宿主重启生效。</span>
  </div>
  <div aria-live="polite" className="space-y-2">
   {apply && <Callout tone={apply.tone}>{apply.text}</Callout>}
   {error && <Callout tone="destructive">{error}</Callout>}
   {settings.error && <Callout tone="warning">读取设置失败：{settings.error}</Callout>}
  </div>
 </Panel>
}

/**
 * 技能库: the instance skills directory (<数据目录>/skills/<名字>/SKILL.md) that
 * every dispatch resolves an intent's skills field against. Upload takes a zip
 * whose SKILL.md names the skill; a duplicate is a 409 the panel turns into an
 * explicit overwrite confirm. Delete is a destructive confirm — the embedded
 * skills are restored by the next control-plane start, an uploaded one is gone.
 */
function SkillsPanel() {
 const library = useLoad(api.skills, [])
 const confirm = useConfirm()
 const [busy, setBusy] = useState(false)
 const [error, setError] = useState('')
 const [notice, setNotice] = useState('')
 const fileRef = useRef<HTMLInputElement>(null)
 const pending = useRef<File | null>(null)
 const skills = library.data ?? []

 async function upload(file: File, overwrite: boolean) {
  setBusy(true); setError(''); setNotice('')
  try {
   const result = await api.uploadSkill(file, overwrite)
   setNotice(`已安装技能 ${result.skill.name}。`)
   await library.reload()
  } catch (e) {
   if (e instanceof ApiError && e.code === 'skill_exists') {
    if (await confirm({
     title: '已存在同名技能，覆盖？',
     description: `${e.message}覆盖会整目录替换同名技能。`,
     confirmLabel: '覆盖',
     destructive: true,
    })) {
     await upload(file, true)
     return
    }
    setNotice('未覆盖，保留已存在的同名技能。')
   } else {
    setError(e instanceof Error ? e.message : String(e))
   }
  } finally { setBusy(false) }
 }

 function pickFile() { fileRef.current?.click() }

  async function onFile(event: ChangeEvent<HTMLInputElement>) {
  const file = event.target.files?.[0]
  event.target.value = ''
  if (!file) return
  if (!file.name.toLowerCase().endsWith('.zip')) {
   setError('技能包是 zip 压缩包（里面有 SKILL.md）。')
   return
  }
  pending.current = file
  await upload(file, false)
  pending.current = null
 }

 async function remove(name: string) {
  if (!(await confirm({
   title: `删除技能「${name}」？`,
   description: '从技能库整目录移除；已派发的意图不受影响，之后的派发无法再选它。',
   confirmLabel: '删除',
   destructive: true,
  }))) return
  setBusy(true); setError(''); setNotice('')
  try {
   await api.deleteSkill(name)
   setNotice(`已删除技能 ${name}。`)
   await library.reload()
  } catch (e) {
   setError(e instanceof Error ? e.message : String(e))
  } finally { setBusy(false) }
 }

 return <Panel
  title="技能"
  extra={<Badge variant="outline" size="sm">{skills.length > 0 ? `${skills.length} 个技能` : '库为空'}</Badge>}
  bodyClassName="@container space-y-3"
  data-testid="skills-settings"
 >
  <p className="text-body text-ink-2">
   技能在派发时按名字随意图交给执行者。管理这里是实例级的技能库，内置技能随二进制提供。
  </p>
  <input
   ref={fileRef}
   type="file"
   accept=".zip,application/zip"
   className="hidden"
   aria-hidden="true"
   tabIndex={-1}
   onChange={(e) => void onFile(e)}
  />
  <div className="flex flex-wrap items-center gap-2">
   <Button size="sm" variant="outline" onClick={pickFile} disabled={busy} aria-busy={busy}>
    {busy ? <Spinner size="sm" className="h-3.5 w-3.5" /> : <Upload className="h-3.5 w-3.5" aria-hidden="true" />}
    上传技能包（zip）
   </Button>
   <Button size="sm" variant="ghost" onClick={() => library.reload()} disabled={busy || library.refreshing}>
    刷新
   </Button>
  </div>
  {library.loading && !library.data ? <SkeletonList count={3} /> : skills.length === 0 ? (
   <EmptyState compact title="技能库为空" description="上传一个含 SKILL.md 的 zip；内置技能由控制面启动时装入。" />
  ) : (
   <ul className="space-y-1.5">
    {skills.map(skill => (
     <li key={skill.name} className="zrcin-hover-row flex items-start gap-2 rounded-lg border border-hairline px-3 py-2">
      <span className="min-w-0 flex-1">
       <span className="flex items-center gap-2">
        <span className="truncate font-mono text-caption text-ink-1">{skill.name}</span>
        {skill.builtin && <Badge size="sm" variant="muted">内置</Badge>}
       </span>
       {skill.description && <span className="zrcin-break block text-caption text-ink-3">{skill.description}</span>}
      </span>
      {!skill.builtin && (
       <Button
        size="icon-sm"
        variant="ghost"
        aria-label={`删除技能 ${skill.name}`}
        title={`删除技能 ${skill.name}`}
        disabled={busy}
        onClick={() => void remove(skill.name)}
       >
        <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
       </Button>
      )}
     </li>
    ))}
   </ul>
  )}
  <div aria-live="polite" className="space-y-2">
   {notice && <Callout tone="success">{notice}</Callout>}
   {error && <Callout tone="destructive">{error}</Callout>}
   {library.error && <Callout tone="destructive">读取技能库失败：{library.error}</Callout>}
  </div>
 </Panel>
}

/**
 * 观测导出: the OTLP environment injected into the host child. The harness's
 * otelext (OptionsFromEnv) reads the standard OTEL_* contract from the child
 * environment; with an endpoint configured the node also starts observing
 * tools/commands/processes, which is what makes those spans useful. Values are
 * endpoints and service names, not credentials, so they echo back verbatim.
 * The pairs only apply at host start, so a changed save reports the restart the
 * same way the product sections do.
 */
export function ObservabilityPanel({ settings }: { settings: AsyncState<SettingsView> }) {
 const data = settings.data
 const [rows, setRows] = useState<{ key: string; value: string }[]>([])
 const baseline = useRef('')
 const [busy, setBusy] = useState(false)
 const [error, setError] = useState('')
 const [fieldError, setFieldError] = useState('')
 const [apply, setApply] = useState<{ tone: 'success' | 'warning' | 'info'; text: string } | null>(null)
 const lock = useRef(false)
 const uid = useId()
 useEffect(() => {
  if (!data) return
  const next = JSON.stringify(data.otel_env ?? {})
  const old = baseline.current
  baseline.current = next
  setRows(current => (old === '' ? sortedOtelEntries(data.otel_env).map(([key, value]) => ({ key, value })) : current))
 }, [data])
 const draftProblem = otelEnvProblem(Object.fromEntries(rows.filter(r => r.key.trim()).map(r => [r.key.trim(), r.value])))
 const duplicateKey = (() => {
  const seen = new Set<string>()
  for (const row of rows) {
   const key = row.key.trim()
   if (!key) continue
   if (seen.has(key)) return key
   seen.add(key)
  }
  return ''
 })()
 const dirty = !!data && baseline.current !== '' && JSON.stringify(Object.fromEntries(sortedOtelEntries(data.otel_env))) !== JSON.stringify(Object.fromEntries(rows.filter(r => r.key.trim()).map(r => [r.key.trim(), r.value])))
 async function save() {
  if (lock.current || !data || !dirty) return
  const problem = draftProblem ?? (duplicateKey ? `键「${duplicateKey}」重复了` : null)
  if (problem) {
   setFieldError(problem); setError(''); setApply(null)
   return
  }
  lock.current = true
  setBusy(true); setError(''); setFieldError(''); setApply(null)
  try {
   // A PUT applies the whole request view, so the model half rides along;
   // carrying otel_env replaces the whole map ({} clears every pair).
   const next = await api.saveSettings({
    ...settingsModelPayload(data),
    otel_env: Object.fromEntries(rows.filter(r => r.key.trim()).map(r => [r.key.trim(), r.value])),
   })
   settings.setData(next)
   baseline.current = JSON.stringify(next.otel_env ?? {})
   setRows(sortedOtelEntries(next.otel_env).map(([key, value]) => ({ key, value })))
   setApply(settingsApplyNotice(next))
  } catch (e) { setError(e instanceof Error ? e.message : String(e)) } finally { lock.current = false; setBusy(false) }
 }
 return <Panel
  title="观测导出"
  extra={<Badge variant="outline" size="sm">{(data?.otel_env && Object.keys(data.otel_env).length > 0) ? `已配置 ${Object.keys(data.otel_env).length} 个变量` : '未配置'}</Badge>}
  bodyClassName="@container space-y-3"
  data-testid="observability-settings"
 >
  <p className="text-body text-ink-2">
   把宿主的工具、命令与进程观测导出到 OpenTelemetry。填 OTLP 端点即启用；不配置则不导出。
  </p>
  {rows.length === 0 ? (
   <EmptyState compact title="未配置 OTLP 端点" description="添加 OTEL_EXPORTER_OTLP_ENDPOINT 后，节点会随导出开启三类观测。" />
  ) : (
   <div className="space-y-2">
    {rows.map((row, index) => (
     <div key={index} className="grid gap-1.5 sm:grid-cols-[minmax(0,5fr)_minmax(0,6fr)_auto] sm:items-center">
      <Input
       aria-label={`变量名 ${index + 1}`}
       value={row.key}
       spellCheck={false}
       autoCapitalize="none"
       autoComplete="off"
       placeholder="OTEL_EXPORTER_OTLP_ENDPOINT"
       className="min-w-0 font-mono text-caption"
       onChange={(e) => { setRows(current => current.map((r, i) => i === index ? { ...r, key: e.target.value } : r)); setFieldError('') }}
      />
      <Input
       aria-label={`变量值 ${index + 1}`}
       value={row.value}
       spellCheck={false}
       autoComplete="off"
       placeholder="http://collector.internal:4318"
       className="min-w-0 font-mono text-caption"
       onChange={(e) => { setRows(current => current.map((r, i) => i === index ? { ...r, value: e.target.value } : r)); setFieldError('') }}
      />
      <Button
       type="button"
       size="icon-sm"
       variant="ghost"
       aria-label={`移除 ${row.key || '变量'}`}
       onClick={() => { setRows(current => current.filter((_, i) => i !== index)); setFieldError('') }}
      >
       <X className="h-3.5 w-3.5" aria-hidden="true" />
      </Button>
     </div>
    ))}
   </div>
  )}
  <div className="flex flex-wrap items-center gap-2">
   <Button
    type="button"
    size="sm"
    variant="outline"
    onClick={() => { setRows(current => [...current, { key: '', value: '' }]); setFieldError('') }}
   >
    <Plus className="h-3.5 w-3.5" aria-hidden="true" /> 添加变量
   </Button>
   <Button type="button" size="sm" variant="secondary" onClick={() => void save()} disabled={busy || !dirty} aria-busy={busy}>
    {busy && <Spinner size="sm" className="h-3.5 w-3.5" />}
    保存观测导出
   </Button>
  </div>
  <p className="text-caption text-ink-3">
   只接受 OTEL_ 开头的键。端点示例：OTEL_EXPORTER_OTLP_ENDPOINT=http://collector:4318；协议只支持 http/protobuf。保存后随宿主重启生效。
  </p>
  <div aria-live="polite" className="space-y-2">
   {apply && <Callout tone={apply.tone}>{apply.text}</Callout>}
   {(fieldError || draftProblem) && <Callout tone="destructive">{fieldError || draftProblem}</Callout>}
   {error && <Callout tone="destructive">{error}</Callout>}
   {settings.error && <Callout tone="warning">读取设置失败：{settings.error}</Callout>}
  </div>
 </Panel>
}

/**
 * The auxiliary concurrency gate: one instance-level bound shared by verifier
 * and report runs. Saving writes through the runtime-settings endpoint; an
 * omitted field keeps its stored value.
 */
function RuntimeConcurrencyPanel({ runtime }: { runtime: AsyncState<RuntimeSettings> }) {
 const [draft, setDraft] = useState('')
 const baseline = useRef<string>()
 const lock = useRef(false)
 const [busy, setBusy] = useState(false)
 const [error, setError] = useState('')
 const [notice, setNotice] = useState('')
 const uid = useId()
 const inputRef = useRef<HTMLInputElement>(null)
 const inputID = `${uid}-concurrency`
 const hintID = `${uid}-concurrency-hint`
 const errorID = `${uid}-concurrency-error`

 const current = runtime.data?.auxiliary_concurrency
 const max = runtime.data?.max_auxiliary_concurrency ?? 8
 const dirty = runtime.data != null && draft !== String(current)
 useEffect(() => {
  if (current === undefined) return
  const next = String(current)
  const old = baseline.current
  baseline.current = next
  setDraft(value => old === undefined || value === old ? next : value)
 }, [current])

 async function save() {
  if (lock.current || !dirty) return
  const problem = concurrencyProblem(draft, max)
  if (problem) {
   setError(problem); setNotice('')
   inputRef.current?.focus()
   return
  }
  lock.current = true
  setBusy(true); setError(''); setNotice('')
  try {
   const next = await api.saveRuntimeSettings({ auxiliary_concurrency: Number(draft) })
   runtime.setData(next)
   setDraft(String(next.auxiliary_concurrency))
   setNotice('已保存。新提交的复核与报告按此上限调度。')
  } catch (e) {
   setError(e instanceof Error ? e.message : String(e))
  } finally {
   lock.current = false
   setBusy(false)
  }
 }

 return (
  <Panel
   title="复核与报告并发"
   extra={<Badge variant="outline" size="sm">实例级</Badge>}
   bodyClassName="@container space-y-3"
  >
   <form noValidate onSubmit={(event) => { event.preventDefault(); void save() }} className="grid min-w-0 gap-3 @md:grid-cols-[minmax(0,240px)_auto] @md:items-start">
    <SettingsField
     id={inputID}
     label="同时运行的复核/报告数"
     hintID={hintID}
     hint={runtime.loading ? '加载中…' : `当前 ${current ?? '…'}，必填，可设 1–${max}`}
     errorID={errorID}
     error={error}
    >
     <Input
      id={inputID}
      ref={inputRef}
      type="number"
      min={1}
      max={max}
      step={1}
      required
      inputMode="numeric"
      enterKeyHint="done"
      value={draft}
      onChange={e => { setDraft(e.target.value); setError('') }}
      disabled={busy || !runtime.data}
      aria-label="复核与报告并发"
      aria-invalid={error ? true : undefined} data-user-invalid={(error ? true : undefined) ? 'true' : undefined}
      aria-describedby={[hintID, error ? errorID : ''].filter(Boolean).join(' ')}
     />
    </SettingsField>
    <div className="flex flex-wrap items-center gap-2 @md:pt-[26px]">
     <Button type="button" size="sm" variant="secondary" onClick={() => void save()} disabled={busy || !runtime.data || !dirty} aria-busy={busy}>
      {busy && <Spinner size="sm" className="h-3.5 w-3.5" />}
      {busy ? '保存中…' : '保存并发'}
     </Button>
     {runtime.error && <Button type="button" size="xs" variant="outline" onClick={runtime.reload}>重试读取</Button>}
    </div>
   </form>
   <p className="text-caption text-ink-3">
    复核与报告共享此上限。默认一次运行一项，执行者使用各项目自己的并发设置。
   </p>
   <div aria-live="polite" className="space-y-2">
    {notice && <Callout tone="success">{notice}</Callout>}
    {runtime.error && <Callout tone="destructive">读取复核并发失败：{runtime.error}</Callout>}
   </div>
  </Panel>
 )
}

/**
 * 账号与安全: the operator's self-service account card. Two independent forms
 * — rename and re-password — each closed by the current password, which is
 * what stops a borrowed-but-active session from rewriting the account. The
 * server re-issues the session on success, so the login survives both changes.
 * There is one account per instance and no reset flow, which is why the
 * password form asks for the new password twice.
 */
function AccountPanel() {
 const uid = useId()
 const id = (name: string) => `${uid}-${name}`
 // Rename form state.
 const [newName,setNewName] = useState('')
 const [renamePass,setRenamePass] = useState('')
 const [renameBusy,setRenameBusy] = useState(false)
 const [renameError,setRenameError] = useState('')
 const [renameNotice,setRenameNotice] = useState('')
 // Password form state.
 const [currentPass,setCurrentPass] = useState('')
 const [nextPass,setNextPass] = useState('')
 const [confirmPass,setConfirmPass] = useState('')
 const [passBusy,setPassBusy] = useState(false)
 const [passError,setPassError] = useState('')
 const [passNotice,setPassNotice] = useState('')

 const usernameProblem = (value:string) =>
  USERNAME_RULE.test(value) ? '' : '用户名需为 3–32 位字母、数字、下划线或连字符。'
 const passwordProblem = (value:string) => {
  if (value.length < 8) return '密码至少 8 位。'
  if (!/[A-Za-z]/.test(value) || !/\d/.test(value)) return '密码需同时包含字母和数字。'
  return ''
 }

 async function rename(event: FormEvent) {
  event.preventDefault()
  if (renameBusy) return
  const problem = usernameProblem(newName.trim())
  if (problem) { setRenameError(problem); setRenameNotice(''); return }
  if (!renamePass) { setRenameError('请输入当前密码以确认身份。'); setRenameNotice(''); return }
  setRenameBusy(true); setRenameError(''); setRenameNotice('')
  try {
   await api.updateAccount({ currentPassword: renamePass, username: newName.trim() })
   setRenameNotice(`用户名已改为 ${newName.trim()}，后续登录请使用新用户名。`)
   setNewName(''); setRenamePass('')
  } catch (e) {
   setRenameError(e instanceof Error ? e.message : String(e))
  } finally {
   setRenameBusy(false)
  }
 }

 async function changePassword(event: FormEvent) {
  event.preventDefault()
  if (passBusy) return
  const problem = passwordProblem(nextPass)
  if (problem) { setPassError(problem); setPassNotice(''); return }
  if (nextPass !== confirmPass) { setPassError('两次输入的新密码不一致。'); setPassNotice(''); return }
  if (!currentPass) { setPassError('请输入当前密码以确认身份。'); setPassNotice(''); return }
  setPassBusy(true); setPassError(''); setPassNotice('')
  try {
   await api.updateAccount({ currentPassword: currentPass, newPassword: nextPass })
   setPassNotice('密码已更新，其它设备上的登录已全部失效。')
   setCurrentPass(''); setNextPass(''); setConfirmPass('')
  } catch (e) {
   setPassError(e instanceof Error ? e.message : String(e))
  } finally {
   setPassBusy(false)
  }
 }

 return <Panel title="账号与安全" extra={<Badge variant="outline" size="sm">单管理员 · 修改需当前密码</Badge>} bodyClassName="grid items-start gap-6 @3xl:grid-cols-2">
  <form noValidate onSubmit={rename} className="space-y-4">
   <SettingsField id={id('rename-user')} label="新用户名" hintID={id('rename-user-hint')} hint="3–32 位字母、数字、下划线或连字符。">
    <Input id={id('rename-user')} aria-label="新用户名" aria-describedby={id('rename-user-hint')} type="text" autoComplete="username" spellCheck={false} autoCapitalize="none" enterKeyHint="next" value={newName} onChange={e=>{setNewName(e.target.value); setRenameError(''); setRenameNotice('')}} placeholder="新的登录用户名" />
   </SettingsField>
   <SettingsField id={id('rename-pass')} label="当前密码" hint="修改任何账号信息都要先确认当前密码。">
    <Input id={id('rename-pass')} aria-label="当前密码" type="password" autoComplete="current-password" enterKeyHint="done" value={renamePass} onChange={e=>{setRenamePass(e.target.value); setRenameError('')}} />
   </SettingsField>
   <div aria-live="polite" className="space-y-2">
    {renameNotice && <Callout tone="success">{renameNotice}</Callout>}
    {renameError && <Callout tone="destructive">{renameError}</Callout>}
   </div>
   <Button type="submit" disabled={renameBusy || !newName.trim() || !renamePass} aria-busy={renameBusy}>
    {renameBusy && <Spinner size="sm" />} 修改用户名
   </Button>
  </form>
  <form noValidate onSubmit={changePassword} className="space-y-4">
   <SettingsField id={id('pass-current')} label="当前密码">
    <Input id={id('pass-current')} aria-label="当前密码" type="password" autoComplete="current-password" enterKeyHint="next" value={currentPass} onChange={e=>{setCurrentPass(e.target.value); setPassError('')}} />
   </SettingsField>
   <SettingsField id={id('pass-new')} label="新密码" hint="至少 8 位，需同时包含字母和数字。">
    <Input id={id('pass-new')} aria-label="新密码" type="password" autoComplete="new-password" enterKeyHint="next" value={nextPass} onChange={e=>{setNextPass(e.target.value); setPassError(''); setPassNotice('')}} />
   </SettingsField>
   <SettingsField id={id('pass-confirm')} label="确认新密码" error={confirmPass && nextPass !== confirmPass ? '两次输入不一致。' : undefined}>
    <Input id={id('pass-confirm')} aria-label="确认新密码" aria-invalid={confirmPass && nextPass !== confirmPass ? true : undefined} type="password" autoComplete="new-password" enterKeyHint="done" value={confirmPass} onChange={e=>{setConfirmPass(e.target.value); setPassError('')}} />
   </SettingsField>
   <div aria-live="polite" className="space-y-2">
    {passNotice && <Callout tone="success">{passNotice}</Callout>}
    {passError && <Callout tone="destructive">{passError}</Callout>}
   </div>
   <Button type="submit" disabled={passBusy || !currentPass || !nextPass || !confirmPass} aria-busy={passBusy}>
    {passBusy && <Spinner size="sm" />} 修改密码
   </Button>
  </form>
 </Panel>
}

const USERNAME_RULE = /^[A-Za-z0-9_-]{3,32}$/

/** 测绘源凭据卡（recon + gateway 来源实例）：hunter/tavily 密钥 + 引擎声明的
 *  其余来源 + 源代理 + 单次限额。来源名单来自引擎（settings.recon.sources），
 *  前端不持有名单。scan 启动时读取，保存需重启本机宿主（响应如实转述）。
 *  密钥只写不读；代理读回打码，掩码回传沿用已存凭据。「配好了没有」的可观测
 *  信号是节点启动行与自检，外壳不另写一套测试。 */
export function ReconCard({ settings }: { settings: AsyncState<SettingsView> }) {
 const data = settings.data
 const view = data?.recon
 const [hunterKey,setHunterKey] = useState('')
 const [clearHunter,setClearHunter] = useState(false)
 const [tavilyKey,setTavilyKey] = useState('')
 const [clearTavily,setClearTavily] = useState(false)
 const [sourceKeys,setSourceKeys] = useState<Record<string,string>>({})
 const [sourceClears,setSourceClears] = useState<Record<string,boolean>>({})
 const [revealKeys,setRevealKeys] = useState(false)
 const [proxy,setProxy] = useState('')
 const [proxyTouched,setProxyTouched] = useState(false)
 const [limit,setLimit] = useState('')
 const [clearLimit,setClearLimit] = useState(false)
 const [busy,setBusy] = useState(false)
 const [error,setError] = useState('')
 const [notice,setNotice] = useState<{tone:'success'|'warning'|'info';text:string}|null>(null)
 useEffect(()=>{
  if(!data || proxyTouched) return
  setProxy(data.recon?.proxy ?? '')
 },[data, proxyTouched])
 useEffect(()=>{
  if(!data) return
  setLimit(data.recon?.limit != null ? String(data.recon.limit) : '')
  setClearLimit(false)
  setSourceKeys({})
  setSourceClears({})
 },[data])
 const limitDraft = limit.trim() === '' ? null : Number(limit)
 const limitValid = limit.trim() === '' || (Number.isInteger(limitDraft) && (limitDraft as number) >= 0)
 const limitChanged = clearLimit || (limitValid && limitDraft !== (view?.limit ?? null))
 const sourceDirty = Object.keys(sourceKeys).some(n => sourceKeys[n].trim() !== '') ||
  Object.keys(sourceClears).some(n => sourceClears[n])
 const dirty = !!data && (
  hunterKey.trim() !== '' || clearHunter || tavilyKey.trim() !== '' || clearTavily ||
  sourceDirty ||
  (proxyTouched && proxy.trim() !== (view?.proxy ?? '')) ||
  limitChanged
 )
 const configuredCount = (view?.hunter_key_set?1:0) + (view?.tavily_key_set?1:0) +
  (view?.sources ?? []).filter(s => s.key_set).length
 const uid = useId()

 async function save(){
  if(busy || !data || !dirty || !limitValid) return
  setBusy(true); setError(''); setNotice(null)
  try{
   const write: NonNullable<SettingsView['recon_write']> = {}
   if(clearHunter) write.clear_hunter_key = true
   else if(hunterKey.trim()) write.hunter_api_key = hunterKey.trim()
   if(clearTavily) write.clear_tavily_key = true
   else if(tavilyKey.trim()) write.tavily_key = tavilyKey.trim()
   if(sourceDirty){
    const sources: NonNullable<NonNullable<SettingsView['recon_write']>['sources']> = {}
    // 清除按钮会把该来源的输入同步置空，所以 entry 全覆盖：清除态与填了新值的
    // 来源都从这里出。
    for(const [name, value] of Object.entries(sourceKeys)){
     if(sourceClears[name]) sources[name] = { clear: true }
     else if(value.trim()) sources[name] = { key: value.trim() }
    }
    if(Object.keys(sources).length > 0) write.sources = sources
   }
   if(proxyTouched && proxy.trim() !== (view?.proxy ?? '')) write.proxy = proxy.trim()
   if(clearLimit) write.clear_limit = true
   else if(limitValid && limitDraft !== null && limitDraft !== (view?.limit ?? null)) write.limit = limitDraft
   const saved = await api.saveSettings({ recon_write: write })
   settings.setData(saved)
   setHunterKey(''); setClearHunter(false); setTavilyKey(''); setClearTavily(false)
   setSourceKeys({}); setSourceClears({})
   setProxyTouched(false); setProxy(saved.recon?.proxy ?? '')
   setLimit(saved.recon?.limit != null ? String(saved.recon.limit) : ''); setClearLimit(false)
   setNotice(settingsApplyNotice(saved))
  }catch(e){setError(e instanceof Error?e.message:String(e))}finally{setBusy(false)}
 }

 const keyField = (id: string, label: string, value: string, onValue: (v: string) => void, clear: boolean, onClear: (next: boolean) => void, hasStored: boolean | undefined, savedLabel: string) => (
  <div className="block space-y-1.5">
   <label htmlFor={id} className="block text-[12px] font-medium leading-4 text-ink-2">{label}</label>
   <div className="flex flex-wrap gap-1.5">
    <div className="flex min-w-0 flex-1 gap-1.5">
     <Input
      id={id}
      aria-label={label}
      type={revealKeys ? 'text' : 'password'}
      autoComplete="new-password"
      spellCheck={false}
      autoCapitalize="none"
      value={value}
      onChange={(e) => { onValue(e.target.value); if (e.target.value) onClear(false) }}
      placeholder={hasStored ? '留空保留已保存的 key' : `填写 ${savedLabel}`}
      className="min-w-0 flex-1"
     />
     <Button
      type="button"
      size="icon-sm"
      variant="ghost"
      aria-pressed={revealKeys}
      aria-label={revealKeys ? '隐藏新输入的密钥' : '显示新输入的密钥'}
      title={revealKeys ? '隐藏新输入的密钥' : '显示新输入的密钥'}
      onClick={() => setRevealKeys((current) => !current)}
     >
      {revealKeys ? <EyeOff className="h-4 w-4" aria-hidden="true" /> : <Eye className="h-4 w-4" aria-hidden="true" />}
     </Button>
    </div>
    <Button
     type="button"
     size="sm"
     variant={clear ? 'destructive' : 'outline'}
     disabled={!hasStored}
     aria-pressed={clear}
     onClick={() => { onClear(!clear); onValue('') }}
    >
     <KeyRound className="h-3.5 w-3.5" aria-hidden="true" /> {clear ? '取消清除' : '清除'}
    </Button>
   </div>
  </div>
 )

 return (
  <Panel
   title="测绘源"
   extra={<Badge variant="outline" size="sm">recon</Badge>}
   bodyClassName="space-y-3"
  >
   <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
    {/* Unconfigured, the engine's status sentence starts with「未配置：」and
        says what to do — a bare badge would repeat the word. With sources,
        the badge carries the count and the sentence the list. */}
    {configuredCount > 0 && (
     <Badge size="sm" variant="success">已配置 {configuredCount} 个来源</Badge>
    )}
    {view?.source && <span className="text-caption text-ink-3">{view.source}</span>}
   </div>
   <p className="text-caption text-ink-3">
    passive 测绘在模型回合的 bash 里可用，命令菜单不出现；配置在 scan 启动时读取，保存后需重启本机宿主。
   </p>
   {data?.recon_error && <Callout tone="destructive">已存的 recon 段引擎不接受：<span className="zrcin-break">{data.recon_error}</span></Callout>}
   <div className="space-y-3">
    {keyField(`${uid}-hunter`, 'Hunter API Key', hunterKey, setHunterKey, clearHunter, setClearHunter, view?.hunter_key_set, 'Hunter key（64 位十六进制）')}
    {keyField(`${uid}-tavily`, 'Tavily Key', tavilyKey, setTavilyKey, clearTavily, setClearTavily, view?.tavily_key_set, 'Tavily key')}
    {(view?.sources?.length ?? 0) > 0 && (
     <div className="grid gap-x-4 gap-y-2 sm:grid-cols-2">
      {(view?.sources ?? []).map(source => {
       const clearing = !!sourceClears[source.name]
       return (
        <div key={source.name} className="flex items-center gap-1.5">
         <label htmlFor={`${uid}-src-${source.name}`} className="w-24 shrink-0 truncate font-mono text-[11px] leading-4 text-ink-2">{source.name}</label>
         <Input
          id={`${uid}-src-${source.name}`}
          aria-label={`${source.name} key`}
          type={revealKeys ? 'text' : 'password'}
          autoComplete="new-password"
          spellCheck={false}
          autoCapitalize="none"
          value={clearing ? '' : (sourceKeys[source.name] ?? '')}
          onChange={(e) => { setSourceKeys(c => ({ ...c, [source.name]: e.target.value })); if (e.target.value) setSourceClears(c => ({ ...c, [source.name]: false })) }}
          placeholder={source.key_set ? '留空保留已保存的 key' : `填写 ${source.name} key`}
          className="h-8 min-w-0 flex-1 font-mono text-caption"
         />
         <Button
          type="button"
          size="icon-sm"
          variant={clearing ? 'destructive' : 'ghost'}
          disabled={!source.key_set && !clearing}
          aria-pressed={clearing}
          aria-label={clearing ? `取消清除 ${source.name} key` : `清除 ${source.name} key`}
          title={clearing ? `取消清除 ${source.name} key` : `清除 ${source.name} key`}
          onClick={() => { setSourceClears(c => ({ ...c, [source.name]: !clearing })); setSourceKeys(c => ({ ...c, [source.name]: '' })) }}
         >
          <KeyRound className="h-3.5 w-3.5" aria-hidden="true" />
         </Button>
        </div>
       )
      })}
     </div>
    )}
    <div className="block space-y-1.5">
     <label htmlFor={`${uid}-proxy`} className="block text-[12px] font-medium leading-4 text-ink-2">测绘出网代理（可选）</label>
     <Input
      id={`${uid}-proxy`}
      aria-label="测绘出网代理"
      autoComplete="off"
      spellCheck={false}
      value={proxy}
      onChange={(e) => { setProxy(e.target.value); setProxyTouched(true) }}
      placeholder="socks5://host:port；留空保持不变，清空 = 直连"
      className="font-mono text-caption"
     />
     <span className="block text-[11px] leading-4 text-ink-3">已存凭据按 *** 显示；保存回 *** 沿用已存凭据。</span>
    </div>
    <div className="block space-y-1.5">
     <label htmlFor={`${uid}-limit`} className="block text-[12px] font-medium leading-4 text-ink-2">单次查询限额（可选）</label>
     <div className="flex flex-wrap gap-1.5">
      <Input
       id={`${uid}-limit`}
       aria-label="单次查询限额"
       type="number"
       min={0}
       value={clearLimit ? '' : limit}
       onChange={(e) => { setLimit(e.target.value); setClearLimit(false) }}
       placeholder="0 = 不限量"
       className={`w-32 ${limitValid ? '' : 'border-destructive'}`}
      />
      {view?.limit != null && (
       <Button
        type="button"
        size="sm"
        variant={clearLimit ? 'destructive' : 'outline'}
        aria-pressed={clearLimit}
        onClick={() => { setClearLimit((current)=>!current); setLimit('') }}
       >
        {clearLimit ? '取消清除' : '清除限额'}
       </Button>
      )}
     </div>
     {!limitValid && <span className="block text-[11px] leading-4 text-destructive">限额是非负整数。</span>}
    </div>
   </div>
   <div aria-live="polite" className="space-y-2">
    {notice && <Callout tone={notice.tone}>{notice.text}</Callout>}
    {error && <Callout tone="destructive">{error}</Callout>}
    {settings.error && <Callout tone="warning">读取设置失败：{settings.error}</Callout>}
   </div>
   <div className="zrcin-settings-actions flex flex-wrap items-center gap-2">
    <Button onClick={() => void save()} disabled={busy || !data || !dirty || !limitValid}>
     {busy && <Spinner size="sm" />} 保存测绘源
    </Button>
    <Button type="button" variant="outline" onClick={() => settings.reload()} disabled={busy || settings.refreshing}>
     刷新配置
    </Button>
   </div>
  </Panel>
 )
}
