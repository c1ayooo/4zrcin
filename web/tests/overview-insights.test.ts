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
  TREND_WINDOWS,
  factComposition,
  runTrend,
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

test('only the three offered windows are kept', () => {
  assert.deepEqual([...TREND_WINDOWS], [7, 30, 90])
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

// ---- 规则落进代码 ---------------------------------------------------------

test('the overview allocates both rows 2:1 and keeps no 3:2 split', async () => {
  const overview = await read('views/Overview.tsx')
  assert.match(overview, /xl:grid-cols-\[minmax\(0,2fr\)_minmax\(0,1fr\)\]/)
  assert.doesNotMatch(overview, /3fr|2fr\)\]/)
  assert.match(overview, /<DashboardToolbar/)
  assert.match(overview, /<RunTrendChart[^/]*windowDays=\{trendWindow\}/)
  assert.match(overview, /<FactCompositionChart board=\{board\}/)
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
