// 态势页的两块参考读数：运行按天分桶、账本事实按类型构成。
//
// 只做数据读出，不做判断：趋势的桶边界与构成的行顺序都由账本里已有的
// started_at / facts.by_kind 决定，不补默认值、不猜缺失日期。分桶按浏览器
// 本地日历日，窗口含今天在内共 windowDays 天；窗口外的运行不进入图里，
// 也不被悄悄算进总数。

import type { BoardResponse, Run } from './types'

/** 运行趋势固定看最近 30 天；工具条不再提供时间窗切换。 */
export const TREND_DAYS = 30

export interface TrendBucket {
  /** YYYY-MM-DD，本地日历日。 */
  day: string
  /** MM-DD，轴标签。 */
  label: string
  total: number
  done: number
  failed: number
  running: number
}

function dayKey(date: Date): string {
  const year = date.getFullYear()
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  return `${year}-${month}-${day}`
}

/**
 * 把运行按开始日分桶。没有 started_at 或日期解析不出来的行跳过——它们没有
 * 可核对的时间，不能为了凑数落到今天。status 只分完成/失败/运行中三档；
 * canceled 计入 total，不单列（它不是失败）。
 */
export function runTrend(
  runs: readonly Run[],
  windowDays: number,
  now: Date = new Date(),
): TrendBucket[] {
  const days = Math.max(1, Math.floor(windowDays))
  const buckets: TrendBucket[] = []
  const byDay = new Map<string, TrendBucket>()
  for (let offset = days - 1; offset >= 0; offset--) {
    const date = new Date(now.getFullYear(), now.getMonth(), now.getDate() - offset)
    const day = dayKey(date)
    const bucket: TrendBucket = { day, label: day.slice(5), total: 0, done: 0, failed: 0, running: 0 }
    buckets.push(bucket)
    byDay.set(day, bucket)
  }
  for (const run of runs) {
    if (!run.started_at) continue
    const started = new Date(run.started_at)
    if (Number.isNaN(started.getTime())) continue
    const bucket = byDay.get(dayKey(started))
    if (!bucket) continue
    bucket.total += 1
    if (run.status === 'done') bucket.done += 1
    else if (run.status === 'failed') bucket.failed += 1
    else if (run.status === 'running') bucket.running += 1
  }
  return buckets
}

/** 趋势图的读屏摘要：总次数先给，再给完成/失败/运行中。 */
export function trendSummary(buckets: readonly TrendBucket[], windowDays: number): string {
  const total = buckets.reduce((sum, bucket) => sum + bucket.total, 0)
  const done = buckets.reduce((sum, bucket) => sum + bucket.done, 0)
  const failed = buckets.reduce((sum, bucket) => sum + bucket.failed, 0)
  const running = buckets.reduce((sum, bucket) => sum + bucket.running, 0)
  return `近 ${windowDays} 天运行 ${total} 次：完成 ${done}、失败 ${failed}、运行中 ${running}`
}

/**
 * 一天的 token 用量。缓存输入是输入的子集（见 TokenUsage 的说明），所以
 * `input` 存的是未命中缓存的那部分：缓存命中率 = cached / (cached + input)。
 * 输出单独成段。没有模型上报用量的 run 只计次数，不补数字。
 */
export interface TokenBucket {
  /** YYYY-MM-DD，本地日历日。 */
  day: string
  /** MM-DD，轴标签。 */
  label: string
  cached: number
  input: number
  output: number
  total: number
  requests: number
  unknownRuns: number
}

export interface TokenSummary {
  cached: number
  input: number
  output: number
  total: number
  requests: number
  /** 窗口内进入统计的 run 数。 */
  runs: number
  /** 窗口内没有上报用量的 run 数。 */
  unknownRuns: number
  /** 窗口内模型调用没有返回用量（或整轮未测量）的请求数。 */
  missingRequests: number
  /** 缓存命中率，0..1；没有输入时为 undefined（不写成 0%）。 */
  hitRate?: number
}

export interface TokenTrend {
  buckets: TokenBucket[]
  summary: TokenSummary
}

/**
 * 把 run 的模型用量按开始日分桶。只有 `usage.known` 的 run 进入数字：
 * 未上报的行只累计 unknownRuns，绝不按 0 计入合计。没有 started_at 或
 * 日期解析不出来的行整行跳过——它们没有可核对的时间。
 */
export function tokenTrend(
  runs: readonly Run[],
  windowDays: number,
  now: Date = new Date(),
): TokenTrend {
  const days = Math.max(1, Math.floor(windowDays))
  const buckets: TokenBucket[] = []
  const byDay = new Map<string, TokenBucket>()
  for (let offset = days - 1; offset >= 0; offset--) {
    const date = new Date(now.getFullYear(), now.getMonth(), now.getDate() - offset)
    const day = dayKey(date)
    const bucket: TokenBucket = {
      day,
      label: day.slice(5),
      cached: 0,
      input: 0,
      output: 0,
      total: 0,
      requests: 0,
      unknownRuns: 0,
    }
    buckets.push(bucket)
    byDay.set(day, bucket)
  }

  let measuredRuns = 0
  let missingRequests = 0
  for (const run of runs) {
    if (!run.started_at) continue
    const started = new Date(run.started_at)
    if (Number.isNaN(started.getTime())) continue
    const bucket = byDay.get(dayKey(started))
    if (!bucket) continue

    const usage = run.usage
    if (!usage?.known) {
      bucket.unknownRuns += 1
      missingRequests += Math.max(0, usage?.missing ?? 0)
      continue
    }
    measuredRuns += 1
    missingRequests += Math.max(0, usage.missing ?? 0)
    const input = Math.max(0, usage.input_tokens ?? 0)
    const cached = Math.min(input, Math.max(0, usage.cached_input_tokens ?? 0))
    bucket.cached += cached
    bucket.input += input - cached
    bucket.output += Math.max(0, usage.output_tokens ?? 0)
    bucket.total += input + Math.max(0, usage.output_tokens ?? 0)
    bucket.requests += Math.max(0, usage.requests ?? 0)
  }

  const summary: TokenSummary = {
    cached: 0,
    input: 0,
    output: 0,
    total: 0,
    requests: 0,
    runs: measuredRuns,
    unknownRuns: 0,
    missingRequests,
  }
  for (const bucket of buckets) {
    summary.cached += bucket.cached
    summary.input += bucket.input
    summary.output += bucket.output
    summary.total += bucket.total
    summary.requests += bucket.requests
    summary.unknownRuns += bucket.unknownRuns
  }
  const measured = summary.cached + summary.input
  if (measured > 0) summary.hitRate = summary.cached / measured
  return { buckets, summary }
}

/**
 * token 数的紧凑写法：1000 进制，千起 K/M/B，10 以上不再留小数。卡片上的大
 * 数字用紧凑值（149,019,035 会压到旁边的命中环），精确值留在 title 里。
 */
export function fmtTokens(n: number): string {
  if (!Number.isFinite(n) || n < 0) return '—'
  if (n < 1000) return String(Math.round(n))
  const units = ['K', 'M', 'B'] as const
  let value = n
  let unit = -1
  while (value >= 1000 && unit < units.length - 1) {
    value /= 1000
    unit += 1
  }
  return `${value < 10 ? value.toFixed(1) : Math.round(value)}${units[unit]}`
}

/**
 * 中文量级的紧凑写法：亿 / 万，避免把 9.5 亿读成 952 万，也避免卡片上的
 * 大数字压到旁边的命中环。1 万以下沿用 K/M 写法，小项目保持原来的读数。
 */
export function fmtTokenTotal(n: number): string {
  if (!Number.isFinite(n) || n < 0) return '—'
  if (n >= 1e8) return `${(n / 1e8).toFixed(2)}亿`
  if (n >= 1e4) return `${Math.round(n / 1e4)}万`
  return fmtTokens(n)
}

/** token 图的读屏摘要：总量、命中率先给，再给三段与未上报数。 */
export function tokenSummaryText(summary: TokenSummary, windowDays: number): string {
  if (summary.total === 0) return `近 ${windowDays} 天没有模型上报的 token 用量`
  const rate = summary.hitRate === undefined ? '未知' : `${Math.round(summary.hitRate * 100)}%`
  const tail = summary.unknownRuns > 0 ? `；${summary.unknownRuns} 个 run 未上报用量` : ''
  return `近 ${windowDays} 天 ${summary.total} tokens，缓存命中 ${rate}：缓存输入 ${summary.cached}、其他输入 ${summary.input}、输出 ${summary.output}${tail}`
}

/** 事实类型的中文名；未知类型原样显示键名，不替它起名字。 */
export const FACT_KIND_LABELS: Readonly<Record<string, string>> = {
  vuln: '漏洞',
  cred: '凭据',
  host: '主机',
  service: '服务',
  loot: '战利品',
  artifact: '工件',
  note: '笔记',
}

/** 同数时按这个顺序排，保证每次渲染与测试结果一致。 */
const KIND_ORDER = ['vuln', 'cred', 'host', 'service', 'loot', 'artifact', 'note'] as const

export interface FactSlice {
  kind: string
  label: string
  count: number
}

export interface FactComposition {
  /** 非零类型，按数量降序、同数按类型固定顺序。 */
  slices: FactSlice[]
  /** 各行之和（不从 facts.total 推，避免把未分类的条目算进某个类型）。 */
  total: number
}

/** 账本事实按类型构成。零条与缺失字段都得到空列表，不画一根假柱子。 */
export function factComposition(board?: Pick<BoardResponse, 'facts'>): FactComposition {
  const byKind = board?.facts.by_kind ?? {}
  const slices = Object.entries(byKind)
    .filter(([, count]) => Number.isFinite(count) && count > 0)
    .map(([kind, count]) => ({ kind, label: FACT_KIND_LABELS[kind] ?? kind, count }))
    .sort((a, b) => b.count - a.count || rank(a.kind) - rank(b.kind) || a.kind.localeCompare(b.kind))
  return { slices, total: slices.reduce((sum, slice) => sum + slice.count, 0) }
}

function rank(kind: string): number {
  const index = KIND_ORDER.indexOf(kind as (typeof KIND_ORDER)[number])
  return index === -1 ? KIND_ORDER.length : index
}
