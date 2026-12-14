// 运行态势页的渲染契约。脚手架照 report-page：vite SSR 加载真实视图，mock api
// 后用 react-test-renderer 断言。
// - 计数条读 board；没上报的数字显示「未知」，不显示 0。
// - HUD 框架类名存在（本页面板变体），面板标题形如「01 / 名称」。
// - 运行中的意图带标识色（--zrcin-actor token 引用铺到色条/圆点/占用条）与脉冲。
// - 前沿按字段如实显示（就绪/受阻/前提变化），语义徽标不被标识色盖掉。
// - 变更流与用量各自就地报错；画布拿不到 getContext 时给「画面不可用」，数据面板照常。
// - 全屏：页头按钮或 F 进入应用内全屏，Esc 退出。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import { readFile } from 'node:fs/promises'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { installFormElementShim } from './helpers/dom.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let Situation: React.ComponentType<any>
let api: any
const storage = new Map<string, string>()

function renderedText(node: any): string {
  if (typeof node === 'string') return node
  return ((node?.children ?? []) as any[]).map(renderedText).join('')
}

const BOARD = {
  generated_at: '2026-12-09T10:00:00Z',
  intents: { total: 8, pending: 2, running: 1, done: 4, parked: 1 },
  facts: { total: 12, with_evidence: 5, by_kind: {}, by_origin: {} },
  evidence: 5,
  runs: { total: 9, running: 1, done: 6, failed: 1, canceled: 1 },
  goals: { total: 1, met: 0, open: [] },
  open_intents: [],
  running_intents: [
    {
      id: 'in_run_1',
      title: '测绘边界主机',
      created_at: '2026-12-09T09:00:00Z',
      pulse: {
        run: 'r_1', started_at: '2026-12-09T09:00:00Z', idle_seconds: 42, events: 12,
        context_tokens: 20000, context_window: 100000, last_tool: 'http',
      },
    },
  ],
  recent_facts: [
    { id: 'f_1', intent_id: 'in_run_1', title: '边界主机 10.0.0.5 开放 443', kind: 'host', created_at: '2026-12-09T09:30:00Z' },
  ],
  done_intents: ['in_done_1', 'in_done_2'],
  frontier: [
    { id: 'in_run_1', title: '测绘边界主机', ready: true, premise_changed: ['f_9'] },
    { id: 'in_blk', title: '复核访问控制结论', ready: false, blocked_on: ['f_missing'] },
  ],
  decider: {
    enabled: true, rounds: 7, tokens_total: 0, stalled: 0,
    context_tokens: 20000, context_window: 100000, heartbeat_seconds: 15,
  },
}

before(async () => {
  installFormElementShim()
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  Situation = (await server.ssrLoadModule('/src/views/SituationLedger.tsx')).Situation
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api

  // 画布在 react-test-renderer 里没有 2D 上下文：页面必须落到「画面不可用」，
  // 数据面板照常。reduced-motion 返回 true，双保险挡住动画循环。
  Object.defineProperty(globalThis, 'requestAnimationFrame', { configurable: true, value: (cb: (t: number) => void) => { cb(0); return 0 } })
  Object.defineProperty(globalThis, 'cancelAnimationFrame', { configurable: true, value: () => {} })
  Object.defineProperty(globalThis, 'matchMedia', {
    configurable: true,
    value: (query: string) => ({ matches: query.includes('prefers-reduced-motion'), media: query, addEventListener() {}, removeEventListener() {} }),
  })
  const listeners = new Map<string, Set<(event?: unknown) => void>>()
  const applyURL = (url: string) => {
    const next = new URL(url, 'http://console.test')
    window.location.pathname = next.pathname
    window.location.search = next.search
    window.location.hash = next.hash
  }
  Object.defineProperty(globalThis, 'window', { configurable: true, value: {
    location: { pathname: '/p/fixture/', search: '', hash: '', origin: 'http://console.test' },
    history: { pushState(_s: unknown, _t: string, url: string) { applyURL(url) }, replaceState(_s: unknown, _t: string, url: string) { applyURL(url) } },
    sessionStorage: { getItem: (key: string) => storage.get(key) ?? null, setItem: (key: string, value: string) => storage.set(key, value) },
    setTimeout, clearTimeout, setInterval, clearInterval,
    addEventListener(type: string, fn: (event?: unknown) => void) {
      const set = listeners.get(type) ?? new Set<(event?: unknown) => void>()
      set.add(fn)
      listeners.set(type, set)
    },
    removeEventListener(type: string, fn: (event?: unknown) => void) { listeners.get(type)?.delete(fn) },
    dispatchEvent(event: { type: string }) { for (const fn of listeners.get(event.type) ?? []) fn(event); return true },
  }})
  Object.defineProperty(globalThis, 'document', { configurable: true, value: {
    visibilityState: 'visible', addEventListener() {}, removeEventListener() {},
  }})
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
  storage.clear()
})

after(async () => {
  const descriptor = Object.getOwnPropertyDescriptor(globalThis, 'window')
  if (descriptor && 'configurable' in descriptor) {
    Object.defineProperty(globalThis, 'window', { configurable: true, value: undefined })
    Reflect.deleteProperty(globalThis, 'window')
  }
  await server.close()
})

function mockApi() {
  api.changes = async () => ({
    changes: [
      { seq: 4, kind: 'fact', id: 'f_1', at: '2026-12-09T09:30:00Z', operation: 'create' },
      { seq: 5, kind: 'intent', id: 'in_new', at: '2026-12-09T09:31:00Z', operation: 'update', value: { status: 'pending' } },
      { seq: 6, kind: 'goal', id: 'g_1', at: '2026-12-09T09:32:00Z', operation: 'create' },
    ],
    next_cursor: '',
    has_more: false,
    high_watermark: { epoch: 'e', seq: 6 },
    pending: 0,
  })
  api.usageBreakdown = async () => ({
    commander: { total: 100 },
    executor_total: { total: 500 },
    all: { total: 600 },
  })
}

async function mount(board: unknown = BOARD) {
  mockApi()
  await act(async () => {
    renderer = create(React.createElement(Situation, { board: board as any }))
  })
  await act(async () => {})
}

// ---- 计数与未知 ----

test('计数条读 board：待派发/运行中/完成/已停放、事实/线索/证据、运行', async () => {
  await mount()
  const text = renderedText(renderer!.toJSON())
  assert.ok(text.includes('运行态势'), '页面标题在')
  assert.ok(text.includes('待派发'), '待派发计数在')
  assert.ok(text.includes('运行中1'), `运行中计数是 1：${text.slice(0, 600)}`)
  assert.ok(text.includes('线索'), '线索计数在')
  assert.ok(text.includes('未知'), '没上报的数字显示未知（facts.notes 缺省）')
})

test('线索没上报时是未知而不是 0', async () => {
  await mount()
  const tiles = renderer!.root.findAll((n) => typeof n.props?.['data-testid'] !== 'string' && renderedText(n) === '未知')
  assert.ok(tiles.length >= 1, '未知出现在计数条上')
})

// ---- commander与运行中的意图 ----

test('commander卡显示轮次、上下文占用与心跳间隔', async () => {
  await mount()
  const text = renderedText(renderer!.toJSON())
  assert.ok(text.includes('第 7 轮'), `轮次在：${text.slice(0, 800)}`)
  assert.ok(text.includes('20%'), '上下文占用 20000/100000 = 20%')
  assert.ok(text.includes('15s'), '心跳间隔 15s')
})

test('运行中的意图带标识色与脉冲：空闲、当前工具、未完成工具调用', async () => {
  await mount()
  const rows = renderer!.root.findAll((n) => n.props?.['data-testid'] === 'situation-running-intent')
  assert.equal(rows.length, 1, '一条运行中的意图')
  const text = renderedText(rows[0])
  assert.ok(text.includes('测绘边界主机'), '标题在')
  assert.ok(text.includes('空闲 42s'), `空闲秒数来自脉冲：${text}`)
  assert.ok(text.includes('当前工具 http'), '当前工具来自脉冲')
  assert.ok(text.includes('未完成工具调用'), '未完成工具调用标签在')
  assert.ok(text.includes('未知'), 'guard 没上报的未完成工具调用是未知')
  // 标识色经由 --zrcin-actor CSS 变量（token 引用）铺到卡片：左缘 2px 色条、
  // 圆点与占用条都消费它，分配复用 flow.ts 按意图 ID 的稳定散列。
  assert.match(
    String(rows[0].props.style?.['--zrcin-actor']),
    /^var\(--actor-[1-8]\)$/,
    `行 style 携带 --actor-N 引用：${String(rows[0].props.style?.['--zrcin-actor'])}`,
  )
  const dot = rows[0].findAll((n: any) => typeof n.props?.className === 'string' && n.props.className.includes('zrcin-actor-dot'))
  assert.equal(dot.length, 1, '意图名左侧的标识色圆点在')
  const edge = String(rows[0].props.className).includes('zrcin-actor-edge')
  assert.ok(edge, '卡片左缘有 2px 标识色条')
  const meter = rows[0].findAll((n: any) => typeof n.props?.fill === 'string' && n.props.fill.startsWith('var(--actor-'))
  assert.equal(meter.length, 1, '上下文占用条用该意图的标识色')
})

// ---- 前沿 / 最近事实 / 完成 ----

test('前沿按字段如实显示：就绪、受阻、前提变化', async () => {
  await mount()
  const text = renderedText(renderer!.root.findByProps({ 'data-testid': 'situation-frontier' }))
  assert.ok(text.includes('就绪'), 'ready 意图显示就绪')
  assert.ok(text.includes('受阻'), '未就绪意图显示受阻')
  assert.ok(text.includes('前提变化'), 'premise_changed 非空显示前提变化')
})

test('最近事实与完成的意图', async () => {
  await mount()
  const facts = renderedText(renderer!.root.findByProps({ 'data-testid': 'situation-recent-facts' }))
  assert.ok(facts.includes('边界主机 10.0.0.5 开放 443'), '事实标题在')
  assert.ok(facts.includes('host'), '事实类型在')
  const done = renderedText(renderer!.root.findByProps({ 'data-testid': 'situation-done' }))
  assert.ok(done.includes('2'), '完成计数 2')
  assert.ok(done.includes('in_done_1') && done.includes('in_done_2'), '完成的意图 id 在列表上')
})

// ---- 变更流与用量 ----

test('账本变更流列出真实变更行，未点名的类型也在流里可见', async () => {
  await mount()
  const panel = renderedText(renderer!.root.findByProps({ 'data-testid': 'situation-changes' }))
  assert.ok(panel.includes('f_1'), '事实变更行在')
  assert.ok(panel.includes('in_new'), '意图变更行在')
  assert.ok(panel.includes('goal'), '复核/目标等未点名类型在变更流里可见（只是不进画布）')
})

test('用量按花费方拆分，缺省桶显示 — 不是 0', async () => {
  await mount()
  const panel = renderedText(renderer!.root.findByProps({ 'data-testid': 'situation-usage' }))
  assert.ok(panel.includes('commander'), 'commander桶在')
  assert.ok(panel.includes('100'), 'commander tokens 100')
  assert.ok(panel.includes('裁判 JEV'), '裁判桶标签在')
  assert.ok(panel.includes('—'), '没上报的桶显示 —')
  assert.ok(panel.includes('600'), '合计 600')
})

// ---- 画布不可用 ----

test('画布拿不到 getContext 时显示画面不可用，数据面板照常', async () => {
  await mount()
  const unavailable = renderer!.root.findAll((n) => n.props?.['data-testid'] === 'situation-stage-unavailable')
  assert.equal(unavailable.length, 1, '画面不可用提示在')
  assert.ok(renderedText(unavailable[0]).includes('画面不可用'))
  assert.ok(renderer!.root.findByProps({ 'data-testid': 'situation-running' }), '数据面板不受影响')
})

// ---- 全屏 ----

test('页头按钮进入应用内全屏，Esc 退出', async () => {
  await mount()
  const enter = renderer!.root.findAllByType('button').find((n) => n.props['data-testid'] === 'situation-fullscreen')
  assert.ok(enter, '页头有全屏按钮')
  await act(async () => { enter!.props.onClick() })
  assert.ok(renderer!.root.findAll((n) => n.props?.['data-testid'] === 'situation-immersive').length === 1, '全屏覆盖层出现')
  await act(async () => { window.dispatchEvent({ type: 'keydown', key: 'Escape' }) })
  assert.ok(renderer!.root.findAll((n) => n.props?.['data-testid'] === 'situation-immersive').length === 0, 'Esc 退出全屏')
})

test('F 键进入全屏，再按 F 退出', async () => {
  await mount()
  await act(async () => { window.dispatchEvent({ type: 'keydown', key: 'f' }) })
  assert.ok(renderer!.root.findAll((n) => n.props?.['data-testid'] === 'situation-immersive').length === 1, 'F 进入全屏')
  await act(async () => { window.dispatchEvent({ type: 'keydown', key: 'F' }) })
  assert.ok(renderer!.root.findAll((n) => n.props?.['data-testid'] === 'situation-immersive').length === 0, '再按 F 退出')
})

// ---- 空项目 ----

test('空项目：计数为零、面板给空态，不造数据', async () => {
  const empty = {
    generated_at: '2026-12-09T10:00:00Z',
    intents: { total: 0, pending: 0, running: 0, done: 0, parked: 0 },
    facts: { total: 0, with_evidence: 0, by_kind: {}, by_origin: {} },
    evidence: 0,
    runs: { total: 0, running: 0, done: 0, failed: 0, canceled: 0 },
    goals: { total: 0, met: 0, open: [] },
    open_intents: [], running_intents: [], recent_facts: [], done_intents: [], frontier: [],
    decider: { enabled: false, rounds: 0, tokens_total: 0, stalled: 0 },
  }
  mockApi()
  api.changes = async () => ({ changes: [], next_cursor: '', has_more: false, high_watermark: { epoch: 'e', seq: 0 }, pending: 0 })
  await act(async () => { renderer = create(React.createElement(Situation, { board: empty as any })) })
  await act(async () => {})
  const text = renderedText(renderer!.toJSON())
  assert.ok(text.includes('没有运行中的意图'), '运行面板空态')
  assert.ok(text.includes('前沿为空'), '前沿空态')
  assert.ok(text.includes('账本还没有变更'), '变更流空态')
  assert.ok(text.includes('没有完成的意图'), '完成面板空态')
})

// ---- 数据源错误 ----

test('变更流读取失败就地报错，画布与其它面板照常', async () => {
  mockApi()
  api.changes = async () => { throw new Error('账本读取失败') }
  await act(async () => { renderer = create(React.createElement(Situation, { board: BOARD as any })) })
  await act(async () => {})
  const panel = renderer!.root.findByProps({ 'data-testid': 'situation-changes' })
  assert.ok(renderedText(panel).includes('账本读取失败'), '错误原因就地显示')
  assert.ok(renderer!.root.findByProps({ 'data-testid': 'situation-usage' }), '用量面板照常')
})

// ---- HUD 框架与空态 ----

test('面板走本页 HUD 框架：细线类名存在，标题骑边等宽', async () => {
  await mount()
  const hud = renderer!.root.findAll(
    (n: any) => typeof n.props?.className === 'string' && n.props.className.includes('zrcin-hud'),
  )
  assert.ok(hud.length >= 6, `HUD 面板不少于六个，得到 ${hud.length}`)
  const titles = renderer!.root.findAll(
    (n: any) => typeof n.props?.className === 'string' && n.props.className.includes('zrcin-hud-title'),
  )
  assert.ok(titles.length >= 6, '每个面板有骑边标题')
  const titleText = renderedText(titles[0])
  assert.ok(/^\d{2} \/ /.test(titleText), `标题形如「01 / 名称」：${titleText}`)
  assert.ok(!String(hud[0].props.className).includes('zrcin-panel'), '不再用全局 Panel 的 zrcin-panel 配方')
})

test('变更流里的意图行带标识色，非意图行保持灰阶', async () => {
  await mount()
  const panel = renderer!.root.findByProps({ 'data-testid': 'situation-changes' })
  const dotted = panel.findAll(
    (n: any) => typeof n.props?.className === 'string' && n.props.className.includes('zrcin-actor-dot'),
  )
  assert.equal(dotted.length, 1, '只有 intent 变更行有标识色点')
  assert.match(String(dotted[0].props.style?.['--zrcin-actor']), /^var\(--actor-[1-8]\)$/)
  const text = renderedText(panel)
  assert.ok(text.includes('fact') && text.includes('goal'), 'fact/goal 行照常显示（无归属即灰阶）')
})

test('前沿行带标识色圆点，语义判定仍是语义徽标', async () => {
  await mount()
  const panel = renderer!.root.findByProps({ 'data-testid': 'situation-frontier' })
  const dotted = panel.findAll(
    (n: any) => typeof n.props?.className === 'string' && n.props.className.includes('zrcin-actor-dot'),
  )
  assert.equal(dotted.length, 2, '两条前沿行各一个标识色点')
  const text = renderedText(panel)
  assert.ok(text.includes('就绪') && text.includes('受阻') && text.includes('前提变化'), '语义徽标保留')
})

test('无运行中且无待派发时画布底部显示空态文案', async () => {
  const empty = {
    ...BOARD,
    running_intents: [],
    frontier: [],
    open_intents: [],
  }
  mockApi()
  await act(async () => { renderer = create(React.createElement(Situation, { board: empty as any })) })
  await act(async () => {})
  const stagePanel = renderer!.root.findByProps({ 'data-testid': 'situation-stage-panel' })
  assert.ok(renderedText(stagePanel).includes('没有进行中的意图'), '画布底部的空态文案在')
})

// ---- 画布兜底色契约 ----

test('situation/palette.ts 的兜底色与 app.css 的 dark 令牌同值', async () => {
  // UI DESIGN.md §11.4：画布兜底「与 dark 令牌同值」。三个副本（app.css、
  // graph/palette.ts、situation/palette.ts）里这一份没有测试钉住就会漂移。
  const { STAGE } = await server.ssrLoadModule('/src/situation/palette.ts')
  const css = await readFile(fileURLToPath(new URL('../src/app.css', import.meta.url)), 'utf8')
  const dark = /\.dark \{([\s\S]*?)\n\}/.exec(css)?.[1] ?? ''
  assert.ok(dark, '.dark 块可解析')
  const token = (name: string) => new RegExp(`${name}:\\s*(#[0-9a-fA-F]{6})\\s*;`).exec(dark)?.[1] ?? null
  const roles: Record<string, string> = {
    background: '--background', surface: '--card', hairline: '--hairline',
    ink: '--ink-1', ink2: '--ink-2', ink3: '--ink-3',
    primary: '--primary', success: '--success', info: '--info',
  }
  for (const [key, name] of Object.entries(roles)) {
    assert.equal(STAGE[key], token(name), `STAGE.${key} 应与 ${name} 同值`)
  }
  for (let i = 1; i <= 8; i += 1) {
    assert.equal(STAGE[`actor${i}`], token(`--actor-${i}`), `STAGE.actor${i} 应与 --actor-${i} 同值`)
  }
})
