// 三个读数件的渲染契约：工具条 32px 靠类名与 token，趋势图给读屏摘要，
// 构成图把计数与强调色分配给同一行数据。
import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let DashboardToolbar: any, RunTrendChart: any, FactCompositionChart: any
let renderer: ReactTestRenderer | undefined

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  const mod = await server.ssrLoadModule('/src/components/OverviewInsights.tsx')
  DashboardToolbar = mod.DashboardToolbar
  RunTrendChart = mod.RunTrendChart
  FactCompositionChart = mod.FactCompositionChart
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

test('the toolbar owns the compact token class and marks exactly one window', async () => {
  await act(async () => {
    renderer = create(React.createElement(DashboardToolbar, {
      windowDays: 30, onWindowChange: () => {}, onRefresh: () => {}, refreshing: false,
    }))
  })
  const root = renderer!.root
  assert.ok(root.findAll((node) => String(node.props.className ?? '').includes('zrcin-dashboard-toolbar')).length > 0)
  const pressed = root.findAll((node) => node.type === 'button' && node.props['aria-pressed'] !== undefined)
  assert.equal(pressed.length, 3)
  assert.deepEqual(pressed.map((node) => node.props['aria-pressed']), [false, true, false])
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
