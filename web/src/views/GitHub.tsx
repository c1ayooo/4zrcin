import { useEffect, useState } from 'react'
import {
  Cable,
  Check,
  Copy,
  Flag,
  Github,
  KeyRound,
  Pencil,
  Play,
  Plus,
  RefreshCw,
  Regex,
  RotateCcw,
  ScanSearch,
  ShieldCheck,
  Square,
  Trash2,
} from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  EmptyState,
  Field,
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SkeletonList,
  StatusIndicator,
  Switch,
  Textarea,
  useConfirm,
} from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { TabBar, type TabItem } from '@/components/TabBar'
import { DataError } from '@/components/DataError'
import { SearchField } from '@/components/SearchField'
import { api } from '@/lib/api'
import { fmtTime, severityLabel, severityVariant } from '@/lib/format'
import { useDebounced, useLoad, usePoll } from '@/lib/hooks'
import { useCopyFeedback } from '@/lib/use-copy-feedback'
import type {
  GithubAuditResult,
  GithubConnectionCandidate,
  GithubFinding,
  GithubFindingStatus,
  GithubQuery,
  GithubQueryInput,
  GithubRule,
  GithubRuleHit,
  GithubRuleInput,
  GithubTokenItem,
  ProjectInfo,
} from '@/lib/types'

const KIND_OPTIONS: { value: string; label: string }[] = [
  { value: 'code', label: '代码' },
  { value: 'repositories', label: '仓库' },
  { value: 'commits', label: '提交' },
  { value: 'issues', label: '议题' },
  { value: 'users', label: '用户' },
]

const STATUS_VARIANT: Record<GithubFindingStatus, 'info' | 'success' | 'muted'> = {
  new: 'info',
  accepted: 'success',
  false_positive: 'muted',
}

const TOKEN_STATE: Record<string, { label: string; variant: 'success' | 'danger' | 'warning' }> = {
  active: { label: '正常', variant: 'success' },
  invalid: { label: '失效', variant: 'danger' },
  cooling: { label: '冷却中', variant: 'warning' },
}

const AUDIT_LEVEL: Record<GithubAuditResult['level'], { label: string; variant: 'success' | 'warning' | 'danger' | 'muted' }> = {
  safe: { label: '安全', variant: 'success' },
  suspicious: { label: '可疑', variant: 'warning' },
  dangerous: { label: '危险', variant: 'danger' },
  pending: { label: '待定', variant: 'muted' },
}

// One page, three views: 情报 opens first because that is why the operator
// comes here; configuration and rules stay one click away instead of pushing
// the lead list below a long scroll. The ids are URL state (`?tab=`).
export type GithubTab = 'intel' | 'rules' | 'settings'

export const GITHUB_TABS: readonly TabItem<GithubTab>[] = [
  { id: 'intel', label: '情报' },
  { id: 'rules', label: '规则' },
  { id: 'settings', label: '设置' },
]

const QUERY_GRID =
  'grid grid-cols-[minmax(120px,1fr)_minmax(180px,1.6fr)_72px_44px_96px_104px_minmax(120px,1fr)_52px_108px] items-center gap-3'
const FINDING_GRID =
  'grid grid-cols-[64px_88px_minmax(120px,1fr)_minmax(160px,1.4fr)_minmax(160px,1.6fr)_100px_80px_176px] items-center gap-3'
const RULE_GRID =
  'grid grid-cols-[44px_minmax(170px,1.1fr)_72px_76px_minmax(200px,2fr)_96px] items-center gap-3'

const RULE_CATEGORIES: { value: string; label: string }[] = [
  { value: 'credential', label: '凭据' },
  { value: 'asset', label: '资产' },
  { value: 'keyword', label: '关键词' },
]

const RULE_SEVERITIES: { value: string; label: string }[] = [
  { value: 'critical', label: '严重' },
  { value: 'high', label: '高' },
  { value: 'medium', label: '中' },
  { value: 'low', label: '低' },
]

interface QueryDraft extends GithubQueryInput {
  id?: string
}

interface RuleDraft extends GithubRuleInput {
  editing: boolean
  builtin: boolean
}

interface Note {
  tone: 'success' | 'destructive'
  text: string
}

interface RegisterTarget {
  finding: GithubFinding
  candidates: GithubConnectionCandidate[]
}

function kindLabel(kind: string): string {
  return KIND_OPTIONS.find((o) => o.value === kind)?.label ?? kind
}

function baselineText(baseline: GithubQuery['baseline']): string {
  if (!baseline) return '否'
  if (typeof baseline === 'string') return `是 · ${fmtTime(baseline)}`
  return '是'
}

function candidateLabel(candidate: GithubConnectionCandidate): string {
  const user = candidate.username ? `${candidate.username}@` : ''
  const database = candidate.database ? `/${candidate.database}` : ''
  return `${candidate.kind} ${user}${candidate.host}:${candidate.port}${database}`
}

export function GitHub({ tab, onTab }: { tab: GithubTab; onTab: (tab: GithubTab) => void }) {
  // 运行状态和统计要跟着后台巡检走：轮询 meta，其余三块在动作后显式刷新。
  const meta = usePoll(api.githubMeta, 5000)
  const queries = useLoad(api.githubQueries, [])
  const tokens = useLoad(api.githubTokens, [])
  const rules = useLoad(api.githubRules, [])
  const confirm = useConfirm()
  const { feedback: copyFeedback, copy } = useCopyFeedback()

  const [category, setCategory] = useState('all')
  const [state, setState] = useState('all')
  const [queryID, setQueryID] = useState('all')
  const [text, setText] = useState('')
  const q = useDebounced(text, 300)
  const [limit, setLimit] = useState(100)
  const findings = useLoad(
    () =>
      api.githubFindings({
        category: category === 'all' ? undefined : category,
        state: state === 'all' ? undefined : state,
        query: queryID === 'all' ? undefined : queryID,
        q: q.trim() || undefined,
        limit,
      }),
    [category, state, queryID, q, limit],
  )

  const [settings, setSettings] = useState<{ enabled: boolean; interval_minutes: number } | null>(null)
  useEffect(() => {
    if (meta.data && settings === null) {
      setSettings({ enabled: meta.data.enabled, interval_minutes: meta.data.interval_minutes })
    }
  }, [meta.data, settings])

  const [draft, setDraft] = useState<QueryDraft | null>(null)
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState<Note | null>(null)
  const [audit, setAudit] = useState<{ finding: GithubFinding; result: GithubAuditResult } | null>(null)
  const [auditing, setAuditing] = useState('')
  const [tokenLabel, setTokenLabel] = useState('')
  const [tokenValue, setTokenValue] = useState('')
  const [registerTarget, setRegisterTarget] = useState<RegisterTarget | null>(null)
  const [projects, setProjects] = useState<ProjectInfo[]>([])
  const [projectID, setProjectID] = useState('')
  const [candidateIndex, setCandidateIndex] = useState(0)
  const [registering, setRegistering] = useState(false)
  const [ruleText, setRuleText] = useState('')
  const [ruleDraft, setRuleDraft] = useState<RuleDraft | null>(null)
  const [ruleBusy, setRuleBusy] = useState(false)

  const stats = meta.data?.stats
  const categories = meta.data?.categories ?? []
  const states = meta.data?.states ?? []
  const queryList = queries.data ?? []
  const tokenItems = tokens.data?.items ?? []
  const ruleList = rules.data?.rules ?? []
  const visibleRules = ruleText.trim()
    ? ruleList.filter((rule) => {
        const needle = ruleText.trim().toLowerCase()
        return rule.id.includes(needle)
          || rule.name.toLowerCase().includes(needle)
          || rule.pattern.toLowerCase().includes(needle)
      })
    : ruleList
  const enabledRuleCount = ruleList.filter((rule) => rule.enabled).length
  // 过滤条件命中过任何一处时，「没有线索」要能区分「本来就没有」与「筛没了」。
  const filtering = category !== 'all' || state !== 'all' || queryID !== 'all' || q.trim() !== ''

  function refreshAll() {
    meta.reload()
    queries.reload()
    tokens.reload()
    findings.reload()
  }

  function fail(err: unknown, prefix: string) {
    setNote({ tone: 'destructive', text: `${prefix}：${err instanceof Error ? err.message : String(err)}` })
  }

  async function runNow() {
    setBusy(true); setNote(null)
    try {
      await api.githubRun()
      meta.reload()
      setNote({ tone: 'success', text: '已开始运行查询' })
    } catch (err) {
      fail(err, '启动失败')
    } finally {
      setBusy(false)
    }
  }

  async function cancelRun() {
    setBusy(true); setNote(null)
    try {
      await api.githubCancel()
      meta.reload()
      setNote({ tone: 'success', text: '已请求取消' })
    } catch (err) {
      fail(err, '取消失败')
    } finally {
      setBusy(false)
    }
  }

  function openCreate() {
    setDraft({ name: '', syntax: '', kind: 'code', limit: 100, notify: false })
    setNote(null)
  }

  function openEdit(query: GithubQuery) {
    setDraft({
      id: query.id,
      name: query.name,
      syntax: query.syntax,
      kind: query.kind,
      limit: query.limit,
      notify: query.notify,
    })
    setNote(null)
  }

  async function saveDraft() {
    if (!draft) return
    if (!draft.name.trim() || !draft.syntax.trim()) {
      setNote({ tone: 'destructive', text: '名称与检索语法不能为空' })
      return
    }
    setBusy(true); setNote(null)
    try {
      const body: GithubQueryInput = {
        name: draft.name.trim(),
        syntax: draft.syntax.trim(),
        kind: draft.kind,
        limit: draft.limit,
        notify: draft.notify,
      }
      if (draft.id) await api.githubUpdateQuery(draft.id, body)
      else await api.githubCreateQuery(body)
      setDraft(null)
      queries.reload()
      meta.reload()
      setNote({ tone: 'success', text: '查询已保存' })
    } catch (err) {
      fail(err, '保存失败')
    } finally {
      setBusy(false)
    }
  }

  /** 行内开关只改 notify，其余字段原样回传：PUT 是整条查询的替换。 */
  async function toggleNotify(query: GithubQuery, notify: boolean) {
    setBusy(true); setNote(null)
    try {
      await api.githubUpdateQuery(query.id, {
        name: query.name,
        syntax: query.syntax,
        kind: query.kind,
        limit: query.limit,
        notify,
      })
      queries.reload()
    } catch (err) {
      fail(err, '更新通知开关失败')
    } finally {
      setBusy(false)
    }
  }

  async function removeQuery(query: GithubQuery) {    const ok = await confirm({
      title: `删除查询「${query.name}」？`,
      description: '该查询的线索与已见集合保留；之后不再执行这条检索。',
      confirmLabel: '删除',
      destructive: true,
    })
    if (!ok) return
    setBusy(true); setNote(null)
    try {
      await api.githubDeleteQuery(query.id)
      queries.reload()
      meta.reload()
      findings.reload()
      setNote({ tone: 'success', text: '查询已删除' })
    } catch (err) {
      fail(err, '删除失败')
    } finally {
      setBusy(false)
    }
  }

  async function setFindingStatus(finding: GithubFinding, status: GithubFindingStatus) {
    setBusy(true); setNote(null)
    try {
      await api.githubSetFindingStatus(finding.id, status)
      findings.reload()
      meta.reload()
    } catch (err) {
      fail(err, '更新状态失败')
    } finally {
      setBusy(false)
    }
  }

  async function auditFinding(finding: GithubFinding) {
    setAuditing(finding.id); setNote(null)
    try {
      const result = await api.githubAuditFinding(finding.id)
      setAudit({ finding, result })
    } catch (err) {
      fail(err, '审计失败')
    } finally {
      setAuditing('')
    }
  }

  async function openRegister(finding: GithubFinding) {
    setNote(null)
    setRegisterTarget(null)
    setRegistering(true)
    try {
      const page = await api.githubConnectionCandidates(finding.id)
      if (page.candidates.length === 0) {
        setNote({ tone: 'destructive', text: '这条线索没有可登记的连接串；SRV、AMQP 或被截断的 DSN 请手工登记。' })
        return
      }
      const list = await api.projects()
      setProjects(list)
      setProjectID(list[0]?.id ?? '')
      setCandidateIndex(0)
      setRegisterTarget({ finding, candidates: page.candidates })
    } catch (err) {
      fail(err, '解析连接候选失败')
    } finally {
      setRegistering(false)
    }
  }

  async function registerConnection() {
    if (!registerTarget || !projectID) return
    const candidate = registerTarget.candidates[candidateIndex]
    if (!candidate) return
    const project = projects.find((item) => item.id === projectID)
    const projectName = project?.name ?? projectID
    const ok = await confirm({
      title: `把这条线索登记到项目「${projectName}」？`,
      description: '第三方线索会作为操作员登记的连接进入该项目台账，凭据用实例密钥封存。确认前请核对目标主机与数据库。',
      confirmLabel: '登记连接',
    })
    if (!ok) return
    setBusy(true); setRegistering(true); setNote(null)
    try {
      const result = await api.githubRegisterConnection(projectID, candidate)
      setRegisterTarget(null)
      setNote({ tone: 'success', text: `已登记到项目「${projectName}」，连接 ${result.connection.id}` })
    } catch (err) {
      fail(err, '登记连接失败')
    } finally {
      setBusy(false); setRegistering(false)
    }
  }

  async function copySecret(finding: GithubFinding) {
    if (!finding.secret) {
      setNote({ tone: 'destructive', text: '这条线索没有可复制的原值' })
      return
    }
    const ok = await copy(finding.secret, finding.id)
    if (!ok) setNote({ tone: 'destructive', text: '复制失败：浏览器拒绝了剪贴板访问，请在详情里手动选中原值。' })
  }

  async function saveSettings() {
    if (!settings) return
    setBusy(true); setNote(null)
    try {
      await api.githubSaveSettings({ enabled: settings.enabled, interval_minutes: settings.interval_minutes })
      meta.reload()
      setNote({ tone: 'success', text: '设置已保存' })
    } catch (err) {
      fail(err, '保存设置失败')
    } finally {
      setBusy(false)
    }
  }

  async function resetBaseline() {
    const ok = await confirm({
      title: '重建基线？',
      description: '只把当前命中标记为基线，不删除已见集合；之后的告警从这次运行开始算。',
      confirmLabel: '重建',
      destructive: true,
    })
    if (!ok) return
    setBusy(true); setNote(null)
    try {
      await api.githubResetBaseline()
      meta.reload()
      queries.reload()
      setNote({ tone: 'success', text: '已重建基线' })
    } catch (err) {
      fail(err, '重建基线失败')
    } finally {
      setBusy(false)
    }
  }

  async function addToken() {
    if (!tokenLabel.trim() || !tokenValue.trim()) {
      setNote({ tone: 'destructive', text: '令牌的标签与值都不能为空' })
      return
    }
    setBusy(true); setNote(null)
    try {
      await api.githubSaveTokens({ add: [{ label: tokenLabel.trim(), token: tokenValue.trim() }] })
      setTokenLabel('')
      setTokenValue('')
      tokens.reload()
      meta.reload()
      setNote({ tone: 'success', text: '令牌已添加' })
    } catch (err) {
      fail(err, '添加令牌失败')
    } finally {
      setBusy(false)
    }
  }

  async function removeToken(item: GithubTokenItem) {
    const ok = await confirm({
      title: `删除令牌「${item.label}」？`,
      description: '使用该令牌的查询会停下，直到池里还有可用令牌。',
      confirmLabel: '删除',
      destructive: true,
    })
    if (!ok) return
    setBusy(true); setNote(null)
    try {
      await api.githubSaveTokens({ remove: [item.label] })
      tokens.reload()
      meta.reload()
      setNote({ tone: 'success', text: '令牌已删除' })
    } catch (err) {
      fail(err, '删除令牌失败')
    } finally {
      setBusy(false)
    }
  }

  function openRuleCreate() {
    setRuleDraft({
      id: '', name: '', category: 'credential', severity: 'high',
      pattern: '', entropy: 0, enabled: true, editing: false, builtin: false,
    })
    setNote(null)
  }

  function openRuleEdit(rule: GithubRule) {
    setRuleDraft({
      id: rule.id, name: rule.name, category: rule.category, severity: rule.severity,
      pattern: rule.pattern, entropy: rule.entropy, enabled: rule.enabled,
      editing: true, builtin: rule.builtin,
    })
    setNote(null)
  }

  async function saveRule() {
    if (!ruleDraft) return
    if (!ruleDraft.id.trim() || !ruleDraft.name.trim() || !ruleDraft.pattern.trim()) {
      setNote({ tone: 'destructive', text: '规则 ID、名称与正则都不能为空' })
      return
    }
    setRuleBusy(true); setNote(null)
    try {
      const body: GithubRuleInput = {
        id: ruleDraft.id.trim(),
        name: ruleDraft.name.trim(),
        category: ruleDraft.category,
        severity: ruleDraft.severity,
        pattern: ruleDraft.pattern,
        entropy: ruleDraft.entropy,
        enabled: ruleDraft.enabled,
      }
      if (ruleDraft.editing) await api.githubUpdateRule(ruleDraft.id, body)
      else await api.githubCreateRule(body)
      setRuleDraft(null)
      rules.reload()
      meta.reload()
      setNote({ tone: 'success', text: ruleDraft.editing ? '规则已保存' : '规则已创建' })
    } catch (err) {
      fail(err, '保存规则失败')
    } finally {
      setRuleBusy(false)
    }
  }

  async function toggleRule(rule: GithubRule, enabled: boolean) {
    setRuleBusy(true); setNote(null)
    try {
      await api.githubSetRuleEnabled(rule.id, enabled)
      rules.reload()
    } catch (err) {
      fail(err, enabled ? '启用规则失败' : '停用规则失败')
    } finally {
      setRuleBusy(false)
    }
  }

  async function removeRule(rule: GithubRule) {
    const ok = await confirm({
      title: `删除规则「${rule.name}」？`,
      description: rule.builtin
        ? '这是内置规则；删除后可用「恢复内置」找回，或用「同步内置」补回缺失的条目。'
        : '删除后该规则不再参与检测，已记录的线索保留。',
      confirmLabel: '删除',
      destructive: true,
    })
    if (!ok) return
    setRuleBusy(true); setNote(null)
    try {
      await api.githubDeleteRule(rule.id)
      rules.reload()
      setNote({ tone: 'success', text: '规则已删除' })
    } catch (err) {
      fail(err, '删除规则失败')
    } finally {
      setRuleBusy(false)
    }
  }

  async function restoreRules() {
    const ok = await confirm({
      title: '恢复内置规则？',
      description: '整份规则表会被内置规则覆盖，现有的新增、修改与停用全部丢弃。',
      confirmLabel: '恢复',
      destructive: true,
    })
    if (!ok) return
    setRuleBusy(true); setNote(null)
    try {
      await api.githubRestoreRules()
      rules.reload()
      meta.reload()
      setNote({ tone: 'success', text: '已恢复内置规则' })
    } catch (err) {
      fail(err, '恢复内置规则失败')
    } finally {
      setRuleBusy(false)
    }
  }

  async function syncRules() {
    setRuleBusy(true); setNote(null)
    try {
      const result = await api.githubSyncRules()
      rules.reload()
      setNote({ tone: 'success', text: `已同步内置规则，新增 ${result.added} 条` })
    } catch (err) {
      fail(err, '同步内置规则失败')
    } finally {
      setRuleBusy(false)
    }
  }

  const rows = findings.data?.findings ?? []
  const total = findings.data?.total ?? 0

  return (
    <Page
      title="GitHub 情报"
      status={meta.data?.running ? <StatusIndicator status="running" label="运行中" compact /> : undefined}
      meta={stats ? (
        <span className="font-mono text-meta text-ink-3">
          新发现 {stats.new} · 已确认 {stats.accepted} · 误报 {stats.false_positive} · 查询 {stats.queries}
        </span>
      ) : null}
      actions={
        <>
          <Button size="sm" disabled={busy || !meta.data || meta.data.running} onClick={runNow}>
            <Play aria-hidden="true" className="size-4" /> 立即运行
          </Button>
          {meta.data?.running && (
            <Button size="sm" variant="outline" disabled={busy} onClick={cancelRun}>
              <Square aria-hidden="true" className="size-4" /> 取消
            </Button>
          )}
          <Button size="sm" variant="outline" disabled={busy || findings.refreshing} onClick={refreshAll}>
            <RefreshCw aria-hidden="true" className="size-4" /> 刷新
          </Button>
        </>
      }
      tabs={<TabBar tabs={GITHUB_TABS} tab={tab} onTab={onTab} ariaLabel="GitHub 情报" panelId="github-panel" />}
      className="flex flex-col gap-4"
    >
      {meta.error && (
        <DataError title="GitHub 情报读取失败" error={meta.error} onRetry={meta.reload} busy={meta.loading} />
      )}
      {note && (
        <Callout tone={note.tone} className="mb-1">
          {note.text}
        </Callout>
      )}
      {meta.data?.last_error && (
        <Callout tone="warning">
          上次运行出错：{meta.data.last_error}
        </Callout>
      )}

      <div
        id="github-panel"
        role="tabpanel"
        aria-labelledby={`github-panel-tab-${tab}`}
        className="flex min-w-0 flex-col gap-4"
      >
        {tab === 'settings' && (
          <>
            {/* A. 查询 */}
            <Panel
              title="查询"
        extra={(
          <span className="flex items-center gap-2">
            <span className="text-caption text-ink-3">{queryList.length} 条</span>
            <Button size="xs" variant="outline" disabled={busy} onClick={openCreate}>
              <Plus aria-hidden="true" className="size-3.5" /> 新建查询
            </Button>
          </span>
        )}
        bodyClassName="p-0"
      >
        {queries.error ? (
          <div className="p-4">
            <DataError title="查询读取失败" error={queries.error} onRetry={queries.reload} busy={queries.loading} />
          </div>
        ) : queries.loading && !queries.data ? (
          <div className="p-4" aria-busy="true"><SkeletonList count={4} /></div>
        ) : queryList.length === 0 ? (
          <EmptyState
            icon={Github}
            title="还没有查询"
            description="新建一条检索语法，运行后命中会进入线索。"
            action={<Button size="sm" variant="outline" disabled={busy} onClick={openCreate}>新建查询</Button>}
          />
        ) : (
          <div className="zrcin-scroll overflow-x-auto">
            <div className="min-w-[900px]">
              <div className={`${QUERY_GRID} border-b border-hairline px-4 py-2 text-meta text-ink-3`}>
                <span>名称</span>
                <span>检索语法</span>
                <span>类型</span>
                <span className="text-right">上限</span>
                <span>基线</span>
                <span>上次运行</span>
                <span>状态 / 错误</span>
                <span>通知</span>
                <span className="text-right">操作</span>
              </div>
              {queryList.map((query) => (
                <div key={query.id} className={`${QUERY_GRID} zrcin-hover-row border-b border-hairline px-4 py-2 last:border-b-0`}>
                  <span className="truncate text-ui text-ink" title={query.name}>{query.name}</span>
                  <span className="truncate font-mono text-meta text-ink-2" title={query.syntax}>{query.syntax}</span>
                  <span className="truncate text-caption text-ink-2">{kindLabel(query.kind)}</span>
                  <span className="zrcin-nums text-right font-mono text-meta text-ink-2">{query.limit}</span>
                  <span className="truncate text-caption text-ink-2" title={baselineText(query.baseline)}>{baselineText(query.baseline)}</span>
                  <span className="zrcin-nums truncate font-mono text-meta text-ink-3">{query.last_run ? fmtTime(query.last_run) : '—'}</span>
                  <span className="min-w-0 truncate text-caption" title={query.last_error || undefined}>
                    {query.last_error
                      ? <span className="text-destructive">{query.last_error}</span>
                      : <Badge size="sm" variant="success">正常</Badge>}
                  </span>
                  <span>
                    <Switch
                      checked={query.notify}
                      disabled={busy}
                      aria-label={`查询 ${query.name} 的通知`}
                      onCheckedChange={(v) => toggleNotify(query, v)}
                    />
                  </span>
                  <span className="flex items-center justify-end gap-1">
                    <Button size="xs" variant="ghost" disabled={busy} onClick={() => openEdit(query)} aria-label={`编辑查询 ${query.name}`}>
                      <Pencil aria-hidden="true" className="size-3.5" /> 编辑
                    </Button>
                    <Button size="xs" variant="ghost" className="text-ink-2 hover:text-destructive" disabled={busy} onClick={() => removeQuery(query)} aria-label={`删除查询 ${query.name}`}>
                      <Trash2 aria-hidden="true" className="size-3.5" />
                    </Button>
                  </span>
                </div>
              ))}
            </div>
          </div>
        )}
            </Panel>
          </>
        )}
        {tab === 'intel' && (
          <>
            {/* B. 线索 */}
            <Panel
              title="线索"
        extra={(
          <span className="text-caption text-ink-3">
            已显示 {rows.length} / {total}
          </span>
        )}
        bodyClassName="p-0"
      >
        <div className="flex flex-wrap items-center gap-2 border-b border-hairline px-4 py-3">
          <Select value={category} onValueChange={(v) => { setCategory(v); setLimit(100) }}>
            <SelectTrigger className="h-8 w-36" aria-label="按类别筛选">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">全部类别</SelectItem>
              {categories.map((item) => <SelectItem key={item.id} value={item.id}>{item.label}</SelectItem>)}
            </SelectContent>
          </Select>
          <Select value={state} onValueChange={(v) => { setState(v); setLimit(100) }}>
            <SelectTrigger className="h-8 w-32" aria-label="按状态筛选">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">全部状态</SelectItem>
              {states.map((item) => <SelectItem key={item.id} value={item.id}>{item.label}</SelectItem>)}
            </SelectContent>
          </Select>
          <Select value={queryID} onValueChange={(v) => { setQueryID(v); setLimit(100) }}>
            <SelectTrigger className="h-8 w-44" aria-label="按查询筛选">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">全部查询</SelectItem>
              {queryList.map((item) => <SelectItem key={item.id} value={item.id}>{item.name}</SelectItem>)}
            </SelectContent>
          </Select>
          <SearchField
            className="min-w-[180px] flex-1"
            search
            value={text}
            onChange={(v) => { setText(v); setLimit(100) }}
            placeholder="搜索仓库、路径、规则或片段"
            ariaLabel="搜索线索"
          />
          {filtering && (
            <Button size="xs" variant="ghost" onClick={() => { setCategory('all'); setState('all'); setQueryID('all'); setText(''); setLimit(100) }}>
              清空筛选
            </Button>
          )}
        </div>

        {findings.error ? (
          <div className="p-4">
            <DataError title="线索读取失败" error={findings.error} onRetry={findings.reload} busy={findings.loading} />
          </div>
        ) : findings.loading && !findings.data ? (
          <div className="p-4" aria-busy="true"><SkeletonList count={5} /></div>
        ) : rows.length === 0 ? (
          <EmptyState
            icon={filtering ? ScanSearch : Github}
            title={filtering ? '没有匹配的线索' : '还没有线索'}
            description={filtering ? undefined : '运行查询后，命中会出现在这里。'}
            action={filtering
              ? <Button size="sm" variant="outline" onClick={() => { setCategory('all'); setState('all'); setQueryID('all'); setText(''); setLimit(100) }}>清空筛选</Button>
              : undefined}
          />
        ) : (
          <div className="zrcin-scroll overflow-x-auto">
            <div className="min-w-[1120px]">
              <div className={`${FINDING_GRID} border-b border-hairline px-4 py-2 text-meta text-ink-3`}>
                <span>级别</span>
                <span>类别</span>
                <span>规则</span>
                <span>仓库 / 路径</span>
                <span>命中片段</span>
                <span>发现时间</span>
                <span>状态</span>
                <span className="text-right">操作</span>
              </div>
              {rows.map((finding) => {
                const stateLabel = states.find((s) => s.id === finding.status)?.label ?? finding.status
                const categoryLabel = categories.find((c) => c.id === finding.category)?.label ?? finding.category
                const pathText = finding.line ? `${finding.path}:${finding.line}` : finding.path
                return (
                  <div key={finding.id} className={`${FINDING_GRID} zrcin-hover-row border-b border-hairline px-4 py-2 last:border-b-0`}>
                    <span>
                      <Badge size="sm" variant={severityVariant(finding.severity)}>{severityLabel(finding.severity) || '—'}</Badge>
                    </span>
                    <span className="truncate text-caption text-ink-2" title={categoryLabel}>{categoryLabel}</span>
                    <span className="min-w-0">
                      <span className="block truncate text-caption text-ink" title={finding.rule_name}>{finding.rule_name}</span>
                      <span className="block truncate font-mono text-meta text-ink-3" title={finding.rule_id}>{finding.rule_id}</span>
                    </span>
                    <span className="min-w-0">
                      <span className="block truncate font-mono text-meta text-ink" title={finding.repo}>{finding.repo}</span>
                      <span className="block truncate font-mono text-meta text-ink-3" title={pathText}>{pathText}</span>
                    </span>
                    <span className="truncate font-mono text-meta text-ink-2" title={finding.context ?? ''}>{finding.context ?? '—'}</span>
                    <span className="zrcin-nums truncate font-mono text-meta text-ink-3">{fmtTime(finding.first_seen)}</span>
                    <span>
                      <Badge size="sm" variant={STATUS_VARIANT[finding.status] ?? 'muted'}>{stateLabel}</Badge>
                    </span>
                    <span className="flex items-center justify-end gap-0.5">
                      <Button size="icon-xs" variant="ghost" disabled={busy} aria-label={`确认线索 ${finding.id}`} title="确认" onClick={() => setFindingStatus(finding, 'accepted')}>
                        <Check aria-hidden="true" className="size-3.5" />
                      </Button>
                      <Button size="icon-xs" variant="ghost" disabled={busy} aria-label={`标记线索 ${finding.id} 为误报`} title="标记误报" onClick={() => setFindingStatus(finding, 'false_positive')}>
                        <Flag aria-hidden="true" className="size-3.5" />
                      </Button>
                      <Button size="icon-xs" variant="ghost" disabled={busy || registering} aria-label={`审计线索 ${finding.id}`} title="审计" loading={auditing === finding.id} onClick={() => auditFinding(finding)}>
                        <ShieldCheck aria-hidden="true" className="size-3.5" />
                      </Button>
                      <Button size="icon-xs" variant="ghost" disabled={busy || registering} aria-label={`登记线索 ${finding.id} 为连接`} title="登记为连接" loading={registering && registerTarget?.finding.id === finding.id} onClick={() => openRegister(finding)}>
                        <Cable aria-hidden="true" className="size-3.5" />
                      </Button>
                      <Button size="icon-xs" variant="ghost" disabled={busy || registering || !finding.secret} aria-label={`复制线索 ${finding.id} 的原值`} title="复制原值" onClick={() => copySecret(finding)}>
                        <Copy aria-hidden="true" className="size-3.5" />
                      </Button>
                      {copyFeedback?.key === finding.id && (
                        <span role="status" className="sr-only">
                          {copyFeedback.status === 'ok' ? '已复制' : '复制失败'}
                        </span>
                      )}
                    </span>
                  </div>
                )
              })}
            </div>
          </div>
        )}

        {rows.length > 0 && rows.length < total && (
          <div className="flex items-center justify-between gap-2 border-t border-hairline px-4 py-2">
            <span className="zrcin-nums font-mono text-meta text-ink-3">已显示 {rows.length} / {total}</span>
            <Button size="xs" variant="outline" disabled={findings.loading} onClick={() => setLimit(limit + 100)}>
              加载更多
            </Button>
          </div>
        )}
            </Panel>
          </>
        )}
        {tab === 'settings' && (
          <>
            {/* C. 令牌池 */}
            <Panel
              title="令牌池"
        extra={<span className="text-caption text-ink-3">{tokens.data?.count ?? tokenItems.length} 个令牌</span>}
        bodyClassName="p-0"
      >
        <div className="flex flex-wrap items-end gap-2 border-b border-hairline px-4 py-3">
          <Field label="标签" className="w-40">
            <Input value={tokenLabel} onChange={(e) => setTokenLabel(e.target.value)} placeholder="例如：主账号" aria-label="令牌标签" />
          </Field>
          <Field label="令牌" className="min-w-[220px] flex-1">
            <Input
              type="password"
              value={tokenValue}
              onChange={(e) => setTokenValue(e.target.value)}
              placeholder="ghp_…"
              aria-label="令牌值"
              autoComplete="off"
            />
          </Field>
          <Button size="sm" variant="outline" disabled={busy} onClick={addToken}>
            <KeyRound aria-hidden="true" className="size-3.5" /> 添加令牌
          </Button>
        </div>

        {tokens.error ? (
          <div className="p-4">
            <DataError title="令牌读取失败" error={tokens.error} onRetry={tokens.reload} busy={tokens.loading} />
          </div>
        ) : tokens.loading && !tokens.data ? (
          <div className="p-4" aria-busy="true"><SkeletonList count={2} /></div>
        ) : tokenItems.length === 0 ? (
          <EmptyState icon={KeyRound} title="令牌池是空的" description="添加一个 GitHub 令牌后才能运行查询。" />
        ) : (
          <div className="divide-y divide-hairline">
            {tokenItems.map((item) => {
              const tokenState = TOKEN_STATE[item.state] ?? { label: item.state, variant: 'muted' as const }
              return (
                <div key={item.label} className="flex flex-wrap items-center gap-3 px-4 py-2">
                  <span className="min-w-[120px] flex-1 truncate text-ui text-ink" title={item.label}>{item.label}</span>
                  <span className="font-mono text-meta text-ink-2">{item.masked}</span>
                  <Badge size="sm" variant={tokenState.variant}>{tokenState.label}</Badge>
                  <span className="zrcin-nums w-40 text-right font-mono text-meta text-ink-3">
                    {item.last_used ? `上次使用 ${fmtTime(item.last_used)}` : '尚未使用'}
                  </span>
                  <Button size="xs" variant="ghost" className="text-ink-2 hover:text-destructive" disabled={busy} onClick={() => removeToken(item)} aria-label={`删除令牌 ${item.label}`}>
                    <Trash2 aria-hidden="true" className="size-3.5" />
                  </Button>
                </div>
              )
            })}
          </div>
        )}
            </Panel>
          </>
        )}
        {tab === 'rules' && (
          <>
            {/* D. 检测规则 */}
            <Panel
              title="检测规则"
        extra={(
          <span className="flex items-center gap-2">
            <span className="text-caption text-ink-3">{enabledRuleCount} / {ruleList.length} 启用</span>
            <Button size="xs" variant="outline" disabled={ruleBusy} onClick={openRuleCreate}>
              <Plus aria-hidden="true" className="size-3.5" /> 新建规则
            </Button>
            <Button size="xs" variant="ghost" className="text-ink-2" disabled={ruleBusy} onClick={restoreRules}>
              <RotateCcw aria-hidden="true" className="size-3.5" /> 恢复内置
            </Button>
          </span>
        )}
        bodyClassName="p-0"
      >
        {rules.data?.builtin_changed && (
          <div className="border-b border-hairline px-4 py-3">
            <Callout tone="warning" className="flex flex-wrap items-center gap-2">
              <span className="flex-1">二进制的内置规则更新过，当前副本还没有这些新条目。</span>
              <Button size="xs" variant="outline" disabled={ruleBusy} onClick={syncRules}>
                同步内置新增
              </Button>
            </Callout>
          </div>
        )}
        <div className="flex flex-wrap items-center gap-2 border-b border-hairline px-4 py-3">
          <SearchField
            className="min-w-[200px] max-w-sm flex-1"
            search
            value={ruleText}
            onChange={setRuleText}
            placeholder="按 ID、名称或正则搜索"
            ariaLabel="搜索检测规则"
          />
          <span className="text-caption text-ink-3">逐行匹配；同一片段只报一次</span>
        </div>

        {rules.error ? (
          <div className="p-4">
            <DataError title="检测规则读取失败" error={rules.error} onRetry={rules.reload} busy={rules.loading} />
          </div>
        ) : rules.loading && !rules.data ? (
          <div className="p-4" aria-busy="true"><SkeletonList count={5} /></div>
        ) : visibleRules.length === 0 ? (
          <EmptyState
            icon={Regex}
            title={ruleText.trim() ? '没有匹配的规则' : '规则集是空的'}
            description={ruleText.trim() ? undefined : '新建一条正则规则，或恢复内置规则。停用全部规则会让巡检什么都发现不了。'}
            action={ruleText.trim()
              ? <Button size="sm" variant="outline" onClick={() => setRuleText('')}>清空搜索</Button>
              : <Button size="sm" variant="outline" disabled={ruleBusy} onClick={openRuleCreate}>新建规则</Button>}
          />
        ) : (
          <div className="zrcin-scroll overflow-x-auto">
            <div className="min-w-[880px]">
              <div className={`${RULE_GRID} border-b border-hairline px-4 py-2 text-meta text-ink-3`}>
                <span>启用</span>
                <span>名称 / ID</span>
                <span>类别</span>
                <span>级别</span>
                <span>正则</span>
                <span className="text-right">操作</span>
              </div>
              {visibleRules.map((rule) => (
                <div key={rule.id} className={`${RULE_GRID} zrcin-hover-row border-b border-hairline px-4 py-2 last:border-b-0`}>
                  <span>
                    <Switch
                      checked={rule.enabled}
                      disabled={ruleBusy}
                      aria-label={`启用规则 ${rule.name}`}
                      onCheckedChange={(v) => toggleRule(rule, v)}
                    />
                  </span>
                  <span className="min-w-0">
                    <span className="flex min-w-0 items-center gap-1.5">
                      <span className="truncate text-ui text-ink" title={rule.name}>{rule.name}</span>
                      {rule.builtin && <Badge size="sm" variant="muted">内置</Badge>}
                    </span>
                    <span className="block truncate font-mono text-meta text-ink-3" title={rule.id}>{rule.id}</span>
                  </span>
                  <span className="truncate text-caption text-ink-2">
                    {RULE_CATEGORIES.find((item) => item.value === rule.category)?.label ?? rule.category}
                  </span>
                  <span>
                    <Badge size="sm" variant={severityVariant(rule.severity)}>{severityLabel(rule.severity) || rule.severity}</Badge>
                  </span>
                  <span className="truncate font-mono text-meta text-ink-2" title={rule.pattern}>{rule.pattern}</span>
                  <span className="flex items-center justify-end gap-1">
                    <Button size="xs" variant="ghost" disabled={ruleBusy} onClick={() => openRuleEdit(rule)} aria-label={`编辑规则 ${rule.name}`}>
                      <Pencil aria-hidden="true" className="size-3.5" /> 编辑
                    </Button>
                    <Button size="xs" variant="ghost" className="text-ink-2 hover:text-destructive" disabled={ruleBusy} onClick={() => removeRule(rule)} aria-label={`删除规则 ${rule.name}`}>
                      <Trash2 aria-hidden="true" className="size-3.5" />
                    </Button>
                  </span>
                </div>
              ))}
            </div>
          </div>
        )}
            </Panel>
          </>
        )}
        {tab === 'settings' && settings && (
          <Panel title="设置">
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="flex items-center gap-3">
              <Switch
                checked={settings.enabled}
                onCheckedChange={(v) => setSettings({ ...settings, enabled: v })}
                aria-label="启用 GitHub 巡检"
              />
              <span className="text-ui">启用巡检</span>
            </div>
            <Field label="检查间隔（分钟）" hint="5–1440 分钟">
              <Input
                type="number"
                min={5}
                max={1440}
                value={settings.interval_minutes}
                onChange={(e) => setSettings({ ...settings, interval_minutes: Number(e.target.value) })}
              />
            </Field>
            <div className="flex flex-wrap items-center gap-2 sm:col-span-2">
              <Button size="sm" variant="outline" disabled={busy} onClick={saveSettings}>保存</Button>
              <Button size="sm" variant="ghost" className="text-ink-2 hover:text-destructive" disabled={busy} onClick={resetBaseline}>
                重建基线
              </Button>
            </div>
          </div>
          </Panel>
        )}
      </div>

      {draft && (
        <QueryDialog
          draft={draft}
          setDraft={setDraft}
          busy={busy}
          onSave={saveDraft}
          onClose={() => setDraft(null)}
        />
      )}

      {ruleDraft && (
        <RuleDialog
          draft={ruleDraft}
          setDraft={setRuleDraft}
          busy={ruleBusy}
          onSave={saveRule}
          onClose={() => setRuleDraft(null)}
        />
      )}

      {audit && (
        <Dialog open onOpenChange={(open) => { if (!open) setAudit(null) }}>
          <DialogContent className="max-h-[90dvh] max-w-2xl overflow-y-auto">
            <DialogHeader>
              <DialogTitle>审计结论 · {audit.finding.rule_name}</DialogTitle>
            </DialogHeader>
            <div className="flex flex-col gap-3">
              <div className="flex flex-wrap items-center gap-2">
                <Badge variant={AUDIT_LEVEL[audit.result.level].variant}>{AUDIT_LEVEL[audit.result.level].label}</Badge>
                <span className="min-w-0 text-ui text-ink">{audit.result.summary}</span>
              </div>
              <pre className="zrcin-break max-h-[60vh] overflow-auto rounded-lg border border-hairline bg-surface-2/50 p-3 font-mono text-caption leading-5 whitespace-pre-wrap text-ink-2">
                {audit.result.report}
              </pre>
            </div>
            <DialogFooter>
              <Button variant="outline" onClick={() => setAudit(null)}>关闭</Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      )}

      {registerTarget && (
        <ConnectionDialog
          target={registerTarget}
          projects={projects}
          projectID={projectID}
          setProjectID={setProjectID}
          candidateIndex={candidateIndex}
          setCandidateIndex={setCandidateIndex}
          busy={registering}
          onRegister={registerConnection}
          onClose={() => setRegisterTarget(null)}
        />
      )}
    </Page>
  )
}

function QueryDialog({
  draft,
  setDraft,
  busy,
  onSave,
  onClose,
}: {
  draft: QueryDraft
  setDraft: (d: QueryDraft) => void
  busy: boolean
  onSave: () => void
  onClose: () => void
}) {
  const patch = (p: Partial<QueryDraft>) => setDraft({ ...draft, ...p })
  return (
    <Dialog open onOpenChange={(open) => { if (!open) onClose() }}>
      <DialogContent className="max-h-[90dvh] max-w-2xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{draft.id ? `编辑查询 · ${draft.name}` : '新建查询'}</DialogTitle>
        </DialogHeader>

        <div className="grid gap-4">
          <Field label="名称">
            <Input value={draft.name} onChange={(e) => patch({ name: e.target.value })} placeholder="例如：仓库里的密钥文件" />
          </Field>
          <Field label="检索语法" hint={'GitHub 原生语法，例如 org:acme filename:.env "api_key"'}>
            <Textarea
              rows={3}
              value={draft.syntax}
              onChange={(e) => patch({ syntax: e.target.value })}
              className="font-mono text-caption"
              placeholder={'org:acme filename:.env "api_key"'}
            />
          </Field>
          <div className="grid grid-cols-2 gap-4">
            <Field label="类型">
              <Select value={draft.kind} onValueChange={(v) => patch({ kind: v })}>
                <SelectTrigger className="w-full"><SelectValue /></SelectTrigger>
                <SelectContent>
                  {KIND_OPTIONS.map((o) => <SelectItem key={o.value} value={o.value}>{o.label}</SelectItem>)}
                </SelectContent>
              </Select>
            </Field>
            <Field label="结果上限" hint="1–100 条">
              <Input
                type="number"
                min={1}
                max={100}
                value={draft.limit}
                onChange={(e) => patch({ limit: Number(e.target.value) })}
              />
            </Field>
          </div>
          <div className="flex items-center gap-3">
            <Switch checked={draft.notify} onCheckedChange={(v) => patch({ notify: v })} aria-label="命中时发送通知" />
            <span className="text-ui">命中时发送通知</span>
          </div>
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={busy}>取消</Button>
          <Button onClick={onSave} loading={busy} loadingLabel="保存">保存</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

// 规则的编辑与试跑在同一个弹窗里：正则不能只看一眼就保存，写的人当场就能
// 用一段样本确认它只命中该命中的地方。
function RuleDialog({
  draft,
  setDraft,
  busy,
  onSave,
  onClose,
}: {
  draft: RuleDraft
  setDraft: (d: RuleDraft) => void
  busy: boolean
  onSave: () => void
  onClose: () => void
}) {
  const patch = (p: Partial<RuleDraft>) => setDraft({ ...draft, ...p })
  const [sample, setSample] = useState('')
  const [hits, setHits] = useState<GithubRuleHit[] | null>(null)
  const [testing, setTesting] = useState(false)
  const [testError, setTestError] = useState('')

  async function runTest() {
    if (!draft.pattern.trim()) {
      setTestError('先填写正则')
      return
    }
    setTesting(true); setTestError(''); setHits(null)
    try {
      const result = await api.githubTestRule({ pattern: draft.pattern, entropy: draft.entropy, text: sample })
      setHits(result.hits ?? [])
    } catch (err) {
      setTestError(err instanceof Error ? err.message : String(err))
    } finally {
      setTesting(false)
    }
  }

  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose() }}>
      <DialogContent className="max-h-[90dvh] max-w-2xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{draft.editing ? `编辑规则 · ${draft.name}` : '新建检测规则'}</DialogTitle>
        </DialogHeader>

        <div className="grid gap-4">
          <div className="grid grid-cols-2 gap-4">
            <Field label="规则 ID" hint={draft.editing ? 'ID 是标识，保存后不可改' : '小写字母或数字开头，可含点和短横线'}>
              <Input
                value={draft.id}
                disabled={draft.editing}
                onChange={(e) => patch({ id: e.target.value })}
                className="font-mono"
                placeholder="acme-internal-token"
              />
            </Field>
            <Field label="名称">
              <Input value={draft.name} onChange={(e) => patch({ name: e.target.value })} placeholder="例如：Acme 内网令牌" />
            </Field>
          </div>
          <div className="grid grid-cols-3 gap-4">
            <Field label="类别">
              <Select value={draft.category} onValueChange={(v) => patch({ category: v })}>
                <SelectTrigger className="w-full" aria-label="规则类别"><SelectValue /></SelectTrigger>
                <SelectContent>
                  {RULE_CATEGORIES.map((item) => <SelectItem key={item.value} value={item.value}>{item.label}</SelectItem>)}
                </SelectContent>
              </Select>
            </Field>
            <Field label="级别">
              <Select value={draft.severity} onValueChange={(v) => patch({ severity: v })}>
                <SelectTrigger className="w-full" aria-label="规则级别"><SelectValue /></SelectTrigger>
                <SelectContent>
                  {RULE_SEVERITIES.map((item) => <SelectItem key={item.value} value={item.value}>{item.label}</SelectItem>)}
                </SelectContent>
              </Select>
            </Field>
            <Field label="熵阈值" hint="0 表示不检查">
              <Input
                type="number"
                min={0}
                max={8}
                step={0.1}
                value={draft.entropy}
                onChange={(e) => patch({ entropy: Number(e.target.value) })}
              />
            </Field>
          </div>
          <Field label="正则" hint="Go RE2 语法，逐行匹配；保存前会校验能否编译">
            <Textarea
              rows={3}
              value={draft.pattern}
              onChange={(e) => patch({ pattern: e.target.value })}
              className="font-mono text-caption"
              placeholder={'\\bacme_[a-z0-9]{32}\\b'}
            />
          </Field>
          <div className="flex items-center gap-3">
            <Switch checked={draft.enabled} onCheckedChange={(v) => patch({ enabled: v })} aria-label="启用这条规则" />
            <span className="text-ui">启用这条规则</span>
          </div>

          <div className="flex flex-col gap-2 rounded-lg border border-hairline bg-surface-2/40 p-3">
            <Field label="样本文本" hint="只在本地试跑，不保存、不发请求">
              <Textarea
                rows={3}
                value={sample}
                onChange={(e) => setSample(e.target.value)}
                className="font-mono text-caption"
                placeholder="粘贴一段可能含敏感信息的文本"
              />
            </Field>
            <div className="flex flex-wrap items-center gap-2">
              <Button size="xs" variant="outline" loading={testing} loadingLabel="测试中" onClick={runTest}>
                测试匹配
              </Button>
              {hits !== null && <span className="zrcin-nums text-caption text-ink-3">{hits.length} 处命中</span>}
            </div>
            {testError && <span className="text-caption text-destructive">{testError}</span>}
            {hits !== null && hits.length > 0 && (
              <div className="flex max-h-40 flex-col gap-1 overflow-y-auto">
                {hits.map((hit, index) => (
                  <div key={`${hit.line}-${index}`} className="flex items-baseline gap-2 font-mono text-meta">
                    <span className="shrink-0 text-ink-3">行 {hit.line}</span>
                    <span className="truncate text-ink" title={hit.match}>{hit.match}</span>
                  </div>
                ))}
              </div>
            )}
          </div>
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={busy}>取消</Button>
          <Button onClick={onSave} loading={busy} loadingLabel="保存">保存</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function ConnectionDialog({
  target,
  projects,
  projectID,
  setProjectID,
  candidateIndex,
  setCandidateIndex,
  busy,
  onRegister,
  onClose,
}: {
  target: RegisterTarget
  projects: ProjectInfo[]
  projectID: string
  setProjectID: (id: string) => void
  candidateIndex: number
  setCandidateIndex: (index: number) => void
  busy: boolean
  onRegister: () => void
  onClose: () => void
}) {
  const candidate = target.candidates[candidateIndex]
  const path = target.finding.line ? `${target.finding.path}:${target.finding.line}` : target.finding.path
  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose() }}>
      <DialogContent className="max-h-[90dvh] max-w-xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>登记为连接 · {target.finding.rule_name}</DialogTitle>
        </DialogHeader>
        <div className="flex flex-col gap-4">
          <Callout tone="warning">
            这是操作员授权：确认后连接会进入所选项目的台账，对该目标的后续操作都以此为准。请核对主机、端口与认证方式。
          </Callout>
          <Field label="目标项目" hint="连接写入所选项目的 case 目录">
            {projects.length === 0 ? (
              <span className="text-caption text-destructive">实例里还没有项目，请先创建项目。</span>
            ) : (
              <Select value={projectID} onValueChange={setProjectID}>
                <SelectTrigger className="w-full" aria-label="目标项目"><SelectValue /></SelectTrigger>
                <SelectContent>
                  {projects.map((project) => (
                    <SelectItem key={project.id} value={project.id}>{project.name}</SelectItem>
                  ))}
                </SelectContent>
              </Select>
            )}
          </Field>
          <Field label="连接候选" hint={`解析自 ${target.finding.repo} · ${path}`}>
            <Select value={String(candidateIndex)} onValueChange={(v) => setCandidateIndex(Number(v))}>
              <SelectTrigger className="w-full" aria-label="连接候选"><SelectValue /></SelectTrigger>
              <SelectContent>
                {target.candidates.map((item, index) => (
                  <SelectItem key={`${item.host}:${item.port}:${item.database ?? ''}`} value={String(index)}>
                    {candidateLabel(item)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
          {candidate && (
            <div className="grid gap-2 rounded-lg border border-hairline bg-surface-2/40 p-3">
              <div className="grid grid-cols-[72px_minmax(0,1fr)] gap-x-3 gap-y-1 text-caption">
                <span className="text-ink-3">地址</span>
                <span className="truncate font-mono text-ink">{candidateLabel(candidate)}</span>
                <span className="text-ink-3">认证</span>
                <span className="text-ink-2">{candidate.auth}</span>
                <span className="text-ink-3">TLS</span>
                <span className="text-ink-2">{candidate.tls || 'off'}</span>
                <span className="text-ink-3">写开关</span>
                <span className="text-ink-2">{candidate.allow_write ? '开启' : '关闭'}</span>
                {candidate.fingerprint && (
                  <>
                    <span className="text-ink-3">指纹</span>
                    <span className="truncate font-mono text-ink-2" title={candidate.fingerprint}>{candidate.fingerprint}</span>
                  </>
                )}
              </div>
              <span className="text-caption text-ink-3">凭据已解析，表单不展示；确认后由项目面封存。</span>
            </div>
          )}
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={busy}>取消</Button>
          <Button onClick={onRegister} loading={busy} loadingLabel="登记中" disabled={!projectID || projects.length === 0 || !candidate}>
            登记连接
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
