// 对话车道（4z，2026-12-16）：发送、占线与回显交还。
//
// 失败场景（车道裁决）：发给指挥官的会话消息此前走 POST /api/directives 并唤醒
// 决策轮——操作员等 131–460 秒才见回复。改走 POST /api/commander/chat 后：
// 占线（同一项目已有一轮对话在跑）是 409 commander_chat_busy，输入框上方一行
// 说清，不加说明段；回显行在投影推来同一条后按应用事件 id 交还 durable 副本。
// 发送与回显本身的组件行为锁在 commander-conversation-view.test.ts。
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
  "export const Textarea = React.forwardRef(({ value, onChange, onKeyDown, onSelect, ...props }, ref) => React.createElement('textarea', { ...props, ref, value, onChange, onKeyDown, onSelect }))",
].join('\n'))

const themeStub = stub('theme', '@cyber/theme', "export const cn = (...args) => args.filter(Boolean).join(' ')")

// api 桩：commanderChat 按 __ctrl 的剧本应答（成功 / 占线 409）。
const apiStub = stub('api', 'lib/api', [
  'export const __calls = []',
  'export const __ctrl = { busy: false }',
  'export class ApiError extends Error { constructor(status, message, code) { super(message); this.status = status; this.code = code } }',
  'export const api = {',
  '  intents: async () => [],',
  "  commanderChat: async (body) => {",
  '    __calls.push(body)',
  '    if (__ctrl.busy) throw new ApiError(409, "对话轮占线", "commander_chat_busy")',
  "    return { run_id: 'run_chat9', created: true, message_id: 'm_chat9' }",
  '  },',
  "  fileContentURL: (id) => `/p/alpha/api/files/${id}/content`,",
  '}',
].join('\n'))

// 无 sessionStorage 下的草稿记忆：Map 替身。
const memoryStub = stub('view-memory', 'lib/view-memory', [
  'const store = new Map()',
  'export const __memory = store',
  'export function readViewMemory(scope, key) { return store.get(`${scope}\\u0000${key}`) }',
  'export function writeViewMemory(scope, key, value) { store.set(`${scope}\\u0000${key}`, value) }',
].join('\n'))

let server: Awaited<ReturnType<typeof createTestServer>>
let CommanderComposer: React.ComponentType<any>
let lane: typeof import('../src/lib/commander-conversation.ts')
let directiveLib: typeof import('../src/lib/directive.ts')
let calls: Record<string, unknown>[]
let ctrl: { busy: boolean }
let memory: Map<string, unknown>
let renderer: ReactTestRenderer | undefined
const globals = globalThis as Record<string, unknown>
const saved: Record<string, PropertyDescriptor | undefined> = {}
const noop = () => {}

function installDOM() {
  for (const key of ['window', 'document', 'requestAnimationFrame']) saved[key] = Object.getOwnPropertyDescriptor(globals, key)
  globals.window = {
    location: { pathname: '/p/alpha/', search: '', hash: '', origin: 'http://localhost' },
    sessionStorage: { getItem: () => null, setItem: noop },
    setInterval: () => 0, clearInterval: noop, setTimeout, clearTimeout,
    addEventListener: noop, removeEventListener: noop,
  }
  globals.document = { visibilityState: 'visible', hidden: false, addEventListener: noop, removeEventListener: noop }
  globals.requestAnimationFrame = (fn: () => void) => { fn(); return 0 }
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
    plugins: [react(), uiStub, themeStub, apiStub, memoryStub],
    esbuild: false,
    resolve: {
      alias: [{ find: '@', replacement: srcDir }],
      dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
    },
  })
  ;({ CommanderComposer } = await server.ssrLoadModule('/src/console/CommanderComposer.tsx'))
  lane = await server.ssrLoadModule('/src/lib/commander-conversation.ts')
  directiveLib = await server.ssrLoadModule('/src/lib/directive.ts')
  calls = (await server.ssrLoadModule('/src/lib/api.ts')).__calls
  ctrl = (await server.ssrLoadModule('/src/lib/api.ts')).__ctrl
  memory = (await server.ssrLoadModule('/src/lib/view-memory.ts')).__memory
  installDOM()
})

beforeEach(() => { calls.length = 0; ctrl.busy = false })
afterEach(async () => { await act(async () => { renderer?.unmount(); renderer = undefined }) })
after(async () => { await server?.close(); restoreDOM() })

const flush = () => new Promise((resolve) => setTimeout(resolve, 0))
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
const send = () => renderer!.root.findAll((n: ReactTestInstance) => n.props['aria-label'] === '发送')[0]

test('占线 409：输入框上方一行报占线，草稿保留，可改后重发', async () => {
  ctrl.busy = true
  await act(async () => { renderer = create(React.createElement(CommanderComposer, {})) })
  const textarea = () => renderer!.root.findByType('textarea')
  await act(async () => { textarea().props.onChange({ target: { value: '现在进展如何', selectionStart: 6 } }) })
  await act(async () => { send().props.onClick(); await flush() })
  assert.equal(calls.length, 1, '请求发出去了')
  const alerts = () => renderer!.root.findAll((n: ReactTestInstance) => n.props.role === 'alert')
  assert.equal(alerts().length, 1, '只有一条错误行')
  assert.ok(alerts()[0].props.className.includes('mb-2'), '错误行在输入框上方（下边距朝输入框）')
  assert.ok(visible(alerts()[0]).join('').includes('已有对话轮在跑'), '占线按服务器原因说，一句')
  assert.equal(textarea().props.value, '现在进展如何', '草稿保留，操作员改一改就能重发')

  // 不再占线：重发成功，草稿清掉，错误行消失。
  ctrl.busy = false
  await act(async () => { send().props.onClick(); await flush() })
  assert.equal(calls.length, 2)
  assert.equal(alerts().length, 0, '成功后错误行消失')
  assert.equal(textarea().props.value, '')
})

test('传输失败后的重试复用同一幂等键；内容变了换新键', async () => {
  // 第一次发送被占线拒绝：草稿与键都保留，重试同内容复用同键——传输重试
  // 不会写出第二条记录；内容变了才换新键。
  ctrl.busy = true
  await act(async () => { renderer = create(React.createElement(CommanderComposer, {})) })
  const textarea = () => renderer!.root.findByType('textarea')
  await act(async () => { textarea().props.onChange({ target: { value: '第一条', selectionStart: 3 } }) })
  await act(async () => { send().props.onClick(); await flush() })
  assert.equal(calls.length, 1)
  const first = calls[0].idempotency_key
  ctrl.busy = false
  await act(async () => { send().props.onClick(); await flush() })
  assert.equal(calls[1].idempotency_key, first, '重试同内容复用同键')
  // 成功发送清掉键；再发新内容是新键。
  await act(async () => { textarea().props.onChange({ target: { value: '第二条', selectionStart: 3 } }) })
  await act(async () => { send().props.onClick(); await flush() })
  assert.notEqual(calls[2].idempotency_key, first, '新内容换新键')
})

test('回显行与投影同条按事件 id 交还：对话框回执造的行、投影推来的行，合起来只有一行', async () => {
  const echo = lane.chatEchoConversationMessage('m_chat9', '刚发的话')
  assert.equal(echo.key, 'm_chat9')
  assert.equal(echo.eventID, 'm_chat9', '对话回执的 message_id 是应用事件 id')
  assert.equal(echo.side, 'operator')
  // 投影行的键是 IOA 传输 id，但带着同一个事件 id：合并时按事件 id 认出同一条。
  const projected = [{
    key: 'ioa-77', eventID: 'm_chat9', side: 'operator', body: '刚发的话',
    createdAt: '2026-12-16T01:00:00Z', status: 'delivered', statusLabel: '收件箱已接收', statusHint: '', kindLabel: '',
  }]
  const merged = lane.mergeConversationEcho(projected, [echo])
  assert.equal(merged.length, 1, '投影已在：回显行让位')
  assert.equal(merged[0].key, 'ioa-77', '留下的是 durable 副本')
  // 投影还没到：回显行先顶上。
  assert.equal(lane.mergeConversationEcho([], [echo]).length, 1)
})

test('幂等键机制沿用下发的指纹规则', () => {
  const state = { fingerprint: '', key: '' }
  const gen = () => 'k1'
  const a = directiveLib.directiveKeyFor(state, directiveLib.directiveFingerprint({ text: 'x', target: 'commander', intentID: '' }), gen)
  assert.equal(a.key, 'k1')
  assert.equal(directiveLib.directiveKeyFor(a, directiveLib.directiveFingerprint({ text: 'x', target: 'commander', intentID: '' }), gen), a, '同指纹复用同键')
  const b = directiveLib.directiveKeyFor(a, directiveLib.directiveFingerprint({ text: 'y', target: 'commander', intentID: '' }), gen)
  assert.equal(b.key, 'k1', '指纹变了换新键')
})
