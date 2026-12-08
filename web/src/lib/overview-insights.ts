// 态势页的两块参考读数：运行按天分桶、账本事实按类型构成。
//
// 只做数据读出，不做判断：趋势的桶边界与构成的行顺序都由账本里已有的
// started_at / facts.by_kind 决定，不补默认值、不猜缺失日期。分桶按浏览器
// 本地日历日，窗口含今天在内共 windowDays 天；窗口外的运行不进入图里，
// 也不被悄悄算进总数。

import type { BoardResponse, Run } from './types'

/** 工具条可选的时间窗（天）。 */
export const TREND_WINDOWS = [7, 30, 90] as const
export type TrendWindow = (typeof TREND_WINDOWS)[number]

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
