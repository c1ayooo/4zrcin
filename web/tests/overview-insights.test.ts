// 态势页的四个读数件：固定间距刻度、无衬线文字/等宽数字、灰阶+单一强调色、
// 共用对齐边；以及 2:1 布局与 40px 工具条。
//
// 这里钉住两件事：图表只读账本里已有的时间与计数（不补数据、不猜日期），
// 以及这些规则真的写进了组件与样式，而不是只写在文档里。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import {
  TREND_DAYS,
  factComposition,
  fmtTokenTotal,
  fmtTokens,
  runTrend,
  tokenSummaryText,
  tokenTrend,
  trendSummary,
} from '../src/lib/overview-insights.ts'
import type { BoardResponse, Run } from '../src/lib/types.ts'

const here = fileURLToPath(new URL('.', import.meta.url))
const read = (path: string) => readFile(`${here}../src/${path}`, 'utf8')

function run(id: string, startedAt: string, status: Run['status'] = 'done'): Run {
  return { id, intent_id: 'i_1', node: 'local', status, started_at: startedAt, events: 0, declared_facts: 0 } as Run
}

function board(byKind: Record<string, number>): BoardResponse {
  return {
    facts: { total: Object.values(byKind).reduce((a, b) => a + b, 0), with_evidence: 0, by_kind: byKind, by_origin: {} },
  } as BoardResponse
}

// ---- 运行趋势 -------------------------------------------------------------

test('the trend has one bucket per day, oldest first, ending today', () => {
  const now = new Date(2026, 11, 8, 10, 0, 0)
  const buckets = runTrend([], 7, now)
  assert.equal(buckets.length, 7)
  assert.equal(buckets[0].day, '2026-12-02')
  assert.equal(buckets.at(-1)!.day, '2026-12-08')
  assert.equal(buckets.at(-1)!.label, '12-08')
})

test('a run lands on the local day it started, and only once', () => {
  const now = new Date(2026, 11, 8, 10, 0, 0)
  const buckets = runTrend([
    run('r1', new Date(2026, 11, 8, 9, 0, 0).toISOString(), 'done'),
    run('r2', new Date(2026, 11, 8, 9, 30, 0).toISOString(), 'failed'),
    run('r3', new Date(2026, 11, 7, 23, 30, 0).toISOString(), 'running'),
  ], 7, now)
  const today = buckets.at(-1)!
  assert.equal(today.total, 2)
  assert.equal(today.done, 1)
  assert.equal(today.failed, 1)
  assert.equal(today.running, 0)
  assert.equal(buckets.at(-2)!.total, 1)
  assert.equal(buckets.at(-2)!.running, 1)
})

test('runs outside the window, without a start time or with a bad one are not counted', () => {
  const now = new Date(2026, 11, 8, 10, 0, 0)
  const buckets = runTrend([
    run('old', new Date(2026, 10, 1, 10, 0, 0).toISOString()),
    { ...run('blank', ''), started_at: '' },
    run('bad', 'not-a-date'),
  ], 7, now)
  assert.equal(buckets.reduce((sum, b) => sum + b.total, 0), 0)
})

test('a canceled run counts in the day total but in none of the three outcome columns', () => {
  const now = new Date(2026, 11, 8, 10, 0, 0)
  const today = runTrend([run('c1', new Date(2026, 11, 8, 8, 0, 0).toISOString(), 'canceled')], 7, now).at(-1)!
  assert.equal(today.total, 1)
  assert.equal(today.done + today.failed + today.running, 0)
})

test('the summary names the window, the total and each outcome', () => {
  const buckets = runTrend([
    run('r1', new Date(2026, 11, 8, 9, 0, 0).toISOString(), 'done'),
    run('r2', new Date(2026, 11, 8, 9, 30, 0).toISOString(), 'failed'),
  ], 7, new Date(2026, 11, 8, 10, 0, 0))
  assert.equal(trendSummary(buckets, 7), '近 7 天运行 2 次：完成 1、失败 1、运行中 0')
})

test('the trend window is fixed at 30 days', () => {
  assert.equal(TREND_DAYS, 30)
})

// ---- 事实构成 -------------------------------------------------------------

test('the composition sorts by count and labels the known kinds', () => {
  const { slices, total } = factComposition(board({ note: 1, vuln: 3, host: 2 }))
  assert.deepEqual(slices.map((s) => [s.label, s.count]), [['漏洞', 3], ['主机', 2], ['笔记', 1]])
  assert.equal(total, 6)
})

test('equal counts keep a stable order, and an unknown kind keeps its own key', () => {
  const { slices } = factComposition(board({ host: 2, vuln: 2, mystery: 2 }))
  assert.deepEqual(slices.map((s) => s.label), ['漏洞', '主机', 'mystery'])
})

test('zero and missing kinds produce no rows instead of empty bars', () => {
  assert.deepEqual(factComposition(board({ vuln: 0 })), { slices: [], total: 0 })
  assert.deepEqual(factComposition(undefined), { slices: [], total: 0 })
})

// ---- 消耗（token 用量） ----------------------------------------------------

function spent(id: string, startedAt: string, usage: Partial<Run['usage']>): Run {
  return {
    ...run(id, startedAt),
    usage: { known: true, input_tokens: 0, output_tokens: 0, cached_input_tokens: 0, requests: 1, ...usage },
  } as Run
}

test('cached input is carved out of input, not added on top of it', () => {
  const now = new Date(2026, 11, 8, 10, 0, 0)
  const { buckets, summary } = tokenTrend([
    spent('r1', new Date(2026, 11, 8, 9, 0, 0).toISOString(), {
      input_tokens: 1000,
      cached_input_tokens: 800,
      output_tokens: 120,
      requests: 3,
    }),
  ], 7, now)
  const today = buckets.at(-1)!
  assert.equal(today.cached, 800)
  assert.equal(today.input, 200)
  assert.equal(today.output, 120)
  assert.equal(today.total, 1120)
  assert.equal(today.requests, 3)
  assert.equal(summary.hitRate, 0.8)
  // 输入含缓存：命中率按 cached/(cached+其他输入) 算，不能变成 800/1120。
  assert.equal(summary.total, 1120)
})

test('a provider that never reported usage is counted, never zero-filled', () => {
  const now = new Date(2026, 11, 8, 10, 0, 0)
  const { buckets, summary } = tokenTrend([
    { ...run('blank-usage', new Date(2026, 11, 8, 9, 0, 0).toISOString()) },
    { ...run('unmeasured', new Date(2026, 11, 8, 9, 5, 0).toISOString()), usage: { known: false } } as Run,
  ], 7, now)
  assert.equal(summary.total, 0)
  assert.equal(summary.runs, 0)
  assert.equal(summary.unknownRuns, 2)
  assert.equal(summary.hitRate, undefined)
  assert.equal(buckets.at(-1)!.unknownRuns, 2)
})

test('runs outside the window or without a readable start are not counted at all', () => {
  const now = new Date(2026, 11, 8, 10, 0, 0)
  const { summary } = tokenTrend([
    spent('old', new Date(2026, 10, 1, 10, 0, 0).toISOString(), { input_tokens: 999 }),
    spent('bad', 'not-a-date', { input_tokens: 999 }),
  ], 7, now)
  assert.equal(summary.total, 0)
  assert.equal(summary.unknownRuns, 0)
})

test('cached input larger than input is clamped instead of producing a negative share', () => {
  const now = new Date(2026, 11, 8, 10, 0, 0)
  const today = tokenTrend([
    spent('r1', new Date(2026, 11, 8, 9, 0, 0).toISOString(), { input_tokens: 100, cached_input_tokens: 400 }),
  ], 7, now).buckets.at(-1)!
  assert.equal(today.cached, 100)
  assert.equal(today.input, 0)
})

test('token amounts stay readable at dashboard width', () => {
  assert.equal(fmtTokens(999), '999')
  assert.equal(fmtTokens(1000), '1.0K')
  assert.equal(fmtTokens(1120), '1.1K')
  assert.equal(fmtTokens(149019035), '149M')
})

// The card total is read against provider dashboards, which speak 亿/万. K/M
// made 9.5 亿 read as "952M" — a different magnitude at a glance.
test('the card total uses 亿/万 and keeps K below ten thousand', () => {
  assert.equal(fmtTokenTotal(999), '999')
  assert.equal(fmtTokenTotal(1120), '1.1K')
  assert.equal(fmtTokenTotal(36_000_000), '3600万')
  assert.equal(fmtTokenTotal(952_098_827), '9.52亿')
  assert.equal(fmtTokenTotal(1_000_000_000), '10.00亿')
  assert.equal(fmtTokenTotal(-1), '—')
})

test('the token summary names the window, total, hit rate and the three segments', () => {
  const now = new Date(2026, 11, 8, 10, 0, 0)
  const { summary } = tokenTrend([
    spent('r1', new Date(2026, 11, 8, 9, 0, 0).toISOString(), {
      input_tokens: 1000,
      cached_input_tokens: 750,
      output_tokens: 250,
    }),
  ], 30, now)
  assert.equal(
    tokenSummaryText(summary, 30),
    '近 30 天 1250 tokens，缓存命中 75%：缓存输入 750、其他输入 250、输出 250',
  )
  assert.equal(tokenSummaryText(tokenTrend([], 30, now).summary, 30), '近 30 天没有模型上报的 token 用量')
})

// ---- 规则落进代码 ---------------------------------------------------------

test('the overview allocates both rows 2:1 and keeps no 3:2 split', async () => {
  const overview = await read('views/Overview.tsx')
  assert.match(overview, /xl:grid-cols-\[minmax\(0,2fr\)_minmax\(0,1fr\)\]/)
  assert.doesNotMatch(overview, /3fr|2fr\)\]/)
  assert.match(overview, /<DashboardToolbar onRefresh=\{refreshAll\} refreshing=\{runs\.refreshing\} \/>/)
  assert.match(overview, /<InsightFocusBoard runs=\{runList\} windowDays=\{TREND_DAYS\} board=\{board\}/)
})

// 失败原因：指挥官在两个模型回合之间按设计是 idle，概览页头只读 decider
// phase 就把「执行者还在跑」的项目写成空闲。这里钉住它和车队卡片用同一条
// 规则；工具条上的时间窗切换也一并删除，避免留下没人用的状态。
test('概览状态看在跑的 run，工具条不再有时间窗控件', async () => {
  const overview = await read('views/Overview.tsx')
  assert.match(overview, /const state = fleetProjectState\(\{/, '状态取自完整项目判定')
  assert.match(overview, /runs: board\?\.runs,[\s\S]{0,80}running: board\?\.running_intents/, '运行数与在跑意图进入判定')
  assert.match(overview, /\{state\.label\}/, '页头显示判定结果，不是阶段名')
  assert.doesNotMatch(overview, /trendWindow|setTrendWindow|overview\.trend-window/, '时间窗状态已删除')
  const insights = await read('components/OverviewInsights.tsx')
  assert.doesNotMatch(insights, /运行时间窗|TREND_WINDOWS|onWindowChange|zrcin-filter-tile/, '时间窗控件已删除')
})

test('the toolbar controls get the compact big-screen token, not hardcoded heights', async () => {
  const css = await read('app.css')
  const toolbar = css.match(/\.zrcin-dashboard-toolbar\s*\{([^}]*)\}/)?.[1] ?? ''
  assert.match(toolbar, /--zrcin-control:\s*32px/)
  assert.match(toolbar, /--zrcin-control-sm:\s*32px/)
  const insights = await read('components/OverviewInsights.tsx')
  assert.doesNotMatch(insights, /h-\[40px\]|height:\s*40px/)
})

test('the metric card uses the fixed padding and the 21px mono value', async () => {
  const css = await read('app.css')
  assert.match(css, /\.zrcin-dashboard-metrics > \* \{\s*padding: var\(--zrcin-space-4\);/)
  assert.match(css, /\.zrcin-dashboard-metrics > \* > \.zrcin-nums \{\s*font-size: 1\.3125rem;/)
  const overview = await read('views/Overview.tsx')
  assert.match(overview, /zrcin-metric-grid zrcin-dashboard-metrics/)
})

test('labels stay sans, every number is mono and tabular', async () => {
  const insights = await read('components/OverviewInsights.tsx')
  assert.doesNotMatch(insights, /text-\[\d+(?:\.\d+)?px\]/)
  // 三个数值出口：总数、每根柱的日计数（在 title 里）、构成行的计数。
  const monoNumbers = insights.match(/font-mono zrcin-nums/g) ?? []
  assert.ok(monoNumbers.length >= 4, `expected mono numbers, found ${monoNumbers.length}`)
})

test('the charts spend their one accent on today and the largest kind', async () => {
  const insights = await read('components/OverviewInsights.tsx')
  assert.match(insights, /index === buckets\.length - 1 \? 'bg-primary' : 'bg-ink-3\/45'/)
  assert.match(insights, /accent=\{index === 0\}/)
  assert.doesNotMatch(insights, /text-(success|warning|caution|destructive|info|review|ai|stopped)/)
})
