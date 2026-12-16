// 旁路提问面板（4z）：安静入口、桌面侧板/窄屏抽屉、流式答案、停止。
//
// 失败场景（旁路裁决 ③）：旁路提问只对选中的执行会话开放，此前会话页没有
// 任何入口。这里锁住：入口是图标加角标（没有文字标签）、面板只有问答流与
// 输入框与停止、答案经 SSE 快照流式渲染、历史保留、占线 409 一行报错。
import { after, afterEach, before, beforeEach, test } from 'node:test'
import assert from 'node:assert/strict'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestInstance, type ReactTestRenderer } from 'react-test-renderer'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'

const webRoot = fileURLToPath(new URL('..', import.meta.url))
const srcDir = path.join(webRoot, 'src')

function reaches(module: string) {
  const target = path.join(srcDir, module)
  return (id: string, importer?: string) => {
    let file: string
    if (id.startsWith('@/')) file = path.join(srcDir, id.slice(2))
    else if (id.startsWith('.')) file = path.resolve(path.dirname(importer ?? path.join(webRoot, 'x')), id)
    else if (id.startsWith(webRoot)) file = id
    else if (id.startsWith('/')) file = path.join(webRoot, id)
    else return false
    return file.replace(/\.tsx?$/, '') === target
  }
}

function stub(name: string, module: string, code: string) {
  const match = module.startsWith('@') ? (id: string) => id === module : reaches(module)
  const virtual = `\0stub-${name}`
  return {
    name: `stub-${name}`,
    enforce: 'pre' as const,
    resolveId(id: string, importer?: string) { return match(id, importer) ? virtual : null },
    load(id: string) { return id === virtual ? code : null },
  }
}

const uiStub = stub('ui', '@cyber/ui', [
  "import React from 'react'",
  "export const Button = ({ children, ...props }) => React.createElement('button', props, children)",
  "export const Textarea = React.forwardRef(({ value, onChange, onKeyDown, ...props }, ref) => React.createElement('textarea', { ...props, ref, value, onChange, onKeyDown }))",
  // Sheet 桩成透传的 div：抽屉形态的类名切换在浏览器里核对，这里只锁行为。
  "export const Sheet = ({ children, onOpenChange }) => React.createElement('div', { 'data-sheet': 'true' }, children)",
  "export const SheetContent = ({ children, ...props }) => React.createElement('div', props, children)",
].join('\n'))

const themeStub = stub('theme', '@cyber/theme', "export const cn = (...args) => args.filter(Boolean).join(' ')")

// api 桩：清单、创建、取消；SSE URL 只断言字符串。
const apiStub = stub('api', 'lib/api', [
  'export const __created = []',
  'export const __cancelled = []',
  'export const __lists = []',
  'export const __ctrl = { conflict: false }',
  'export class ApiError extends Error { constructor(status, message) { super(message); this.status = status } }',
  'export const api = {',
  "  sideQuestions: async (runID) => { __lists.push(runID); return { items: __store.items, current: __store.current } },",
  "  createSideQuestion: async (runID, body) => {",
  '    __created.push({ runID, ...body })',
  '    if (__ctrl.conflict) throw new ApiError(409, "该会话已有进行中的旁路提问")',
  "    __store.current = { id: 'sq_1', run_id: runID, client_request_id: body.client_request_id, question: body.question, answer: '', status: 'running', sequence: 1, created_at: '2026-12-16T01:00:00Z', updated_at: '2026-12-16T01:00:00Z' }",
  '    return __store.current',
  '  },',
  "  cancelSideQuestion: async (runID, requestID) => { __cancelled.push({ runID, requestID }); return { cancelled: true } },",
  "  sideQuestionEventsURL: (runID, requestID) => `/p/alpha/api/runs/${runID}/side-questions/${requestID}/events`,",
  '}',
  'export const __store = { items: [], current: null }',
].join('\n'))

const hooksStub = stub('hooks', 'lib/hooks', [
  "import { useEffect, useState } from 'react'",
  // 入口角标的最小轮询替身：挂载时读一次。
  'export const usePoll = (load, ms, deps = []) => {',
  '  const [data, setData] = useState(null)',
  '  useEffect(() => { let a = true; load().then((d) => { if (a) setData(d) }).catch(() => undefined); return () => { a = false } }, deps)',
  '  return { data, reload: () => {} }',
  '}',
].join('\n'))

let server: Awaited<ReturnType<typeof createTestServer>>
let SideQuestionsEntry: React.ComponentType<any>
let SideQuestionsPanel: React.ComponentType<any>
let created: { runID: string; question: string; client_request_id: string }[]
let cancelled: { runID: string; requestID: string }[]
let lists: string[]
let ctrl: { conflict: boolean }
let store: { items: unknown[]; current: unknown | null }
let eventSources: FakeSource[]
let renderer: ReactTestRenderer | undefined
const globals = globalThis as Record<string, unknown>
const saved: Record<string, PropertyDescriptor | undefined> = {}
const noop = () => {}

/** EventSource 替身：测试手动推 snapshot 帧，记录 close。 */
class FakeSource {
  static last: FakeSource | null = null
  url: string
  closed = false
  listeners = new Map<string, ((e: { data: string; lastEventId: string }) => void)[]>()
  constructor(url: string) {
    this.url = url
    eventSources.push(this)
    FakeSource.last = this
  }
  addEventListener(name: string, fn: (e: { data: string; lastEventId: string }) => void) {
    this.listeners.set(name, [...(this.listeners.get(name) ?? []), fn])
  }
  emit(name: string, data: string, id: string) {
    for (const fn of this.listeners.get(name) ?? []) fn({ data, lastEventId: id })
  }
  close() { this.closed = true }
  set onerror(_: unknown) {}
  get readyState() { return this.closed ? 2 : 1 }
}

function installDOM() {
  for (const key of ['window', 'document', 'requestAnimationFrame', 'EventSource']) saved[key] = Object.getOwnPropertyDescriptor(globals, key)
  globals.window = {
    location: { pathname: '/p/alpha/', search: '', hash: '', origin: 'http://localhost' },
    sessionStorage: { getItem: () => null, setItem: noop },
    setInterval: () => 0, clearInterval: noop, setTimeout, clearTimeout,
    addEventListener: noop, removeEventListener: noop,
  }
  globals.document = { visibilityState: 'visible', hidden: false, addEventListener: noop, removeEventListener: noop }
  globals.requestAnimationFrame = (fn: () => void) => { fn(); return 0 }
  globals.EventSource = FakeSource
  eventSources = []
}

function restoreDOM() {
  for (const key of ['window', 'document', 'requestAnimationFrame', 'EventSource']) {
    if (saved[key]) Object.defineProperty(globals, key, saved[key] as PropertyDescriptor)
    else delete globals[key]
  }
}

before(async () => {
  server = await createTestServer({
    configFile: false,
    root: webRoot,
    plugins: [react(), uiStub, themeStub, apiStub, hooksStub],
    esbuild: false,
    resolve: {
      alias: [{ find: '@', replacement: srcDir }],
      dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
    },
  })
  const side = await server.ssrLoadModule('/src/console/SideQuestions.tsx')
  SideQuestionsEntry = side.SideQuestionsEntry
  SideQuestionsPanel = side.SideQuestionsPanel
  const api = await server.ssrLoadModule('/src/lib/api.ts')
  created = api.__created
  cancelled = api.__cancelled
  lists = api.__lists
  ctrl = api.__ctrl
  store = api.__store
  installDOM()
})

beforeEach(() => {
  created.length = 0
  cancelled.length = 0
  lists.length = 0
  ctrl.conflict = false
  store.items = []
  store.current = null
  eventSources = []
})
afterEach(async () => { await act(async () => { renderer?.unmount(); renderer = undefined }) })
after(async () => { await server?.close(); restoreDOM() })

const flush = () => act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)) })
const ownText = (node: ReactTestInstance) => node.children.filter((child): child is string => typeof child === 'string').join('')
const visible = (node: ReactTestInstance): string[] => {
  const out: string[] = []
  const walk = (n: ReactTestInstance): void => {
    const own = ownText(n)
    if (own.trim()) out.push(own)
    for (const child of n.children) if (typeof child !== 'string') walk(child)
  }
  walk(node)
  return out
}
const panel = (): ReactTestInstance => renderer!.root.findByProps({ 'data-side-questions-panel': true })
const ask = async (question: string): Promise<void> => {
  // 桌面侧板与抽屉替身各渲染一份输入框，共享同一份状态；用第一份。
  const textarea = renderer!.root.findAllByType('textarea')[0]
  await act(async () => { textarea.props.onChange({ target: { value: question } }) })
  await act(async () => { renderer!.root.findAll((n) => n.type === 'button' && visible(n).includes('提问'))[0].props.onClick(); await flush() })
}

test('入口：图标加角标（历史条数），没有文字标签', async () => {
  store.items = [{ id: 'sq_0', status: 'done' }, { id: 'sq_1', status: 'done' }]
  await act(async () => {
    renderer = create(React.createElement(SideQuestionsEntry, { runID: 'r1', open: false, onToggle: () => {} }))
  })
  const entry = renderer!.root.findByProps({ 'aria-label': '旁路提问' })
  assert.equal(entry.type, 'button', '入口是按钮')
  const text = visible(entry).join('')
  assert.ok(!text.includes('旁路'), '入口上没有文字标签')
  assert.ok(/\b2\b/.test(visible(entry).join('')), '角标是历史问答条数')
  await flush()
})

test('面板：历史保留、提问经 POST 带幂等 id、答案流式渲染、落定收编历史', async () => {
  store.items = [{ id: 'sq_0', run_id: 'r1', question: '先前的问', answer: '先前的答', status: 'done', sequence: 2, created_at: '', updated_at: '' }]
  await act(async () => { renderer = create(React.createElement(SideQuestionsPanel, { runID: 'r1', onClose: () => {} })) })
  await flush()
  assert.ok(visible(panel()).join('').includes('先前的答'), '历史问答在面板里')
  assert.equal(lists.length, 1, '打开时读一次清单')

  await ask('现在用的是哪个模型')
  assert.deepEqual(created[0], { runID: 'r1', question: '现在用的是哪个模型', client_request_id: created[0].client_request_id }, 'POST 带问题与幂等 id')
  assert.ok(created[0].client_request_id.length >= 8, '幂等 id 非空')
  assert.ok(visible(panel()).join('').includes('现在用的是哪个模型'), '问题立即在问答流里')

  // SSE 快照推答案：部分文本流式出现；落定后收进历史、输入框解锁。
  const source = FakeSource.last!
  assert.ok(source.url.includes('/side-questions/sq_1/events'), '答案经该提问的 SSE 流读取')
  await act(async () => {
    source.emit('snapshot', JSON.stringify({ ...store.current, answer: '用的是 ', sequence: 2 }), '2')
  })
  assert.ok(visible(panel()).join('').includes('用的是 '), '答案流式出现')
  await act(async () => {
    source.emit('snapshot', JSON.stringify({ ...store.current, answer: '用的是 GLM', status: 'done', sequence: 3 }), '3')
  })
  await flush()
  assert.ok(visible(panel()).join('').includes('用的是 GLM'), '完整答案在流里')
  assert.equal(source.closed, true, '落定后收流')
  assert.equal(store.items.length && visible(panel()).join('').includes('用的是 GLM'), true, '落定问答留在历史里')
  // 落定后可以再问：输入框不再是禁用态。
  assert.equal(renderer!.root.findAllByType('textarea')[0].props.disabled, false)
})

test('停止：进行中才出现，点了取消该次提问', async () => {
  await act(async () => { renderer = create(React.createElement(SideQuestionsPanel, { runID: 'r1', onClose: () => {} })) })
  assert.equal(
    renderer!.root.findAll((n) => n.type === 'button' && visible(n).includes('停止')).length,
    0,
    '没有进行中的提问就没有停止按钮',
  )
  await ask('在跑什么')
  const stop = () => renderer!.root.findAll((n) => n.type === 'button' && visible(n).includes('停止'))[0]
  assert.ok(stop(), '进行中的提问带停止')
  await act(async () => { stop().props.onClick(); await flush() })
  assert.deepEqual(cancelled, [{ runID: 'r1', requestID: 'sq_1' }], '停止走取消接口')

  // 取消的记录经快照落定为 canceled：面板显示「已停止」，不冒充答案。
  await act(async () => {
    FakeSource.last!.emit('snapshot', JSON.stringify({ id: 'sq_1', run_id: 'r1', question: '在跑什么', answer: '', status: 'canceled', sequence: 4 }), '4')
  })
  await flush()
  assert.ok(visible(panel()).join('').includes('已停止'), '取消的记录写「已停止」')
})

test('占线 409：输入框上方一行报错，不加说明段', async () => {
  ctrl.conflict = true
  await act(async () => { renderer = create(React.createElement(SideQuestionsPanel, { runID: 'r1', onClose: () => {} })) })
  await ask('另一条')
  // 桌面侧板与抽屉替身各渲染一份正文（CSS 分档显隐，浏览器核对）；断言在
  // 侧板这一份里：错误只有一行。
  const alerts = renderer!.root.findAll((n) => n.props.role === 'alert')
  assert.equal(alerts.length, 2, '侧板与抽屉各渲染一份正文')
  for (const alert of alerts) {
    assert.ok(visible(alert).join('').includes('已有提问在跑'), '占线按一句报出')
  }
  assert.ok(!visible(panel()).join('').includes('不落账本'), '界面上没有机制说明')
})
