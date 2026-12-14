// 三个读数件的渲染契约：工具条 32px 靠类名与 token，趋势图给读屏摘要，
// 构成图把计数与强调色分配给同一行数据。
import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let DashboardToolbar: any, RunTrendChart: any, FactCompositionChart: any, TokenUsageChart: any
let InsightFocusBoard: any
let renderer: ReactTestRenderer | undefined

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  const mod = await server.ssrLoadModule('/src/components/OverviewInsights.tsx')
  DashboardToolbar = mod.DashboardToolbar
  RunTrendChart = mod.RunTrendChart
  FactCompositionChart = mod.FactCompositionChart
  TokenUsageChart = mod.TokenUsageChart
  InsightFocusBoard = mod.InsightFocusBoard
})

after(async () => {
  await act(async () => { renderer?.unmount() })
  await server.close()
})

const runs = [
  { id: 'r1', intent_id: 'i', node: 'local', status: 'done', started_at: new Date().toISOString(), events: 0, declared_facts: 0 },
  { id: 'r2', intent_id: 'i', node: 'local', status: 'failed', started_at: new Date().toISOString(), events: 0, declared_facts: 0 },
]

/** 渲染树的可见文字：逐层拼字符串，避免被相邻文本节点拆开。 */
function visibleText(node: any): string {
  if (node === null || node === undefined || typeof node === 'boolean') return ''
  if (typeof node === 'string' || typeof node === 'number') return String(node)
  if (Array.isArray(node)) return node.map(visibleText).join('')
  return visibleText(node.children)
}

test('the toolbar keeps the compact token class and only the refresh action', async () => {
  await act(async () => {
    renderer = create(React.createElement(DashboardToolbar, {
      onRefresh: () => {}, refreshing: false,
    }))
  })
  const root = renderer!.root
  assert.ok(root.findAll((node) => String(node.props.className ?? '').includes('zrcin-dashboard-toolbar')).length > 0)
  assert.equal(root.findAllByType('button').length, 1)
  const pressed = root.findAll((node) => node.type === 'button' && node.props['aria-pressed'] !== undefined)
  assert.equal(pressed.length, 0, '时间窗切换已移除')
  assert.equal(root.findAll((node) =>
    node.type === 'button' && String(node.props.className ?? '').includes('zrcin-filter-tile')).length, 0)
  assert.notEqual(root.findAllByType('button').at(-1)!.props.disabled, true)
})

test('the trend reads out the window, total and outcomes, and draws one bar per day', async () => {
  await act(async () => {
    renderer = create(React.createElement(RunTrendChart, { runs, windowDays: 7 }))
  })
  const root = renderer!.root
  const chart = root.find((node) => node.props.role === 'img')
  assert.match(String(chart.props['aria-label']), /^近 7 天运行 2 次：完成 1、失败 1、运行中 0$/)
  assert.equal(root.findAll((node) => node.props.title && String(node.props.title).includes('次（完成')).length, 7)
})

test('a window with no runs says so instead of drawing a flat line', async () => {
  await act(async () => {
    renderer = create(React.createElement(RunTrendChart, { runs: [], windowDays: 30 }))
  })
  assert.match(visibleText(renderer!.toJSON()), /近 30 天没有运行记录/)
  assert.equal(renderer!.root.findAll((node) => node.props.role === 'img').length, 0)
})

test('the composition gives the largest kind the one accent and keeps the rest grey', async () => {
  const board = {
    facts: { total: 6, with_evidence: 0, by_kind: { vuln: 3, host: 2, note: 1 }, by_origin: {} },
  }
  await act(async () => {
    renderer = create(React.createElement(FactCompositionChart, { board }))
  })
  const text = visibleText(renderer!.toJSON())
  for (const expected of ['漏洞', '主机', '笔记', '6', '条事实 · 3 类']) assert.match(text, new RegExp(expected))
  const bars = renderer!.root.findAll((node) => {
    const cls = String(node.props.className ?? '')
    return cls.includes('h-full rounded-full')
  })
  assert.equal(bars.length, 3)
  assert.match(String(bars[0].props.className), /bg-primary/)
  assert.doesNotMatch(String(bars[1].props.className), /bg-primary/)
})

test('an empty ledger says so rather than showing a zero bar', async () => {
  await act(async () => {
    renderer = create(React.createElement(FactCompositionChart, {
      board: { facts: { total: 0, with_evidence: 0, by_kind: {}, by_origin: {} } },
    }))
  })
  assert.match(visibleText(renderer!.toJSON()), /账本里还没有事实/)
})

test('focus expands one chart in place and the other two stay bottom switches', async () => {
  // Failure mode: “放大” used to be a new route, so the operator lost the
  // overview context and came back with the window/filter reset. The board
  // keeps focus local and always offers the hidden charts from a bottom strip.
  const board = { facts: { total: 0, with_evidence: 0, by_kind: {}, by_origin: {} } }
  await act(async () => {
    renderer = create(React.createElement(InsightFocusBoard, { runs, windowDays: 7, board }))
  })
  const zoom = renderer!.root.findAll((node) =>
    node.type === 'button' && String(node.props['aria-label'] ?? '').startsWith('放大'))
  assert.equal(zoom.length, 3)

  await act(async () => { zoom[2]!.props.onClick() })
  let text = visibleText(renderer!.toJSON())
  assert.match(text, /账本里还没有事实/)
  assert.doesNotMatch(text, /按开始日分桶/)
  assert.equal(renderer!.root.findAll((node) =>
    node.type === 'button' && String(node.props['aria-label'] ?? '').startsWith('切换到')).length, 2)
  const switcher = renderer!.root.find((node) => node.props['aria-label'] === '切换到运行趋势')
  assert.ok(switcher)

  await act(async () => { switcher.props.onClick() })
  text = visibleText(renderer!.toJSON())
  assert.match(text, /按开始日分桶/)
  assert.doesNotMatch(text, /账本里还没有事实/)
  const restore = renderer!.root.find((node) => node.props['aria-label'] === '还原运行趋势')
  assert.ok(restore)
  await act(async () => { restore.props.onClick() })
  assert.equal(renderer!.root.findAll((node) =>
    node.type === 'button' && String(node.props['aria-label'] ?? '').startsWith('放大')).length, 3)
})

// token 卡把「缓存省了多少」放在最显眼的位置：总量、命中环、三段图例；没有
// 上报的 run 只报数，不补零。
test('the token card shows the total, the cache hit ring and the three segments', async () => {
  const today = new Date().toISOString()
  const spentRuns = [{
    ...runs[0],
    usage: { known: true, input_tokens: 1000, cached_input_tokens: 800, output_tokens: 120, requests: 2 },
    started_at: today,
  }]
  await act(async () => {
    renderer = create(React.createElement(TokenUsageChart, { runs: spentRuns, windowDays: 30 }))
  })
  const text = visibleText(renderer!.toJSON())
  for (const expected of ['1.1K', 'tokens', '80%', '缓存输入', '其他输入', '输出']) {
    assert.ok(text.includes(expected), `missing ${expected} in ${text}`)
  }
  const chart = renderer!.root.find((node) => node.props.role === 'img')
  assert.match(String(chart.props['aria-label']), /近 30 天 1120 tokens，缓存命中 80%/)
})

test('a window with no measured usage says so instead of drawing a zero ring', async () => {
  await act(async () => {
    renderer = create(React.createElement(TokenUsageChart, { runs: [], windowDays: 30 }))
  })
  assert.match(visibleText(renderer!.toJSON()), /近 30 天没有模型上报的用量/)
  assert.equal(renderer!.root.findAll((node) => node.props.role === 'img').length, 0)
})
