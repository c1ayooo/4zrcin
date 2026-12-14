// Hub 会话 tab 与 Hub 状态条（web/src/views/HubSessions.tsx / HubCard.tsx）。
// 钉住五个对操作员有意义的行为：
//   1. 归属如实：账本认得的会话标出意图与运行，认不得的标「未知归属」；
//   2. 删除先过确认（destructive），确认前绝不发 DELETE；
//   3. 守卫 409（session_run_running）把服务端原因上屏，不静默吞掉；
//   4. Hub 令牌只在操作员点入口时才向服务端要——挂载不发请求；
//   5. Hub 本地 provider 状态不冒充节点/4zrcin 的实际模型可用性。
// 真实 Dialog/Popover 需要 DOM portal，所以按 fa1-dialog-a11y 的方式把
// @cyber/ui stub 成原生元素，Confirm/Popover 的契约用同样的 props 形状模拟。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'

const without = (props: Record<string, unknown>, keys: string[]) => {
  const out = { ...props }
  for (const k of keys) delete out[k]
  return out
}

// Confirm/Popover 走原生元素：confirm 的 resolve 契约与 ConfirmProvider 一致
//（返回 Promise<boolean>），Popover 直渲染内容（触发器按钮自己可点）。
const uiStub = {
  name: 'stub-cyber-ui-hub',
  enforce: 'pre' as const,
  resolveId(id: string) { return id === '@cyber/ui' ? '\0stub-cyber-ui-hub' : null },
  load(id: string) {
    if (id !== '\0stub-cyber-ui-hub') return null
    return [
      "import React from 'react'",
      "const without = (props, keys) => { const out = { ...props }; for (const k of keys) delete out[k]; return out }",
      "const DIALOG_ONLY = ['asChild', 'align', 'side', 'sideOffset', 'onOpenAutoFocus', 'onCloseAutoFocus', 'onEscapeKeyDown', 'onPointerDownOutside', 'onInteractOutside', 'forceMount']",
      "export const Button = ({ children, ...props }) => React.createElement('button', props, children)",
      // <Page> 的登出按钮读 buttonVariants 生成类名；stub 只需要给出合法的 class 字符串。
      "export const buttonVariants = (_opts) => ''",
      "export const Badge = ({ children }) => React.createElement('span', null, children)",
      "export const Callout = ({ children }) => React.createElement('div', null, children)",
      "export const Chip = ({ children, ...props }) => React.createElement('button', props, children)",
      "export const EmptyState = ({ title, description }) => React.createElement('div', null, React.createElement('div', null, title), description ? React.createElement('div', null, description) : null)",
      "export const Skeleton = () => React.createElement('span', null)",
      "export const SkeletonList = ({ count }) => React.createElement('div', null, Array.from({ length: count ?? 3 }, (_, i) => React.createElement('span', { key: i })))",
      "export const StatusIndicator = ({ label, status }) => React.createElement('span', { 'data-status': status }, label)",
      "export const Popover = ({ children }) => React.createElement('div', null, children)",
      "export const PopoverTrigger = ({ children, ...props }) => React.createElement('div', without(props, DIALOG_ONLY), children)",
      "export const PopoverContent = ({ children, ...props }) => React.createElement('div', without(props, DIALOG_ONLY), children)",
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
let HubSessions: React.ComponentType
let HubCard: React.ComponentType
let ConfirmProvider: React.ComponentType
let api: any
let ApiError: any
let renderer: ReactTestRenderer | undefined
const timers = new Map<number, () => void>()
let timerID = 0
const saved: Record<string, PropertyDescriptor | undefined> = {}
const globals = globalThis as Record<string, any>
let opened: string[] = []
let sessionCalls: any[] = []
const noop = () => {}

const SESSIONS = [
  {
    id: 'sess-1', state: 'open', node_id: 'local', title: '侦察', agent_name: 'cyber-scan',
    attribution: 'project', running: true,
    runs: [{ run_id: 'r_1', intent_id: 'in_1', status: 'running' }],
  },
  {
    id: 'sess-other', state: 'closed', node_id: 'lab', title: '别人项目的',
    attribution: 'unknown', running: false, runs: [],
  },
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
  HubSessions = (await server.ssrLoadModule('/src/views/HubSessions.tsx')).HubSessions
  HubCard = (await server.ssrLoadModule('/src/views/HubCard.tsx')).HubCard
  ConfirmProvider = (await server.ssrLoadModule('\0stub-cyber-ui-hub')).ConfirmProvider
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
    open: (url: string) => { opened.push(url); return null },
  }
  globals.document = { visibilityState: 'visible', addEventListener: noop, removeEventListener: noop }
  api.hubSessions = async (params: any) => { sessionCalls.push(params); return { sessions: SESSIONS } }
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
  timers.clear()
  sessionCalls = []
  opened = []
})

after(async () => {
  for (const key of ['window', 'document']) {
    if (saved[key]) Object.defineProperty(globals, key, saved[key])
    else Reflect.deleteProperty(globals, key)
  }
  await server.close()
})

// Every test stubs its own roster: leftover stubs from a previous test would
// leak their closures into the next one.
function stubRoster(sessions: unknown = SESSIONS, nextCursor = '') {
  api.hubSessions = async (params: any) => { sessionCalls.push(params); return { sessions, next_cursor: nextCursor } }
}

const buttonByLabel = (label: string) => 
  renderer!.root.findAllByType('button').find((node) => node.props['aria-label'] === label)
// Button children are icon + text (an array); match on the flattened text.
const textOf = (children: unknown): string => {
  if (typeof children === 'string') return children
  if (Array.isArray(children)) return children.map(textOf).join('')
  return ''
}
const buttonByText = (label: string) =>
  renderer!.root.findAllByType('button').find((node) => textOf(node.props.children).trim() === label)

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

test('归属如实：账本认得的会话标出意图与运行，认不得的标未知归属', async () => {
  stubRoster()
  await act(async () => {
    renderer = create(React.createElement(ConfirmProvider, null, React.createElement(HubSessions)))
  })
  const text = renderText()
  assert.match(text, /意图 in_1 · run r_1 · 运行中/)
  assert.match(text, /未知归属/)
  assert.match(text, /别人项目的/)
  // 首屏不带「含已关闭」：请求里的开关是关着的。
  assert.equal(sessionCalls[0]?.include_closed, false)
})

test('删除先过确认，确认前绝不发 DELETE；确认后调用并刷新', async () => {
  let deletes: string[] = []
  api.deleteHubSession = async (id: string) => { deletes.push(id); return { deleted: true, session_id: id } }
  let listLoads = 0
  api.hubSessions = async (params: any) => {
    sessionCalls.push(params)
    listLoads++
    return { sessions: deletes.length === 0 ? SESSIONS : SESSIONS.filter((s) => s.id !== 'sess-1') }
  }
  await act(async () => { renderer = create(React.createElement(ConfirmProvider, null, React.createElement(HubSessions))) })
  const del = buttonByLabel('删除会话 侦察')
  assert.ok(del, 'each row carries a labelled delete button')
  await act(async () => { del.props.onClick() })
  assert.equal(deletes.length, 0, 'opening the confirm never deletes')
  assert.match(JSON.stringify(renderer!.toJSON()), /删除 Hub 上的会话「侦察」/)
  // 确认按钮是 confirmLabel「删除」：对话框里有两颗按钮，取描述后的那颗。
  const dialogButtons = renderer!.root.findAllByProps({ role: 'dialog' })[0].findAllByType('button')
  const confirmButton = dialogButtons.find((b) => b.props.children === '删除')!
  await act(async () => { confirmButton.props.onClick() })
  assert.deepEqual(deletes, ['sess-1'])
  assert.ok(listLoads >= 2, 'a successful delete refreshes the roster')
  assert.doesNotMatch(JSON.stringify(renderer!.toJSON()), /侦察/)
})

test('守卫 409 把服务端原因上屏，而不是当作删除成功', async () => {
  stubRoster()
  api.deleteHubSession = async () => {
    throw new ApiError(409, '这个会话还有未结束的运行指向它，先停掉对应运行再删除。', 'session_run_running')
  }
  await act(async () => { renderer = create(React.createElement(ConfirmProvider, null, React.createElement(HubSessions))) })
  await act(async () => { buttonByLabel('删除会话 侦察')!.props.onClick() })
  const dialogButtons = renderer!.root.findAllByProps({ role: 'dialog' })[0].findAllByType('button')
  await act(async () => { dialogButtons.find((b) => b.props.children === '删除')!.props.onClick() })
  const text = renderText()
  assert.match(text, /未结束的运行指向它/)
  assert.match(text, /侦察/, 'the refused row stays in the list')
})

test('「含已关闭」把 include_closed 带进请求，「继续加载」带上游游标', async () => {
  // 每页都还有下一页的游标：换开关与翻页互不干扰。
  api.hubSessions = async (params: any) => {
    sessionCalls.push(params)
    return { sessions: SESSIONS, next_cursor: 'sess-other' }
  }
  await act(async () => { renderer = create(React.createElement(ConfirmProvider, null, React.createElement(HubSessions))) })
  await act(async () => { buttonByText('含已关闭').props.onClick() })
  assert.equal(sessionCalls.at(-1)?.include_closed, true)
  await act(async () => { buttonByText('继续加载').props.onClick() })
  assert.equal(sessionCalls.at(-1)?.after_cursor, 'sess-other')
})

test('Hub 状态条读 Hub 自报；令牌只在点入口后才向服务端要', async () => {
  let appCalls = 0
  api.hubStatus = async () => ({
    version: 'v0.9.4', llm_available: true, llm_provider: 'openai', llm_model: 'gpt-x',
    llm_api_key_configured: true, config_path: '/home/o/.cyber/cyber.yaml', config_loaded: true,
    agents: 2, server_url: 'http://127.0.0.1:18766',
  })
  api.hubApp = async () => { appCalls++; return { base_url: 'http://127.0.0.1:18766', token: 'sekret', login: 'form', note: '令牌等于本机 shell' } }
  await act(async () => { renderer = create(React.createElement(HubCard)) })
  const text = renderText()
  assert.match(text, /Hub 本地模型已加载/)
  assert.match(text, /openai \/ gpt-x/)
  assert.equal(appCalls, 0, 'mounting the strip never asks for the token')
  await act(async () => { buttonByText('打开 Hub 界面').props.onClick() })
  assert.equal(appCalls, 1)
  assert.deepEqual(opened, ['http://127.0.0.1:18766'])
})

// 空的 harness 配置下供应商带默认值、模型名没有：状态条不能把 undefined 拼上屏。
test('Hub 状态条：有供应商没有模型名时显示「模型未配置」', async () => {
  api.hubStatus = async () => ({
    version: 'v0.9.4', llm_available: false, llm_provider: 'openai',
    llm_api_key_configured: false, config_path: '', config_loaded: false,
    agents: 0, server_url: 'http://127.0.0.1:18766',
  })
  await act(async () => { renderer = create(React.createElement(HubCard)) })
  await act(async () => {})
  const text = renderText()
  assert.ok(text.includes('模型未配置'), `状态条应说明模型未配置：${text}`)
  assert.ok(!text.includes('undefined'), `状态条出现了 undefined：${text}`)
})

test('Hub 状态条：本地 provider 未加载时不把可用模型说成「模型不可用」', async () => {
  // 复现：Hub 自报 llm_available=false，但配置里已有 provider/model 且 key 已配置；
  // 节点仍可使用该模型，这条状态只描述 Hub 本地 provider 是否加载。
  api.hubStatus = async () => ({
    version: 'dev', llm_available: false, llm_provider: 'openai', llm_model: 'deepseek-flash',
    llm_api_key_configured: true,
    config_path: '/home/o/zrcin-bench/data/host/config/shared-307e6cb5da221d4c556d3b32.yaml',
    config_loaded: true, agents: 1, server_url: 'http://127.0.0.1:18766',
  })
  await act(async () => { renderer = create(React.createElement(HubCard)) })
  const text = renderText()
  assert.match(text, /Hub 本地模型未加载/)
  assert.ok(!text.includes('模型不可用'), `状态条不应把节点可用模型说成不可用：${text}`)
  assert.match(text, /openai \/ deepseek-flash/)
  const warning = renderer.root.findAll((node) => node.props?.['data-status'] === 'warning')
  assert.equal(warning.length, 1, `本地 provider 未加载用 warning，不是 error：${text}`)
})
