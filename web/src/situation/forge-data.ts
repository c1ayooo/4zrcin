// 真实账本 → FORGE 大屏的数据映射。视觉模型借用 FORGE 的「左侧输入、中央核、
// 右侧产出」结构，但语义换成本项目：左侧 = 运行/待派意图，右侧 = 事实与漏洞
// 结果，底部 = Token、漏洞/事实、事件流、项目遥测。
//
// 只做展示映射，不补造状态：没有运行意图的槽位显示「待命」，没有上报的 Token
// 行显示「—」，时间/ID/事实标题原样保留。纯函数，DOM 与 WebGL 在 vendored
// FORGE 页里，测试只锁这里。

import type { BoardItem, BoardResponse, FrontierItem, Run, UsageBreakdown } from '@/lib/types'
import type { ChangeRow } from './flow'

export interface ForgeAgent {
  id: string
  role: string
  color: string
  status: 'TX' | 'BUSY' | 'IDLE'
  task: string
  load: number
  ctx: number
  queue: number
}

export interface ForgePart {
  name: string
  en: string
  task: string
  agent: string
  color: string
  status: 'FORGING' | 'QUEUED' | 'DONE' | 'BLOCKED'
  progress: number
}

export interface ForgeFinding {
  id: string
  title: string
  kind: string
  t: string
  evidence?: number
}

export interface ForgeTokenRow {
  /** Stable key when two executors share a truncated label. */
  id?: string
  label: string
  value: number | null
  ratio: number
}

export interface ForgeEvent {
  t: string
  agent: string
  verb: string
  text: string
  color: string
}

export interface ForgeDelivery {
  t: string
  id: string
  title: string
  d: string
}

export interface ForgePayload {
  generated_at: string
  job: { id: string; title: string; formName: string; short: string }
  phase: string
  phaseLabel: string
  intents: { running: number; pending: number; done: number; total: number }
  agents: ForgeAgent[]
  parts: ForgePart[]
  findings: ForgeFinding[]
  tokens: ForgeTokenRow[]
  kinds: ForgeTokenRow[]
  telemetry: { abs: number; forged: number; deliv: number; mass: number; tokens: number; vulns: number; facts: number; done: number }
  events: ForgeEvent[]
  deliveries: ForgeDelivery[]
}

export const FORGE_ACTOR_FALLBACK = [
  '#8fe3b9',
  '#8cc8ff',
  '#f2b872',
  '#f0a6c4',
  '#72d4d0',
  '#b9a6ff',
  '#d6df7c',
  '#ff9f8c',
]

function clamp(n: number, lo: number, hi: number): number {
  return n < lo ? lo : n > hi ? hi : n
}

function hhmmss(value: string | undefined): string {
  if (!value) return '--:--:--'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return '--:--:--'
  return date.toLocaleTimeString('zh-CN', { hour12: false })
}

function actorColors(colors?: string[]): string[] {
  return FORGE_ACTOR_FALLBACK.map((fallback, index) => colors?.[index] || fallback)
}

/** 运行时从主题 token 取executor标识色；读不到时用 FORGE 原色。 */
export function readActorColors(): string[] {
  if (typeof document === 'undefined' || typeof getComputedStyle !== 'function') return FORGE_ACTOR_FALLBACK
  const style = getComputedStyle(document.documentElement)
  return FORGE_ACTOR_FALLBACK.map((fallback, index) => {
    const value = style.getPropertyValue(`--actor-${index + 1}`).trim()
    return value || fallback
  })
}

interface WorkItem {
  item: BoardItem
  running: boolean
}

function workItems(board: BoardResponse): WorkItem[] {
  const seen = new Set<string>()
  const out: WorkItem[] = []
  for (const [item, running] of [
    ...(board.running_intents ?? []).map((item): [BoardItem, boolean] => [item, true]),
    ...(board.open_intents ?? []).map((item): [BoardItem, boolean] => [item, false]),
  ]) {
    if (seen.has(item.id)) continue
    seen.add(item.id)
    out.push({ item, running })
  }
  return out
}

function frontierMap(board: BoardResponse): Map<string, FrontierItem> {
  return new Map((board.frontier ?? board.operator_frontier ?? []).map((item) => [item.id, item]))
}

/**
 * Per-executor token use comes from real runs, not from the aggregator bucket.
 * A run's purpose is empty for a plain direction executor; commander and judge
 * runs are deliberately excluded. Missing usage stays null — never zero.
 */
export function executorTokenRows(runs: Run[] | undefined, board?: BoardResponse): ForgeTokenRow[] {
  if (!runs?.length) return []
  const titles = new Map(
    [...(board?.running_intents ?? []), ...(board?.open_intents ?? [])].map((item) => [item.id, item.title]),
  )
  const totals = new Map<string, number>()
  const unknown = new Set<string>()
  for (const run of runs) {
    if (run.purpose && run.purpose !== 'executor') continue
    const id = run.intent_id || run.node
    if (!id) continue
    const value = run.usage?.total_tokens ?? run.tokens
    if (typeof value === 'number' && Number.isFinite(value)) {
      totals.set(id, (totals.get(id) ?? 0) + value)
    } else {
      unknown.add(id)
    }
  }
  const ids = [...new Set([...totals.keys(), ...unknown])]
  if (ids.length === 0) return []
  ids.sort((a, b) => (totals.get(b) ?? -1) - (totals.get(a) ?? -1))

  const shown = ids.slice(0, 4)
  const rows: ForgeTokenRow[] = shown.map((id) => ({
    id: `executor:${id}`,
    label: (titles.get(id) ?? id).slice(0, 10),
    value: totals.has(id) ? totals.get(id)! : null,
    ratio: 0,
  }))
  if (ids.length > shown.length) {
    const rest = ids.slice(shown.length)
    const known = rest.some((id) => totals.has(id))
    rows.push({
      id: 'executor:rest',
      label: `其余 ${rest.length} 项`,
      value: known ? rest.reduce((sum, id) => sum + (totals.get(id) ?? 0), 0) : null,
      ratio: 0,
    })
  }
  const max = Math.max(1, ...rows.map((row) => row.value ?? 0))
  return rows.map((row) => ({ ...row, ratio: (row.value ?? 0) / max }))
}

function tokenRows(
  usage: UsageBreakdown | undefined,
  runs?: Run[],
  board?: BoardResponse,
): ForgeTokenRow[] {
  const perExecutor = executorTokenRows(runs, board)
  const rows: ForgeTokenRow[] = [
    { id: 'commander', label: 'commander', value: usage?.commander?.total ?? null, ratio: 0 },
    ...(perExecutor.length > 0
      ? perExecutor
      : [{
          id: 'executor',
          label: 'executor',
          // Older backends return `executor` without the `executor_total` rollup.
          value: usage?.executor_total?.total ?? usage?.executor?.total ?? null,
          ratio: 0,
        }]),
    { id: 'judge-jev', label: '裁判 JEV', value: usage?.judge?.jev?.total ?? null, ratio: 0 },
    { id: 'judge-llm', label: '裁判 LLM', value: usage?.judge?.llm?.total ?? null, ratio: 0 },
    // The panel has one fixed row budget. Once real executors are listed, the
    // aggregate input/output buckets would only repeat numbers already summed.
    ...(perExecutor.length > 0
      ? []
      : [
          { id: 'input', label: '输入', value: usage?.all?.input ?? null, ratio: 0 },
          { id: 'output', label: '输出', value: usage?.all?.output ?? null, ratio: 0 },
        ]),
    { id: 'total', label: '合计', value: usage?.all?.total ?? null, ratio: 0 },
  ]
  const max = Math.max(1, ...rows.map((row) => row.value ?? 0))
  return rows.map((row) => ({ ...row, ratio: (row.value ?? 0) / max }))
}

export function buildForgePayload(input: {
  board?: BoardResponse
  changes?: ChangeRow[]
  usage?: UsageBreakdown
  runs?: Run[]
  projectName?: string
  projectID?: string
  colors?: string[]
}): ForgePayload | null {
  const { board } = input
  if (!board) return null

  const colors = actorColors(input.colors)
  const work = workItems(board)
  const frontier = frontierMap(board)
  const toolsByIntent = new Map(
    (board.guard?.activity ?? []).map((entry) => [entry.intent_id, entry.open_tools]),
  )
  const totalRunning = board.intents.running
  const totalPending = board.intents.pending
  const phase = totalRunning > 0 ? 'build' : totalPending > 0 ? 'split' : 'ingest'
  const phaseLabel =
    totalRunning > 0
      ? '正在执行 · LIVE'
      : totalPending > 0
        ? '待派发 · QUEUED'
        : '账本吸积 · IDLE'

  const agents: ForgeAgent[] = Array.from({ length: 8 }, (_, index) => {
    const entry = work[index]
    if (!entry) {
      return {
        id: `待命-${index + 1}`,
        role: '待命',
        color: colors[index],
        status: 'IDLE',
        task: '无运行意图',
        load: 0,
        ctx: 0,
        queue: 0,
      }
    }
    const pulse = entry.item.pulse
    const ctx =
      entry.running && typeof pulse?.context_tokens === 'number' && typeof pulse?.context_window === 'number' && pulse.context_window > 0
        ? clamp(pulse.context_tokens / pulse.context_window, 0, 1)
        : 0
    const task = entry.running ? (pulse?.last_text || pulse?.last_tool || entry.item.title) : entry.item.title
    return {
      id: entry.item.id.slice(0, 16),
      role: entry.running ? (pulse?.last_tool || 'executor') : '待派发',
      color: colors[index],
      status: entry.running ? 'TX' : 'IDLE',
      task,
      load: entry.running ? clamp(0.45 + ctx * 0.5, 0.1, 0.99) : 0.18,
      ctx,
      queue: toolsByIntent.get(entry.item.id) ?? 0,
    }
  })

  const facts = board.recent_facts ?? []
  const findings: ForgeFinding[] = facts.slice(0, 8).map((fact) => ({
    id: fact.id,
    title: fact.title,
    kind: fact.kind || 'fact',
    t: hhmmss(fact.created_at),
    evidence: fact.evidence,
  }))

  const parts: ForgePart[] = findings.slice(0, 7).map((finding, index) => ({
    name: finding.kind.toUpperCase(),
    en: finding.id.slice(0, 10).toUpperCase(),
    task: finding.title,
    agent: facts[index]?.intent_id ? String(facts[index].intent_id).slice(0, 10) : 'ledger',
    color: colors[index % colors.length],
    status: 'DONE',
    progress: 1,
  }))
  while (parts.length < 7) {
    const index = parts.length
    parts.push({
      name: '待产',
      en: '—',
      task: '暂无结果',
      agent: 'ledger',
      color: colors[index % colors.length],
      status: 'QUEUED',
      progress: 0,
    })
  }

  const events: ForgeEvent[] = (input.changes ?? [])
    .slice(-12)
    .reverse()
    .map((change, index) => ({
      t: hhmmss(change.at),
      agent: change.kind,
      verb: (change.operation || change.kind).toUpperCase(),
      text: change.id,
      color: colors[index % colors.length],
    }))

  const deliveries: ForgeDelivery[] = findings.slice(0, 4).map((finding) => ({
    t: finding.t,
    id: finding.id,
    title: finding.title,
    d: finding.kind,
  }))
  if (deliveries.length === 0) {
    for (const id of (board.done_intents ?? []).slice(0, 4)) {
      deliveries.push({ t: '--:--', id, title: id, d: 'done' })
    }
  }

  const rows = tokenRows(input.usage, input.runs, board)
  const tokens = rows.find((row) => row.label === '合计')?.value ?? 0
  const abs = tokens > 0 ? tokens : board.facts.total + board.evidence
  const jobID = (input.projectID || board.case || 'PROJECT').toUpperCase().slice(0, 14)
  const jobTitle = input.projectName || board.goals.open[0]?.statement || '运行态势'
  const vulns = board.facts.by_kind?.vuln ?? 0
  const byKind = Object.entries(board.facts.by_kind ?? {}).filter(
    (entry): entry is [string, number] => typeof entry[1] === 'number' && entry[1] > 0,
  )
  const kindMax = Math.max(1, ...byKind.map(([, count]) => count))
  const kinds: ForgeTokenRow[] = byKind
    .sort((a, b) => b[1] - a[1])
    .slice(0, 7)
    .map(([label, value]) => ({ label: label.toUpperCase(), value, ratio: value / kindMax }))

  return {
    generated_at: board.generated_at,
    job: { id: jobID, title: jobTitle, formName: 'PROJECT 项目账本', short: 'PROJECT' },
    phase,
    phaseLabel,
    intents: { running: totalRunning, pending: totalPending, done: board.intents.done, total: board.intents.total },
    agents,
    parts,
    findings,
    tokens: rows,
    kinds,
    telemetry: {
      abs: Math.round(abs),
      forged: board.facts.total,
      deliv: board.intents.done,
      mass: clamp(0.78 + (totalRunning / Math.max(1, board.intents.total)) * 0.2, 0.78, 0.98),
      tokens: Math.round(tokens),
      vulns,
      facts: board.facts.total,
      done: board.intents.done,
    },
    events,
    deliveries,
  }
}
