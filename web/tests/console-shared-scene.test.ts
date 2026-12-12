// 共享现场的接线与行为（docs/04 §7）。失败场景：默认视图落在commander会话，
// 操作员看不到全队共用的前沿/活跃流/热事实；热度被误当成派发闸门；活跃流
// 读不到是谁派发的；下钻没有回到原有过程视图。这里锁住三块面板真按账本
// board 渲染、热度只排序、派发是一次显式调用、下钻回调真上报。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let SharedScene: React.ComponentType<any>
let renderer: ReactTestRenderer | undefined

before(async () => {
  server = await createTestServer({
    configFile: false,
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [react()],
    esbuild: false,
    resolve: {
      alias: [{ find: '@', replacement: fileURLToPath(new URL('../src', import.meta.url)) }],
      dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
    },
  })
  SharedScene = (await server.ssrLoadModule('/src/console/SharedScene.tsx')).SharedScene
})

afterEach(async () => {
  await act(async () => {
    renderer?.unmount()
    renderer = undefined
  })
})
after(async () => { await server?.close() })

const board: any = {
  generated_at: '2026-12-11T00:00:00Z',
  intents: { total: 4, pending: 2, running: 2, done: 0, parked: 0 },
  facts: { total: 2, with_evidence: 2, by_kind: {}, by_origin: {} },
  evidence: 3,
  runs: { total: 4, running: 2, done: 2, failed: 0, canceled: 0 },
  goals: { total: 0, met: 0, open: [] },
  open_intents: [],
  running_intents: [
    { id: 'in_b', title: '子域枚举', created_at: '', pulse: { run: 'r_2', idle_seconds: 48, events: 9, context_tokens: 74, context_window: 100, last_tool: 'dig' } },
    { id: 'in_a', title: '复测越权', created_at: '', pulse: { run: 'r_1', idle_seconds: 2, events: 4, context_tokens: 68, context_window: 100, last_text: '收到 302' } },
  ],
  recent_facts: [],
  done_intents: [],
  frontier: [
    { id: 'in_x', title: '冷意图', ready: true, heat: { score: 0.3 } },
    { id: 'in_y', title: '热意图', ready: true, heat: { score: 0.91 }, woken_by: ['f_k'], shared_premise: ['in_g'], independent: true },
  ],
  hot_facts: [
    { id: 'f_k', kind: 'vuln', title: '导出绕过', score: 0.83, consumers: 0, unconsumed: true },
    { id: 'f_m', kind: 'cred', title: '账号复用', score: 0.71, consumers: 1, unconsumed: false },
  ],
  decider: {},
}
const runs: any[] = [
  { id: 'r_1', intent_id: 'in_a', node: 'local', status: 'running', started_at: '', events: 4, declared_facts: 2, dispatched_by: 'in_peer' },
  { id: 'r_2', intent_id: 'in_b', node: 'local', status: 'running', started_at: '', events: 9, declared_facts: 1, dispatched_by: 'cmd' },
]

async function mount(props: Record<string, unknown> = {}): Promise<void> {
  await act(async () => {
    renderer = create(
      React.createElement(SharedScene, {
        board,
        runs,
        onOpenIntent: () => {},
        onOpenRun: () => {},
        onDispatch: () => {},
        ...props,
      }),
    )
  })
}
const html = () => JSON.stringify(renderer!.toJSON())
const byLabel = (label: string): any => renderer!.root.findAll((n) => n.props?.['aria-label'] === label)[0]
const byTitle = (title: string): any => renderer!.root.findAll((n) => n.props?.title === title)[0]

test('三块面板按账本 board 渲染，frontier 按热度降序', async () => {
  await mount()
  const text = html()
  assert.ok(text.includes('① 意图流 · 待领活'))
  assert.ok(text.includes('② 活跃流 · 在跑'))
  assert.ok(text.includes('③ 热事实 · 供料'))
  assert.ok(text.includes('热意图') && text.includes('冷意图'))
  // 热 0.91 的 in_y 排在冷 0.3 的 in_x 前面。
  assert.ok(text.indexOf('热意图') < text.indexOf('冷意图'), 'frontier 未按热度降序')
  // 唤醒/共享前提/可并行标记来自 frontier 字段，不是硬编码。
  assert.ok(text.includes('被新事实唤醒 1'), 'woken_by 标记缺失')
  assert.ok(text.includes('共享前提 1'), 'shared_premise 标记缺失')
  assert.ok(text.includes('可并行'), 'independent 标记缺失')
})

test('热度只解释不拦截：派发是一次显式回调，回执原样显示', async () => {
  let dispatched = ''
  await mount({ onDispatch: (id: string) => { dispatched = id }, dispatchNote: '已派发：r_9' })
  const btn = byLabel('派发意图 in_y')
  assert.ok(btn, '派发按钮缺失')
  await act(async () => { btn.props.onClick() })
  assert.equal(dispatched, 'in_y', '点击派发没有走回调')
  assert.ok(html().includes('已派发：r_9'), '派发回执没显示')
})

test('派发进行中按钮禁用，避免重复起 run', async () => {
  await mount({ dispatchingID: 'in_y' })
  assert.equal(byLabel('派发意图 in_y').props.disabled, true)
  assert.equal(byLabel('派发意图 in_x').props.disabled, true)
})

test('活跃流显示派发来源与最近动作，点行下钻到 run', async () => {
  let opened = ''
  await mount({ onOpenRun: (id: string) => { opened = id } })
  const text = html()
  assert.ok(text.includes('in_peer'), 'dispatched_by 没有显示')
  assert.ok(text.includes('cmd'), 'commander派发来源没有显示')
  assert.ok(text.includes('dig'), 'last_tool 没有显示')
  assert.ok(text.includes('收到 302'), 'last_text 没有显示')
  // JSX 把 `静默 {n}s` 拆成多个文本节点，锁标签在每条活跃流上都出现。
  const idleSpans = renderer!.root.findAll((n) => Array.isArray(n.children) && n.children.includes('静默 '))
  assert.equal(idleSpans.length, 2, '每条活跃流都应显示静默时长')
  const row = byTitle('r_1')
  assert.ok(row, '活跃流行缺失')
  await act(async () => { row.props.onClick() })
  assert.equal(opened, 'r_1', '点活跃流没有下钻到 run')
})

test('热事实未消费优先标记', async () => {
  await mount()
  const text = html()
  assert.ok(text.includes('无消费者'), 'unconsumed 标记缺失')
  assert.ok(text.includes('1 条意图'), 'consumers 标记缺失')
})

test('没有数据时给出空态而不是空白', async () => {
  await act(async () => {
    renderer = create(React.createElement(SharedScene, { board: undefined, runs: [], onOpenIntent: () => {}, onOpenRun: () => {}, onDispatch: () => {} }))
  })
  const text = html()
  assert.ok(text.includes('没有待领活的意图'))
  assert.ok(text.includes('没有正在跑的 run'))
  assert.ok(text.includes('没有可提示的热事实'))
})

// 源码级：ConsoleView 的装配不能回退到commander默认、不能绕过 runIntent、
// 不能丢掉原有过程视图；board 来自外壳 prop，本页不自拉（一次轮询一个拥有者）。
test('ConsoleView 接线：默认共享现场、board 走外壳 prop、派发走 runIntent、过程视图保留', () => {
  const src = readFileSync(fileURLToPath(new URL('../src/console/ConsoleView.tsx', import.meta.url)), 'utf8')
  assert.match(src, /useSessionState<Selection>\('console\.selection', \{ kind: 'shared' \}\)/)
  assert.doesNotMatch(src, /api\.board\b/, 'board 由外壳轮询，本页不自拉')
  assert.match(src, /onBoardReload\?\.\(\)/, '派发后经外壳刷新 board')
  assert.match(src, /api\.runIntent\(intentID\)/)
  assert.match(src, /<SharedScene[\s\S]{0,400}onDispatch=/)
  assert.match(src, /<ProcessView process=\{process\}/)
})

// 复现（2026-12-11）：共享现场卡片有两行（标题 + 前沿/活跃流/热事实），commander
// 卡片的第二行却按「有草案或有回合」条件渲染。空项目下没有草案也没有回合，
// commander塌成一行，比共享现场矮一截，看着像被压窄。第二行改为常在，并给一句
// 固定说明，两张入口卡片始终等高。
test('commander卡片的第二行常在：没有草案和回合时也和共享现场同高', () => {
  const src = readFileSync(fileURLToPath(new URL('../src/console/ConsoleView.tsx', import.meta.url)), 'utf8')
  const commander = /<span className="text-ui font-medium text-ink-1">commander<\/span>[\s\S]{0,600}?<\/button>/.exec(src)
  assert.ok(commander, 'commander卡片可定位')
  // 两张卡片用同一行样式（mt-0.5 + meta），高度才一致。
  assert.match(commander![0], /<div className="mt-0.5 text-meta text-ink-3">/)
  // 第二行不再是条件渲染，且有空项目下的固定说明。
  assert.doesNotMatch(commander![0], /shownDrafts\.length > 0 \|\| rounds\.length > 0/)
  assert.match(commander![0], /助手会话 · 可对话/)
})
