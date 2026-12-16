// 会话页的指挥官对话：渲染与接线。
//
// 失败场景一（2026-12-14，操作员反馈）：会话页没有任何地方能和指挥官说话——图谱
// 的通信入口与「收到发给操作员的消息」提醒都把人带到会话页，而那一页没有对话；
// 全局提醒在会话页一打开就清零，消息其实没给人看过。
//
// 失败场景二（同日）：对话框不好用——发出消息后像没反应（指挥官的模型文本被控制
// 面折掉、不进日志），提示文字多，不能 @ 意图，不能带文件。
//
// 这里锁住：对话按线程渲染、打开才记已读（与提醒共用同一集合）、指挥官轮次在
// 回复之前实时滚动并在结束后收成一行、正文里的 @ 与附件可点、输入框发的就是
// 指挥官读到的那条消息。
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
  "export const Textarea = React.forwardRef(({ value, onChange, onKeyDown, onSelect, ...props }, ref) => React.createElement('textarea', { ...props, ref, value, onChange, onKeyDown, onSelect }))",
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
  'export const __uploads = []',
  'export const __deletes = []',
  'export const __ctrl = { hold: null }',
  'export let __intents = []',
  'export const __setIntents = (list) => { __intents = list }',
  'export class ApiError extends Error { constructor(message, status, code) { super(message); this.status = status; this.code = code } }',
  'export const api = {',
  '  intents: async () => __intents,',
  "  commanderChat: async (body) => { __calls.push(body); return { run_id: 'run_chat1', created: true, message_id: 'm_app1' } },",
  "  uploadFile: async (file) => { __uploads.push(file); if (__ctrl.hold) await __ctrl.hold; return { id: 'file_abc2345', name: file.name, size: file.size, sha256: 'x', at: '2026-12-14T01:00:00Z', path: 'operator-files/file_abc2345', url: '/api/files/file_abc2345', content_url: '/api/files/file_abc2345/content' } },",
  "  deleteFile: async (id) => { __deletes.push(id) },",
  "  fileContentURL: (id) => `/p/alpha/api/files/${id}/content`,",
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
let RoundRow: React.ComponentType<any>
let CommanderThreadEntry: React.ComponentType<any>
let CommanderComposer: React.ComponentType<any>
let calls: Record<string, unknown>[]
let uploads: unknown[]
let deletes: string[]
let holdUpload: (promise: Promise<void> | null) => void
let setIntents: (list: unknown[]) => void
let memory: Map<string, unknown>
let seenStore: { markMessagesSeen(projectID: string, ids: string[]): void }
let renderer: ReactTestRenderer | undefined
const globals = globalThis as Record<string, unknown>
const saved: Record<string, PropertyDescriptor | undefined> = {}
const noop = () => {}

// The composer reads window.location for its draft scope and the poll hook
// watches document visibility; under node neither exists.
function installDOM() {
  for (const key of ['window', 'document', 'requestAnimationFrame']) saved[key] = Object.getOwnPropertyDescriptor(globals, key)
  globals.window = {
    location: { pathname: '/p/alpha/', search: '', hash: '', origin: 'http://localhost' },
    sessionStorage: { getItem: () => null, setItem: noop },
    setInterval: () => 0, clearInterval: noop, setTimeout, clearTimeout,
    addEventListener: noop, removeEventListener: noop,
  }
  globals.document = { visibilityState: 'visible', hidden: false, addEventListener: noop, removeEventListener: noop }
  globals.requestAnimationFrame = (fn: () => void) => {
    fn()
    return 0
  }
}

function restoreDOM() {
  for (const key of ['window', 'document', 'requestAnimationFrame']) {
    if (saved[key]) Object.defineProperty(globals, key, saved[key] as PropertyDescriptor)
    else delete globals[key]
  }
}

before(async () => {
  server = await createTestServer({
    configFile: false,
    root: webRoot,
    plugins: [react(), uiStub, themeStub, streamStub, memoryStub, apiStub],
    esbuild: false,
    resolve: {
      alias: [{ find: '@', replacement: srcDir }],
      dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
    },
  })
  const stream = await server.ssrLoadModule('/src/lib/ioa-stream.tsx')
  Context = stream.IOAStreamContext
  const conversation = await server.ssrLoadModule('/src/console/CommanderConversation.tsx')
  CommanderConversation = conversation.CommanderConversation
  RoundRow = conversation.RoundRow
  ;({ CommanderThreadEntry } = await server.ssrLoadModule('/src/console/CommanderThreadEntry.tsx'))
  ;({ CommanderComposer } = await server.ssrLoadModule('/src/console/CommanderComposer.tsx'))
  const api = await server.ssrLoadModule('/src/lib/api.ts')
  calls = api.__calls
  uploads = api.__uploads
  deletes = api.__deletes
  holdUpload = (promise) => { api.__ctrl.hold = promise }
  setIntents = api.__setIntents
  memory = (await server.ssrLoadModule('/src/lib/view-memory.ts')).__memory
  seenStore = await server.ssrLoadModule('/src/lib/operator-seen.ts')
  installDOM()
})

beforeEach(() => {
  calls.length = 0
  uploads.length = 0
  deletes.length = 0
  setIntents([])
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

async function mountConversation(stream: StreamValue, projectID: string, extra: Record<string, unknown> = {}) {
  await act(async () => {
    renderer = create(
      React.createElement(
        Context.Provider,
        { value: stream },
        React.createElement(CommanderConversation, { projectID, ...extra }),
      ),
    )
  })
}

const ownText = (node: ReactTestInstance) => node.children.filter((child): child is string => typeof child === 'string').join('')
const texts = (node: ReactTestInstance): string[] => [ownText(node), ...node.children.filter((child): child is ReactTestInstance => typeof child !== 'string').flatMap(texts)]
const rows = () => renderer!.root.findAll((node: ReactTestInstance) => node.type === 'li' && node.props['data-conversation-side'] !== undefined)
const seenKey = (projectID: string) => `operator-inbox:${projectID}\u0000seen`
const flush = () => new Promise((resolve) => setTimeout(resolve, 0))
/** Text a reader can see: empty strings from wrapper elements are dropped. */
const visible = (node: ReactTestInstance): string[] => texts(node).filter((text) => text.trim())

const thread = [
  { ioa_message_id: 'm_1', from: 'operator', to: 'commander', kind: 'directive', text: '把日志审计也纳入范围', status: 'delivered', created_at: '2026-12-14T01:00:00Z' },
  { ioa_message_id: 'm_2', from: 'commander', to: 'operator', kind: 'say', text: '[collab] from=commander to=operator kind=say message_id=m_2\n收到，下一轮处理', status: 'saved', created_at: '2026-12-14T01:05:00Z' },
  { ioa_message_id: 'm_3', from: 'operator', to: 'commander', kind: 'escalation', text: '操作员给意图 in_a 直发了一条消息', status: 'saved', created_at: '2026-12-14T01:06:00Z' },
  // 给意图的直发不属于这条线程。
  { ioa_message_id: 'm_4', from: 'operator', to: 'pt_in_a', kind: 'directive', text: '先停在只读验证', status: 'saved', created_at: '2026-12-14T01:07:00Z' },
]

test('对话按线程渲染：两侧、正文剥掉寻址头、投递位置只用一个标记', async () => {
  const counts: number[] = []
  await mountConversation(live(thread), 'p-thread', { onCount: (count: number) => counts.push(count) })
  const rendered = rows()
  assert.deepEqual(rendered.map((row) => row.props['data-conversation-side']), ['operator', 'commander', 'operator'])
  const bubble = (row: ReactTestInstance) =>
    row.findAll((node: ReactTestInstance) => node.type === 'div' && typeof node.props.className === 'string' && node.props.className.includes('rounded-xl'))[0]
  assert.deepEqual(rendered.map((row) => ownText(bubble(row))), ['把日志审计也纳入范围', '收到，下一轮处理', '操作员给意图 in_a 直发了一条消息'])
  // 每条都是自己那一串的最后一条：时间各显示一次；投递位置是指挥官的消息没有的
  // 一个图标，不是一行字。
  assert.equal(rendered.map((row) => row.findAllByType('time').length).join(','), '1,1,1')
  assert.equal(rendered[0].findAll((node: ReactTestInstance) => node.type === 'svg' && node.props['aria-label'] === '收件箱已接收').length, 1)
  assert.equal(rendered[2].findAll((node: ReactTestInstance) => node.type === 'svg' && node.props['aria-label'] === 'IOA 已保存').length, 1)
  assert.equal(rendered.flatMap(texts).includes('收件箱已接收'), false)
  // 直发上报带标记，普通说话与下发不带。
  assert.deepEqual(rendered.map((row) => row.findAll((node: ReactTestInstance) => ownText(node) === '直发上报').length), [0, 0, 1])
  assert.equal(counts.at(-1), 3)
})

test('连着发的话只在最后一条下面显示时间', async () => {
  const pair = [
    { ioa_message_id: 'a', from: 'commander', to: 'operator', text: '第一句', created_at: '2026-12-14T01:00:00Z' },
    { ioa_message_id: 'b', from: 'commander', to: 'operator', text: '第二句', created_at: '2026-12-14T01:00:30Z' },
  ]
  await mountConversation(live(pair), 'p-pair')
  assert.deepEqual(rows().map((row) => row.findAllByType('time').length), [0, 1])
})

test('正文里的 @ 意图可以点开，附件行是一个可下载的文件', async () => {
  const opened: string[] = []
  const withLinks = [
    { ioa_message_id: 'm_1', from: 'operator', to: 'commander', kind: 'directive', status: 'delivered', created_at: '2026-12-14T01:00:00Z',
      text: '看看 @in_abc1234 的进度，附件在这\n\n- targets.txt（/api/files/file_abc2345，28 字节）' },
  ]
  await mountConversation(live(withLinks), 'p-links', { onOpenIntent: (id: string) => opened.push(id) })
  const mention = renderer!.root.findAll((node: ReactTestInstance) => node.type === 'button').find((node) => visible(node).join('') === '@in_abc1234')
  assert.ok(mention, '正文里的 @ 是可点的')
  await act(async () => { mention!.props.onClick() })
  assert.deepEqual(opened, ['in_abc1234'])
  const file = renderer!.root.findAll((node: ReactTestInstance) => node.type === 'a').find((node) => texts(node).includes('targets.txt'))
  assert.ok(file, '附件行渲染成文件')
  assert.equal(file!.props.href, '/p/alpha/api/files/file_abc2345/content')
  assert.ok(texts(file!).includes('28B'))
  // 原文照旧完整：链接之外的字一个不少。
  assert.ok(visible(renderer!.root).some((text) => text.startsWith('看看 ') && text.includes('的进度，附件在这')))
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
  let opened = 0
  const board = { decider: { enabled: true, activity: { phase: 'idle', detail: '等待下一次唤醒' } } }
  assert.equal(memory.get(seenKey('p-card')), undefined)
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

const runOf = (status: string, extra: Record<string, unknown> = {}) =>
  ({ id: 'r_1', status, purpose: 'commander', started_at: '2026-12-14T01:10:00Z', stop_reason: '', ...extra }) as Record<string, unknown>

test('指挥官轮次：开始时是思考中，文本实时滚动，结束后收成一行', async () => {
  const mount = async (run: Record<string, unknown>, events: unknown[]) => {
    await act(async () => { renderer?.unmount(); renderer = create(React.createElement(RoundRow, { run, events })) })
  }
  await mount(runOf('running'), [])
  let row = renderer!.root.findByProps({ 'data-round-status': 'running' })
  assert.ok(texts(row).includes('思考中'))
  // 还没有内容：三个跳动的点，不是一段占位文字。
  assert.equal(row.findAll((node: ReactTestInstance) => typeof node.props.className === 'string' && node.props.className.includes('animate-pulse')).length, 3)

  const reasoning = [
    { kind: 'message_delta', role: 'reasoning', text: '先看账本', turn_id: 't1' },
    { kind: 'http', text: 'GET /api/runs' },
    { kind: 'message_delta', role: 'reasoning', text: '，再决定', turn_id: 't1' },
  ]
  await mount(runOf('running'), reasoning)
  row = renderer!.root.findByProps({ 'data-round-status': 'running' })
  assert.ok(texts(row).some((text) => text.includes('先看账本，再决定')), '推理内容照原话滚动')
  assert.ok(texts(row).includes('GET /api/runs'), '状态行是它最近做的事')

  await mount(runOf('running'), [...reasoning, { kind: 'message_delta', role: 'assistant', text: '准备派发', turn_id: 't1' }])
  assert.ok(texts(renderer!.root.findByProps({ 'data-round-status': 'running' })).includes('准备派发'))

  // 结束且回复过：回复是对话里的一条消息，这里只剩一行可展开的过程。
  await mount(runOf('done'), [...reasoning, { kind: 'message_delta', role: 'assistant', text: '准备派发', turn_id: 't1' }, { kind: 'collab_message', to: 'operator', text: '回复' }])
  let folded = renderer!.root.findByProps({ 'data-round-status': 'done' })
  assert.deepEqual(visible(folded), ['思考过程'])
  await act(async () => { folded.findByType('button').props.onClick() })
  folded = renderer!.root.findByProps({ 'data-round-status': 'done' })
  assert.ok(texts(folded).some((text) => text.includes('先看账本，再决定')))
  assert.ok(texts(folded).includes('收起'))

  // 结束但没有回复、也没有可看的过程：一行说明，没有多余的按钮。
  await mount(runOf('done'), [])
  assert.deepEqual(visible(renderer!.root.findByProps({ 'data-round-status': 'done' })), ['这一轮没有回复'])
  await mount(runOf('failed', { stop_reason: 'error' }), reasoning)
  const failed = visible(renderer!.root.findByProps({ 'data-round-status': 'failed' }))
  assert.deepEqual(failed, ['这一轮出错：error', '过程'])
})

test('轮次排在它的回复之前，流出来的字计入跟随长度', async () => {
  const counts: number[] = []
  const messages = [
    thread[0],
    { ioa_message_id: 'm_6', from: 'commander', to: 'operator', text: '回复你：可以', created_at: '2026-12-14T01:20:00Z' },
  ]
  const round = { run: runOf('running'), events: [{ kind: 'message_delta', role: 'reasoning', text: '想一想', turn_id: 't1' }] }
  await mountConversation(live(messages), 'p-round', { round, onCount: (count: number) => counts.push(count) })
  const order = renderer!.root.findAllByType('li').map((li) => li.props['data-round-status'] ?? li.props['data-conversation-side'])
  assert.deepEqual(order, ['operator', 'running', 'commander'])
  assert.equal(counts.at(-1), 2 + '想一想'.length)
})

test('输入框：没有说明段，发出的就是指挥官读到的那一条', async () => {
  let sent = 0
  await act(async () => { renderer = create(React.createElement(CommanderComposer, { onSent: () => { sent += 1 } })) })
  const textarea = () => renderer!.root.findByType('textarea')
  assert.equal(renderer!.root.findAll((node: ReactTestInstance) => node.type === 'p').length, 0)
  const send = () => renderer!.root.findAll((node: ReactTestInstance) => node.props['aria-label'] === '发送')[0]
  assert.equal(send().props.disabled, true)
  await act(async () => { textarea().props.onChange({ target: { value: '  先补 /api 的授权模型  ', selectionStart: 15 } }) })
  assert.equal(send().props.disabled, false)
  await act(async () => { send().props.onClick(); await flush() })
  assert.equal(calls.length, 1)
  assert.equal(calls[0].text, '先补 /api 的授权模型')
  // 对话车道（4z）：消息走 POST /api/commander/chat，幂等键必填。
  assert.match(calls[0].idempotency_key, /^[0-9a-f]{32}$/)
  assert.equal(sent, 1)
  // 发送成功才清草稿；草稿记在指挥官对话自己的键下，不占概览那份。
  assert.equal(textarea().props.value, '')
  assert.equal(memory.get('draft:/p/alpha/\u0000composer.commander.text'), '')
  assert.equal(memory.get('draft:/p/alpha/\u0000composer.text'), undefined)
})

test('@ 弹出意图列表，选中的意图以 @id 进入正文', async () => {
  setIntents([
    { id: 'in_abc1234', title: '探测门户', status: 'pending' },
    { id: 'in_def5678', title: '梳理资产', status: 'running' },
    { id: 'in_done999', title: '已完成的', status: 'done' },
  ])
  await act(async () => { renderer = create(React.createElement(CommanderComposer, {})) })
  const textarea = () => renderer!.root.findByType('textarea')
  await act(async () => { textarea().props.onChange({ target: { value: '看看 @', selectionStart: 4 } }); await flush() })
  const options = () => renderer!.root.findAll((node: ReactTestInstance) => node.props.role === 'option')
  assert.deepEqual(options().map(visible), [['@in_abc1234', '探测门户'], ['@in_def5678', '梳理资产']], '已结束的意图不可引用')
  // 继续输入：按 id 或标题过滤。
  await act(async () => { textarea().props.onChange({ target: { value: '看看 @资产', selectionStart: 6 } }) })
  assert.deepEqual(options().map((node) => visible(node)[0]), ['@in_def5678'])
  await act(async () => { options()[0].props.onClick() })
  assert.equal(textarea().props.value, '看看 @in_def5678 ')
  assert.equal(renderer!.root.findAll((node: ReactTestInstance) => node.props.role === 'option').length, 0)
  // 工具栏的 @ 按钮在正文末尾起一个引用。
  await act(async () => { renderer!.root.findAll((node: ReactTestInstance) => node.props['aria-label'] === '引用意图')[0].props.onClick() })
  assert.equal(textarea().props.value, '看看 @in_def5678 @')
  assert.equal(options().length, 2)
})

test('上传：先显示上传中，完成后带大小，随消息各占一行；移除会删掉服务端的文件', async () => {
  await act(async () => { renderer = create(React.createElement(CommanderComposer, {})) })
  const file = { name: 'targets.txt', size: 28 }
  let release = () => {}
  holdUpload(new Promise<void>((resolve) => { release = resolve }))
  await act(async () => { renderer!.root.findByType('input').props.onChange({ target: { files: [file], value: '' } }) })
  assert.equal(uploads.length, 1)
  let chip = renderer!.root.findByProps({ 'aria-label': '附件' })
  assert.ok(visible(chip).includes('上传中…'))
  assert.equal(renderer!.root.findAll((node: ReactTestInstance) => node.props['aria-label'] === '发送')[0].props.disabled, true)
  await act(async () => { release(); await flush() })
  holdUpload(null)
  chip = renderer!.root.findByProps({ 'aria-label': '附件' })
  assert.ok(visible(chip).includes('28B'))
  assert.ok(visible(chip).includes('targets.txt'))
  await act(async () => { renderer!.root.findByType('textarea').props.onChange({ target: { value: '目标清单见附件', selectionStart: 6 } }) })
  await act(async () => { renderer!.root.findAll((node: ReactTestInstance) => node.props['aria-label'] === '发送')[0].props.onClick(); await flush() })
  assert.equal(calls[0].text, '目标清单见附件\n\n- targets.txt（/api/files/file_abc2345，28 字节）')
  assert.deepEqual(renderer!.root.findAll((node: ReactTestInstance) => node.props['aria-label'] === '附件').length, 0, '发送后附件清空')

  // 没随消息发出去的文件，移除时从服务端删掉。
  await act(async () => { renderer!.root.findByType('input').props.onChange({ target: { files: [file], value: '' } }); await flush() })
  await act(async () => { renderer!.root.findByProps({ 'aria-label': '移除 targets.txt' }).props.onClick(); await flush() })
  assert.deepEqual(deletes, ['file_abc2345'])
})

test('发送成功即回显：回执的 message_id 与原文立刻交给 onEcho；run_id 交给 onRoundStarted', async () => {
  // 失败场景（2026-12-15 实测）：投影推送要等观察与投影链路，消息被决策轮
  // 挡住时更晚；发送成功的一瞬对话里就该有刚发的话。对话车道（4z）的回执
  // 带 message_id（应用事件 id）与 run_id：Composer 用原文造回显行交给
  // onEcho，run_id 交给 onRoundStarted 立即接流，都不等投影。
  const echoed: { key: string; side: string; body: string }[] = []
  let roundID = ''
  await act(async () => {
    renderer = create(
      React.createElement(CommanderComposer, {
        onEcho: (m: { key: string; side: string; body: string }) => echoed.push(m),
        onRoundStarted: (id: string) => { roundID = id },
      }),
    )
  })
  const textarea = () => renderer!.root.findByType('textarea')
  await act(async () => { textarea().props.onChange({ target: { value: '刚发的话', selectionStart: 4 } }) })
  await act(async () => { renderer!.root.findAll((node: ReactTestInstance) => node.props['aria-label'] === '发送')[0].props.onClick(); await flush() })
  assert.equal(calls.length, 1)
  assert.deepEqual(
    echoed.map((m) => ({ key: m.key, side: m.side, body: m.body })),
    [{ key: 'm_app1', side: 'operator', body: '刚发的话' }],
  )
  assert.equal(roundID, 'run_chat1')
})

test('对话渲染回显行；投影推来同一条后按消息 id 去重，只有一行', async () => {
  const echo = {
    key: 'ioa-9', side: 'operator', body: '刚发的话', createdAt: '2026-12-14T01:10:00Z',
    status: 'accepted', statusLabel: '—', statusHint: '', kindLabel: '',
  }
  await mountConversation(live(thread), 'p-echo', { echoed: [echo] })
  assert.ok(rows().some((row) => texts(row).includes('刚发的话')), '投影没到时回显行就在对话里')
  // 投影随后推来同一条记录（传输 id ioa-9）：回显行让位，仍只有一行。
  await act(async () => {
    renderer!.update(
      React.createElement(
        Context.Provider,
        { value: live([...thread, { ioa_message_id: 'ioa-9', from: 'operator', to: 'commander', kind: 'directive', text: '刚发的话', status: 'delivered', created_at: '2026-12-14T01:10:00Z' }]) },
        React.createElement(CommanderConversation, { projectID: 'p-echo', echoed: [echo] }),
      ),
    )
  })
  assert.equal(rows().filter((row) => texts(row).includes('刚发的话')).length, 1)
})
