// 审批记录 tab 与视图的契约。源码锁部分照 console-wiring 的做法：只锁装配
// 本身（tab 在哪、URL 参数怎么驱动、默认页签不动）；真实布局与滚动表现由
// 浏览器逐档宽度核对。渲染部分照 vulns-ui 的做法：vite SSR 加载真实组件，
// mock api 后断言空态与一条记录的展示。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { installFormElementShim } from './helpers/dom.ts'

const read = (rel: string) => readFile(fileURLToPath(new URL(`../${rel}`, import.meta.url)), 'utf8')

test('决策页挂审批记录 tab：URL 参数驱动，默认仍停在决策', async () => {
  const commander = await read('src/views/CommanderView.tsx')
  assert.match(commander, /id: 'approvals'/, 'tab 列表里要有 approvals')
  assert.match(commander, /label: '审批记录'/, 'tab 文案是审批记录')
  assert.match(commander, /<ApprovalRecords \/>/, 'approvals 页签渲染 ApprovalRecords')

  const graph = await read('src/views/GraphView.tsx')
  // URL 是唯一状态源：tab 白名单必须收编新 id，否则 ?tab=approvals 会被当成
  // 非法值回落默认页签。
  assert.match(graph, /COMMANDER_TABS = \['decisions', 'inbox', 'memory', 'approvals'\] as const satisfies readonly CommanderTab\[\]/)
  // 旧 view id 别名与 decisions/memory 一并登记，直达链接才进得了这一页。
  assert.match(graph, /approvals: \{ view: 'commander', tab: 'approvals' \}/)
  // 默认页签不动：老用户打开决策页仍先看到决策。
  assert.match(graph, /commander: \{ tabs: COMMANDER_TABS, default: 'decisions' \}/)
})

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let ApprovalRecords: React.ComponentType
let api: any
let fmtTime: (iso?: string, timeZone?: string) => string
const storage = new Map<string, string>()

function renderedText(node: any): string {
  if (typeof node === 'string') return node
  return ((node?.children ?? []) as any[]).map(renderedText).join('')
}

before(async () => {
  installFormElementShim()
  server = await createTestServer({
    root: fileURLToPath(new URL('..', import.meta.url)),
  })
  ApprovalRecords = (await server.ssrLoadModule('/src/views/ApprovalRecords.tsx')).ApprovalRecords
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  fmtTime = (await server.ssrLoadModule('/src/lib/format.ts')).fmtTime
  const listeners = new Map<string, Set<() => void>>()
  const applyURL = (url: string) => {
    const next = new URL(url, 'http://console.test')
    window.location.pathname = next.pathname
    window.location.search = next.search
    window.location.hash = next.hash
  }
  Object.defineProperty(globalThis, 'window', { configurable: true, value: {
    location: { pathname: '/g/', search: '', hash: '', origin: 'http://console.test' },
    history: { pushState(_s: unknown, _t: string, url: string) { applyURL(url) }, replaceState(_s: unknown, _t: string, url: string) { applyURL(url) } },
    sessionStorage: { getItem: (key: string) => storage.get(key) ?? null, setItem: (key: string, value: string) => storage.set(key, value) },
    setTimeout, clearTimeout,
    addEventListener(type: string, fn: () => void) {
      const set = listeners.get(type) ?? new Set<() => void>()
      set.add(fn)
      listeners.set(type, set)
    },
    removeEventListener(type: string, fn: () => void) { listeners.get(type)?.delete(fn) },
    dispatchEvent(event: { type: string }) { for (const fn of listeners.get(event.type) ?? []) fn(); return true },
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

const oneRecord = [{
  time: '2026-12-08T00:00:00Z',
  run_id: 'r_record1',
  session_id: 'sess-1',
  operation_id: 'op-1',
  tool: 'bash',
  arguments_text: '{"command":"nmap -sV 10.0.0.1"}',
  approve: false,
  reason: '目标不在范围内',
}]

test('空态只有标题：为什么是空的由标题回答，没有预言式描述与加载更多', async () => {
  api.guardrailRecords = async () => ({ records: [], has_more: false })
  await act(async () => { renderer = create(React.createElement(ApprovalRecords)) })
  const text = JSON.stringify(renderer!.toJSON())
  assert.ok(text.includes('还没有审批记录'), '空态标题')
  // UI DESIGN.md §8.2：描述只回答「为什么是空的、下一步点哪里」；标题已
  // 回答了为什么是空的，预言「之后会显示什么」的描述删掉后不得回潮。
  assert.ok(!text.includes('处理待审批的工具调用后会出现在这里'), '预言式描述不得回潮')
  assert.ok(!text.includes('加载更多'), '没有更多时不显示加载更多')
})

test('还有更多时列表末尾出现加载更多，翻页把 limit 抬高一档重取', async () => {
  const calls: number[] = []
  api.guardrailRecords = async (limit: number) => {
    calls.push(limit)
    return { records: oneRecord, has_more: true }
  }
  await act(async () => { renderer = create(React.createElement(ApprovalRecords)) })
  assert.ok(JSON.stringify(renderer!.toJSON()).includes('加载更多'), 'has_more 时显示加载更多')

  const more = renderer!.root.findAllByType('button').find((node) => renderedText(node).includes('加载更多'))!
  await act(async () => { more.props.onClick() })
  await act(async () => {}) // 让翻页请求落地
  assert.deepEqual(calls, [50, 100], '翻页从默认 50 抬到 100 重取')
})

test('一条记录：列表给出工具、决定徽标与等宽时间，点行出现参数全文、理由、会话与运行', async () => {
  api.guardrailRecords = async () => ({ records: oneRecord, has_more: false })
  await act(async () => { renderer = create(React.createElement(ApprovalRecords)) })
  let text = JSON.stringify(renderer!.toJSON())
  for (const want of ['bash', '拒绝', fmtTime(oneRecord[0].time)]) {
    assert.ok(text.includes(want), `列表应展示 ${want}`)
  }
  assert.ok(!text.includes('nmap'), '未选行时参数不出现在详情里')

  // 点行：详情展示参数全文、理由、会话 ID 与运行 ID。参数里的引号在
  // JSON.stringify 的树序列化里会被转义，所以断言用不带引号的片段。
  const row = renderer!.root.findAllByType('button').find((node) => renderedText(node).includes('bash'))!
  await act(async () => { row.props.onClick() })
  text = JSON.stringify(renderer!.toJSON())
  for (const want of ['nmap -sV 10.0.0.1', '目标不在范围内', 'sess-1', 'r_record1', '会话 ID', '运行 ID']) {
    assert.ok(text.includes(want), `详情应展示 ${want}`)
  }
})

test('读取失败：同一错误只有一个出口，destructive Callout 带重试', async () => {
  api.guardrailRecords = async () => { throw new Error('网络断了') }
  await act(async () => { renderer = create(React.createElement(ApprovalRecords)) })
  const text = JSON.stringify(renderer!.toJSON())
  assert.equal((text.match(/读取审批记录失败/g) ?? []).length, 1, '同一错误一个出口')
  assert.ok(text.includes('网络断了'), '错误信息上屏')
  assert.ok(text.includes('重试'), '错误带重试')
})
