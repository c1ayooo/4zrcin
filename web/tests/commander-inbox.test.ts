// 操作员待办（operator inbox）的位置：概览不再显示，决策页第二个 tab 渲染。
// 收件箱原位时，rail 徽标、卡片与入口共享同一次读取；搬走块却留下徽标，或让
// 概览再渲染一份，都会重新出现两处不一致的入口，所以这里钉结构而不是像素。
//
// 漏洞日历的置顶同理：它从趋势板与目标之间移到内容区第一位（控制条之后），
// 顺序再次被调回去时这条断言会失败。
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const read = (rel: string) =>
  readFile(fileURLToPath(new URL(`../src/${rel}`, import.meta.url)), 'utf8')

test('决策页把「待你处理」收成第二个 tab', async () => {
  const view = await read('views/CommanderView.tsx')
  assert.match(
    view,
    /export type CommanderTab = 'decisions' \| 'inbox' \| 'memory' \| 'approvals'/,
    'tab 联合类型包含 inbox',
  )
  assert.match(view, /\{ id: 'inbox', label: '待你处理' \}/, 'tab 条里出现「待你处理」')
  assert.match(view, /tab === 'inbox'[\s\S]{0,200}<CommanderInbox/, 'inbox tab 渲染收件箱页')
})

test('待办块只由决策 tab 渲染，概览不再有', async () => {
  const overview = await read('views/Overview.tsx')
  assert.doesNotMatch(overview, /OperatorInboxCard|overview-pending/, '概览不再渲染待办卡')
  const inbox = await read('views/CommanderInbox.tsx')
  assert.match(inbox, /<OperatorInboxCard/, '收件箱页渲染同一张卡')
  assert.match(inbox, /data-testid="commander-pending"/, '收件箱页保留待办状态钩子')
})

test('概览页把漏洞日历排在状态与趋势之前', async () => {
  const overview = await read('views/Overview.tsx')
  const toolbar = overview.indexOf('<DashboardToolbar')
  const calendar = overview.indexOf('<VulnCalendar')
  const status = overview.indexOf('<ProjectStatusSection')
  const insights = overview.indexOf('<InsightFocusBoard')
  assert.ok(toolbar >= 0, '控制条仍在')
  assert.ok(calendar > toolbar, '日历紧随控制条')
  assert.ok(status > calendar, '日历在项目状态之前')
  assert.ok(insights > calendar, '日历在趋势板之前')
})

test('rail 徽标跟着待办块走到决策', async () => {
  const shell = await read('views/GraphView.tsx')
  assert.match(
    shell,
    /badge=\{item\.id === 'commander' \? badge\?\.text : undefined\}/,
    '决策 rail 项承载待办徽标',
  )
  assert.doesNotMatch(shell, /item\.id === 'overview' \? badge/, '概览 rail 项不再挂徽标')
})
