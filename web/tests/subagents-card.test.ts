// 执行会话的子会话卡片（web/src/console/SubagentsCard.tsx）。钉住三个行为：
//   1. 列表如实渲染节点报来的实例（label/type/mode/启动时间，缺省不编造）；
//   2. 停止先过确认（destructive），确认前绝不发 stop；节点 409 的原因上屏；
//   3. run 结束后不再轮询（挂载时取一次，之后无 interval），快照保持到终局。
// 真实 Dialog 需要 DOM portal，按 fa1-dialog-a11y 的方式把 @cyber/ui stub 成
// 原生元素，confirm 的 resolve 契约用同样的形状模拟。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'

const uiStub = {
  name: 'stub-cyber-ui-subagents',
  enforce: 'pre' as const,
  resolveId(id: string) { return id === '@cyber/ui' ? '\0stub-cyber-ui-subagents' : null },
  load(id: string) {
    if (id !== '\0stub-cyber-ui-subagents') return null
    return [
      "import React from 'react'",
      "export const Button = ({ children, ...props }) => React.createElement('button', props, children)",
      "export const Badge = ({ children }) => React.createElement('span', null, children)",
      "export const Callout = ({ children }) => React.createElement('div', null, children)",
      "export const Skeleton = () => React.createElement('span', null)",
      "const ConfirmContext = React.createContext(null)",
      "export const ConfirmProvider = ({ children }) => {",
      "  const [opts, setOpts] = React.useState(null)",
      "  const resolver = React.useRef(null)",
      "  const confirm = (next = {}) => { setOpts(next); return new Promise((r) => { resolver.current = r }) }",
      "  const settle = (v) => { const r = resolver.current; setOpts(null); resolver.current = null; r && r(v) }",
      "  return React.createElement(ConfirmContext.Provider, { value: confirm }, children,",
      "    opts ? React.createElement('div', { role: 'dialog' },",
      "      React.createElement('h2', null, opts.title ?? ''),",
      "      React.createElement('p', null, opts.description ?? ''),",
      "      React.createElement('button', { onClick: () => settle(false) }, opts.cancelLabel ?? '取消'),",
      "      React.createElement('button', { onClick: () => settle(true) }, opts.confirmLabel ?? '确认')) : null)",
      "}",
      "export const useConfirm = () => {",
      "  const c = React.useContext(ConfirmContext)",
      "  if (!c) throw new Error('useConfirm must be used within a ConfirmProvider')",
      "  return c",
      "}",
    ].join('\n')
  },
}

let server: Awaited<ReturnType<typeof createTestServer>>
let SubagentsCard: React.ComponentType<{ run: any }>
let ConfirmProvider: React.ComponentType
let api: any
let ApiError: any
let renderer: ReactTestRenderer | undefined
const timers = new Map<number, () => void>()
let timerID = 0
const saved: Record<string, PropertyDescriptor | undefined> = {}
const globals = globalThis as Record<string, any>
const noop = () => {}

const INSTANCES = [
  {
    session_id: 'child-1', label: '后台侦察', type: 'researcher', mode: 'async',
    started_at: '2026-12-06T08:00:00Z', status: 'running',
  },
  { session_id: 'child-2', mode: 'fork' },
]

before(async () => {
  server = await createTestServer({
    configFile: false,
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [react(), uiStub],
    esbuild: false,
    resolve: {
      alias: [
        { find: '@', replacement: fileURLToPath(new URL('../src', import.meta.url)) },
        { find: '@cyber/theme', replacement: fileURLToPath(new URL('../packages/theme/src', import.meta.url)) },
      ],
      dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
    },
  })
  SubagentsCard = (await server.ssrLoadModule('/src/console/SubagentsCard.tsx')).SubagentsCard
  ConfirmProvider = (await server.ssrLoadModule('\0stub-cyber-ui-subagents')).ConfirmProvider
  const apiModule = await server.ssrLoadModule('/src/lib/api.ts')
  api = apiModule.api
  ApiError = apiModule.ApiError
  for (const key of ['window', 'document']) saved[key] = Object.getOwnPropertyDescriptor(globals, key)
  globals.window = {
    location: { pathname: '/p/alpha/', search: '', hash: '', origin: 'http://localhost' },
    sessionStorage: { getItem: () => null, setItem: noop },
    setInterval: (fn: () => void) => { timers.set(++timerID, fn); return timerID },
    clearInterval: (id: number) => void timers.delete(id),
    setTimeout, clearTimeout,
    addEventListener: noop, removeEventListener: noop,
  }
  globals.document = { visibilityState: 'visible', addEventListener: noop, removeEventListener: noop }
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
  timers.clear()
})

after(async () => {
  for (const key of ['window', 'document']) {
    if (saved[key]) Object.defineProperty(globals, key, saved[key])
    else Reflect.deleteProperty(globals, key)
  }
  await server.close()
})

const textOf = (children: unknown): string => {
  if (typeof children === 'string') return children
  if (Array.isArray(children)) return children.map(textOf).join('')
  return ''
}
const buttonByText = (label: string) =>
  renderer!.root.findAllByType('button').find((node) => textOf(node.props.children).trim() === label)
const buttonByLabel = (label: string) =>
  renderer!.root.findAllByType('button').find((node) => node.props['aria-label'] === label)

/** Flattened text of the whole render tree (JSON.stringify splits child arrays). */
function renderText(): string {
  const out: string[] = []
  const walk = (node: unknown) => {
    if (typeof node === 'string') { out.push(node); return }
    if (Array.isArray(node)) { node.forEach(walk); return }
    if (node && typeof node === 'object') walk((node as any).children)
  }
  walk(renderer!.toJSON())
  return out.join('')
}

test('实例如实渲染：label/mode/type/启动时间，缺省字段不编造', async () => {
  let loads = 0
  api.runSubagents = async () => { loads++; return { run_id: 'r_1', session_id: 'sess-1', instances: INSTANCES } }
  await act(async () => {
    renderer = create(React.createElement(ConfirmProvider, null,
      React.createElement(SubagentsCard, { run: { id: 'r_1', status: 'running' } })))
  })
  const text = renderText()
  assert.match(text, /后台侦察/)
  assert.match(text, /async/)
  assert.match(text, /researcher/)
  assert.match(text, /child-2/, 'an anonymous instance falls back to its session id')
  assert.doesNotMatch(text, /undefined/)
  assert.equal(loads, 1)
  // 运行中的 run 有轮询 interval。
  assert.equal(timers.size, 1)
})

test('停止先过确认；确认后才调用；节点 409 的原因上屏', async () => {
  api.runSubagents = async () => ({ run_id: 'r_1', session_id: 'sess-1', instances: INSTANCES })
  let stops: string[] = []
  api.stopRunSubagent = async (_run: string, sid: string) => {
    if (sid === 'child-1') throw new ApiError(409, '节点拒绝停止该子会话：aop: SUBAGENT_OPS_REFUSED：instance not running', 'subagent_stop_refused')
    stops.push(sid)
    return { stopped: true }
  }
  await act(async () => {
    renderer = create(React.createElement(ConfirmProvider, null,
      React.createElement(SubagentsCard, { run: { id: 'r_1', status: 'running' } })))
  })
  await act(async () => { buttonByLabel('停止子会话 后台侦察')!.props.onClick() })
  assert.deepEqual(stops, [], 'opening the confirm never stops anything')
  assert.match(renderText(), /停止子会话「后台侦察」/)
  const dialogButtons = renderer!.root.findAllByProps({ role: 'dialog' })[0].findAllByType('button')
  await act(async () => { dialogButtons.find((b) => b.props.children === '停止')!.props.onClick() })
  const text = renderText()
  assert.match(text, /SUBAGENT_OPS_REFUSED/, 'the node refusal is surfaced, not swallowed')
  assert.match(text, /后台侦察/, 'the refused row stays in the list')

  // 第二行（匿名实例）停止走通并刷新列表。
  await act(async () => { buttonByLabel('停止子会话 child-2')!.props.onClick() })
  const dialog2 = renderer!.root.findAllByProps({ role: 'dialog' })[0].findAllByType('button')
  await act(async () => { dialog2.find((b) => b.props.children === '停止')!.props.onClick() })
  assert.deepEqual(stops, ['child-2'])
})

test('run 结束后：挂载取一次快照，不再建轮询 interval', async () => {
  let loads = 0
  api.runSubagents = async () => { loads++; return { run_id: 'r_1', session_id: 'sess-1', instances: [] } }
  await act(async () => {
    renderer = create(React.createElement(ConfirmProvider, null,
      React.createElement(SubagentsCard, { run: { id: 'r_1', status: 'done' } })))
  })
  const text = renderText()
  assert.match(text, /运行已结束，不再刷新/)
  assert.match(text, /没有在跑的子会话/)
  assert.equal(loads, 1, 'a finished run fetches once, no polling')
  assert.equal(timers.size, 0, 'no interval is created after the run ends')
})
