// 会话页的指挥官对话：渲染与接线。
//
// 失败场景（2026-12-14，操作员反馈）：会话页没有任何地方能和指挥官说话——
// 图谱的通信入口与「收到发给操作员的消息」提醒都把人带到会话页，而那一页没有
// 对话；全局提醒在会话页一打开就清零，消息其实没给人看过。这里锁住：对话按
// 线程渲染（两侧、剥掉寻址头、标记与投递位置）；打开对话才把发给操作员的消息
// 记为已读，并且与提醒共用同一个集合；左栏卡片显示阶段与未读数；输入框固定
// 发给指挥官，发出的请求 target 就是 commander。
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

// One module is reached four ways — the '@/' alias (which Vite rewrites to an
// absolute path before any plugin sees it), a relative import, a root-relative
// URL, an absolute path — and a stub has to catch all of them: an import that
// slips past it loads the real file, and the callers then hold two different
// modules.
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
  "export const Badge = ({ children, ...props }) => React.createElement('span', props, children)",
  "export const Callout = ({ children, ...props }) => React.createElement('div', { role: 'status', ...props }, children)",
  "export const EmptyState = ({ title }) => React.createElement('div', { 'data-empty-state': title })",
  "export const SkeletonList = ({ count = 3 }) => React.createElement('div', { 'data-skeleton-list': count })",
  "export const Textarea = ({ value, onChange, onKeyDown, ...props }) => React.createElement('textarea', { ...props, value, onChange, onKeyDown })",
  "export const Select = ({ children }) => React.createElement('div', null, children)",
  "export const SelectContent = ({ children }) => React.createElement('div', null, children)",
  "export const SelectItem = ({ children }) => React.createElement('div', null, children)",
  "export const SelectTrigger = ({ children }) => React.createElement('div', null, children)",
  "export const SelectValue = ({ children }) => React.createElement('span', null, children)",
  "export const ToggleGroup = ({ children, ...props }) => React.createElement('div', props, children)",
  "export const ToggleGroupItem = ({ children, ...props }) => React.createElement('button', props, children)",
].join('\n'))

const themeStub = stub('theme', '@cyber/theme', "export const cn = (...args) => args.filter(Boolean).join(' ')")

// The stream is one EventSource owned by the shell; here it is a value the
// test sets, through the same context the components read.
const streamStub = stub('ioa-stream', 'lib/ioa-stream', [
  "import { createContext, useContext } from 'react'",
  'export const IOAStreamContext = createContext(null)',
  "export function useIOAStream() { return useContext(IOAStreamContext) ?? { data: undefined, loading: true, status: 'connecting', error: '', liveUpdate: false, reload() {} } }",
].join('\n'))

// No sessionStorage under node: the view memory becomes a Map the test can read.
const memoryStub = stub('view-memory', 'lib/view-memory', [
  'const store = new Map()',
  'export const __memory = store',
  'export function readViewMemory(scope, key) { return store.get(`${scope}\\u0000${key}`) }',
  'export function writeViewMemory(scope, key, value) { store.set(`${scope}\\u0000${key}`, value) }',
].join('\n'))

const apiStub = stub('api', 'lib/api', [
  'export const __calls = []',
  'export class ApiError extends Error { constructor(message, status, code) { super(message); this.status = status; this.code = code } }',
  'export const api = {',
  '  intents: async () => [],',
  "  directive: async (body) => { __calls.push(body); return { kind: 'message', target: 'commander', persistent: false, created: true, delivery: 'accepted' } },",
  '}',
].join('\n'))

type StreamValue = {
  data?: { messages?: unknown[]; participants?: Record<string, unknown> }
  loading: boolean
  status: string
  error: string
  liveUpdate: boolean
  reload: () => void
}

let server: Awaited<ReturnType<typeof createTestServer>>
let Context: React.Context<StreamValue | null>
let CommanderConversation: React.ComponentType<any>
let CommanderThreadEntry: React.ComponentType<any>
let ChatComposer: React.ComponentType<any>
let calls: Record<string, unknown>[]
let memory: Map<string, unknown>
let seenStore: { markMessagesSeen(projectID: string, ids: string[]): void }
let renderer: ReactTestRenderer | undefined
const globals = globalThis as Record<string, unknown>
const saved: Record<string, PropertyDescriptor | undefined> = {}
const noop = () => {}

// The composer reads window.location for its draft scope and the poll hook
// watches document visibility; under node neither exists.
function installDOM() {
  for (const key of ['window', 'document']) saved[key] = Object.getOwnPropertyDescriptor(globals, key)
  globals.window = {
    location: { pathname: '/p/alpha/', search: '', hash: '', origin: 'http://localhost' },
    sessionStorage: { getItem: () => null, setItem: noop },
    setInterval: () => 0, clearInterval: noop, setTimeout, clearTimeout,
    addEventListener: noop, removeEventListener: noop,
  }
  globals.document = { visibilityState: 'visible', hidden: false, addEventListener: noop, removeEventListener: noop }
}

function restoreDOM() {
  for (const key of ['window', 'document']) {
    if (saved[key]) Object.defineProperty(globals, key, saved[key] as PropertyDescriptor)
    else delete globals[key]
  }
}

before(async () => {
  server = await createTestServer({
    configFile: false,
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [react(), uiStub, themeStub, streamStub, memoryStub, apiStub],
    esbuild: false,
    resolve: {
      alias: [{ find: '@', replacement: fileURLToPath(new URL('../src', import.meta.url)) }],
      dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
    },
  })
  Context = (await server.ssrLoadModule('/src/lib/ioa-stream.tsx')).IOAStreamContext
  ;({ CommanderConversation } = await server.ssrLoadModule('/src/console/CommanderConversation.tsx'))
  ;({ CommanderThreadEntry } = await server.ssrLoadModule('/src/console/CommanderThreadEntry.tsx'))
  ;({ ChatComposer } = await server.ssrLoadModule('/src/components/ChatComposer.tsx'))
  calls = (await server.ssrLoadModule('/src/lib/api.ts')).__calls
  memory = (await server.ssrLoadModule('/src/lib/view-memory.ts')).__memory
  seenStore = await server.ssrLoadModule('/src/lib/operator-seen.ts')
  installDOM()
})

// The seen store keeps an in-memory cache per project, so tests use their own
// project ids instead of clearing the memory under it.
beforeEach(() => {
  calls.length = 0
})
afterEach(async () => { await act(async () => { renderer?.unmount(); renderer = undefined }) })
after(async () => { await server?.close(); restoreDOM() })

const live = (messages: unknown[], extra: Partial<StreamValue> = {}): StreamValue => ({
  data: { messages, participants: {} },
  loading: false,
  status: 'live',
  error: '',
  liveUpdate: false,
  reload: () => {},
  ...extra,
})

async function mountConversation(stream: StreamValue, projectID: string, onCount?: (count: number) => void) {
  await act(async () => {
    renderer = create(
      React.createElement(
        Context.Provider,
        { value: stream },
        React.createElement(CommanderConversation, { projectID, onCount }),
      ),
    )
  })
}

const rows = () => renderer!.root.findAll((node: ReactTestInstance) => node.type === 'li' && node.props['data-conversation-side'] !== undefined)
const ownText = (node: ReactTestInstance) => node.children.filter((child): child is string => typeof child === 'string').join('')
const seenKey = (projectID: string) => `operator-inbox:${projectID}\u0000seen`

const thread = [
  { ioa_message_id: 'm_1', from: 'operator', to: 'commander', kind: 'directive', text: '把日志审计也纳入范围', status: 'delivered', created_at: '2026-12-14T01:00:00Z' },
  { ioa_message_id: 'm_2', from: 'commander', to: 'operator', kind: 'say', text: '[collab] from=commander to=operator kind=say message_id=m_2\n收到，下一轮处理', status: 'saved', created_at: '2026-12-14T01:05:00Z' },
  { ioa_message_id: 'm_3', from: 'operator', to: 'commander', kind: 'escalation', text: '操作员给意图 in_a 直发了一条消息', status: 'saved', created_at: '2026-12-14T01:06:00Z' },
  // 给意图的直发不属于这条线程。
  { ioa_message_id: 'm_4', from: 'operator', to: 'pt_in_a', kind: 'directive', text: '先停在只读验证', status: 'saved', created_at: '2026-12-14T01:07:00Z' },
]

test('对话按线程渲染：两侧、正文剥掉寻址头、标记与投递位置', async () => {
  const counts: number[] = []
  await mountConversation(live(thread), 'p-thread', (count) => counts.push(count))
  const rendered = rows()
  assert.deepEqual(rendered.map((row) => row.props['data-conversation-side']), ['operator', 'commander', 'operator'])
  const bubbles = rendered.map((row) => ownText(row.findByType('p')))
  assert.deepEqual(bubbles, ['把日志审计也纳入范围', '收到，下一轮处理', '操作员给意图 in_a 直发了一条消息'])
  // 自己的消息下面是投递位置；指挥官的话没有这一行。
  assert.deepEqual(rendered.map((row) => row.findAll((node) => ownText(node) === '收件箱已接收' || ownText(node) === 'IOA 已保存').length), [1, 0, 1])
  // 直发上报带标记，普通说话与下发不带。
  assert.deepEqual(rendered.map((row) => row.findAll((node) => ownText(node) === '直发上报').length), [0, 0, 1])
  assert.equal(counts.at(-1), 3)
})

test('打开对话才把发给操作员的消息记为已读，提醒与角标读同一个集合', async () => {
  const key = seenKey('p-seen')
  assert.equal(memory.get(key), undefined, 'nothing is marked before the conversation is opened')
  await mountConversation(live(thread), 'p-seen')
  assert.deepEqual(memory.get(key), ['m_2'])
  // 再来一条指挥官的消息：同一集合里追加，已读的还在。
  await act(async () => {
    renderer!.update(
      React.createElement(Context.Provider, { value: live([...thread, { ioa_message_id: 'm_5', from: 'commander', to: 'operator', text: '第二条', created_at: '2026-12-14T01:08:00Z' }]) }, React.createElement(CommanderConversation, { projectID: 'p-seen' })),
    )
  })
  assert.deepEqual(memory.get(key), ['m_2', 'm_5'])
  // 角标读的就是这个集合：全部已读时没有未读数。
  assert.equal((await import('../src/lib/commander-conversation.ts')).unseenForOperator(['m_2', 'm_5'], new Set(memory.get(key) as string[])), 0)
})

test('没有对话给空态；首载给骨架；读不到给错误与重试', async () => {
  await mountConversation(live([]), 'p-empty')
  assert.equal(renderer!.root.findByProps({ 'data-empty-state': '还没有和指挥官的对话' }).type, 'div')

  await act(async () => { renderer!.unmount() })
  await mountConversation({ data: undefined, loading: true, status: 'connecting', error: '', liveUpdate: false, reload: () => {} }, 'p-loading')
  assert.ok(renderer!.root.findByProps({ 'data-skeleton-list': 4 }))

  let reloaded = 0
  await act(async () => { renderer!.unmount() })
  await mountConversation({ data: undefined, loading: false, status: 'unavailable', error: '通信流已断开。', liveUpdate: false, reload: () => { reloaded += 1 } }, 'p-error')
  const retry = renderer!.root.findAll((node: ReactTestInstance) => node.type === 'button').find((node) => ownText(node) === '重试')
  assert.ok(retry, '错误态有重试')
  assert.ok(renderer!.root.findAll((node: ReactTestInstance) => ownText(node).includes('通信流已断开')).length > 0)
  await act(async () => { retry!.props.onClick() })
  assert.equal(reloaded, 1)
})

test('左栏卡片显示阶段与未读数，已读后角标消失，点击上报', async () => {
  const stream = live(thread)
  // 对话打开时写的就是这个集合（上一个用例的 p-seen）：这里从空集合开始。
  assert.equal(memory.get(seenKey('p-card')), undefined)
  let opened = 0
  const board = { decider: { enabled: true, activity: { phase: 'idle', detail: '等待下一次唤醒' } } }
  await act(async () => {
    renderer = create(
      React.createElement(Context.Provider, { value: stream },
        React.createElement(CommanderThreadEntry, { projectID: 'p-card', board, selected: false, onOpen: () => { opened += 1 } })),
    )
  })
  const card = renderer.root.findByProps({ 'data-testid': 'console-commander-card' })
  const badge = card.findByProps({ 'aria-label': '1 条未读' })
  assert.equal(ownText(badge), '1')
  const all = (node: ReactTestInstance): string[] => [ownText(node), ...node.children.filter((child): child is ReactTestInstance => typeof child !== 'string').flatMap(all)]
  assert.ok(all(card).includes('对话 · 空闲'))
  assert.ok(all(card).includes('等待下一次唤醒'))
  // 已读集合变化后角标消失——对话打开时写的就是这个集合。
  await act(async () => { seenStore.markMessagesSeen('p-card', ['m_2']) })
  assert.equal(renderer.root.findAll((node: ReactTestInstance) => node.props['aria-label'] === '1 条未读').length, 0)
  await act(async () => { card.findByType('button').props.onClick() })
  assert.equal(opened, 1)
  // board 还没到：不猜一个阶段。
  await act(async () => {
    renderer.update(React.createElement(Context.Provider, { value: stream }, React.createElement(CommanderThreadEntry, { projectID: 'p-card', selected: true, onOpen: () => {} })))
  })
  assert.ok(all(renderer.root.findByProps({ 'data-testid': 'console-commander-card' })).includes('对话 · 等待状态'))
  assert.ok(all(renderer.root.findByProps({ 'data-testid': 'console-commander-card' })).includes('等待平台返回 board'))
})

test('输入框固定发给指挥官：没有对象切换，请求的 target 是 commander', async () => {
  let sent = 0
  await act(async () => {
    renderer = create(React.createElement(ChatComposer, { fixedTarget: 'commander', compact: true, paused: false, runningExecutors: 0, onSent: () => { sent += 1 } }))
  })
  assert.equal(renderer.root.findAll((node: ReactTestInstance) => node.props['ariaLabel'] === '下发对象').length, 0)
  assert.equal(renderer.root.findAll((node: ReactTestInstance) => ownText(node).includes('某个意图')).length, 0)
  const textarea = renderer.root.findByType('textarea')
  await act(async () => { textarea.props.onChange({ target: { value: '  先补 /api 的授权模型  ' } }) })
  const send = renderer.root.findAll((node: ReactTestInstance) => node.type === 'button').find((node) => ownText(node) === '发给commander')
  assert.ok(send)
  await act(async () => { send!.props.onClick(); await new Promise((resolve) => setTimeout(resolve, 0)) })
  assert.equal(calls.length, 1)
  const body = calls[0]
  assert.equal(body.text, '先补 /api 的授权模型')
  assert.equal(body.target, 'commander')
  assert.equal(body.persistent, false)
  assert.equal(body.steer, false)
  assert.ok(typeof body.idempotency_key === 'string' && body.idempotency_key.length > 0)
  assert.equal('intent_id' in body, false)
  assert.equal(sent, 1)
  // 发送成功才清草稿；草稿记在指挥官对话自己的键下，不占概览那份。
  assert.equal(memory.get('draft:/p/alpha/\u0000composer.text'), undefined)
  assert.equal(renderer.root.findByType('textarea').props.value, '')
  assert.equal(memory.get('draft:/p/alpha/\u0000composer.commander.text'), '')
})
