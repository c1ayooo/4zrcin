// 项目设置页只呈现当前项目：项目概览与派发默认值汇总在一页，既不列实例上的
// 全部项目，也不读 ?project=。外壳负责跨项目切换；本页跟随 shell 的当前项目。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let ProjectSettings: any, api: any
const storage = new Map<string, string>()
const listeners = new Map<string, Set<() => void>>()
const oldWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const oldDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')

function project(id: string, name: string) {
  return {
    id, name, scope: `${name} 范围`, description: `${name} 简报`,
    created: '2026-01-01T00:00:00Z',
    intents: 3, facts: 5, evidence: 7, running: 2, max_runs_effective: 4,
  }
}

const defaultProjects = [project('p_alpha', 'Alpha'), project('p_beta', 'Beta')]
const projectIndex = (list = defaultProjects) => ({
  projects: list, max_runs: 4, round_timeout_seconds: 900,
})
// 页面现在还会读三份文档、目标、围栏、出口、运行窗口与 WAF 识别：各自一个接口，测试里逐项给答案。
const documents = () => ({ documents: {
  scope: { revision: 2, updated_at: '2026-01-02T00:00:00Z', updated_by: 'operator',
    text: 'portal.example.test\n只读账号，测试窗口在工作时间外。' },
  goal: { revision: 3, goal_id: 'g_alpha', text: '拿到至少一个可复现的控制点。' },
  constraints: { revision: 1, text: '不要删除或修改真实数据。' },
} })
const goals = () => [{ id: 'g_alpha', statement: '拿到至少一个可复现的控制点。', met: false }]
const fenceRules = (overrides: Record<string, unknown> = {}) => ({
  configured: true, revision: 5,
  set: {
    enabled: true, shadow: false, default_action: 'record',
    rules: [{ id: 'r1', action: 'block', method: '*', host: 'outside.test', path_prefix: '/' }],
    command: { enabled: false, default_action: 'review', rules: [] },
    ...overrides,
  },
})
const egressProxy = () => ({ configured: false, revision: 0, enabled: false })
const runWindow = (cfg: Record<string, unknown> | null = null) => ({ run_window: cfg })
const wafPolicy = (cfg: Record<string, unknown> | null = null) => ({ waf_policy: cfg })

before(async () => {
  server = await createTestServer({
    root: fileURLToPath(new URL('..', import.meta.url)),
  })
  ProjectSettings = (await server.ssrLoadModule('/src/views/ProjectSettings.tsx')).ProjectSettings
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  api.projectIndex = async () => projectIndex()
  api.documents = async () => documents()
  api.goals = async () => goals()
  api.scopeRules = async () => fenceRules()
  api.egressProxy = async () => egressProxy()
  api.runWindow = async () => runWindow()
  api.wafPolicy = async () => wafPolicy()
  const applyURL = (url: string) => {
    const next = new URL(url, 'http://console.test')
    window.location.pathname = next.pathname
    window.location.search = next.search
    window.location.hash = next.hash
  }
  Object.defineProperty(globalThis, 'window', {configurable: true, value: {
    location: {pathname: '/p/alpha/', search: '?view=settings', hash: '', origin: 'http://console.test'},
    history: {pushState(_state: unknown, _title: string, url: string) { applyURL(url) }, replaceState(_state: unknown, _title: string, url: string) { applyURL(url) }},
    sessionStorage: {getItem: (key: string) => storage.get(key) ?? null, setItem: (key: string, value: string) => storage.set(key, value)},
    setTimeout, clearTimeout,
    addEventListener(type: string, fn: () => void) {
      const set = listeners.get(type) ?? new Set<() => void>()
      set.add(fn)
      listeners.set(type, set)
    },
    removeEventListener(type: string, fn: () => void) { listeners.get(type)?.delete(fn) },
    dispatchEvent(event: {type: string}) { for (const fn of listeners.get(event.type) ?? []) fn(); return true },
  }})
  Object.defineProperty(globalThis, 'document', {configurable: true, value: {
    visibilityState: 'visible', addEventListener() {}, removeEventListener() {},
  }})
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
  storage.clear()
  listeners.clear()
  api.projectIndex = async () => projectIndex()
  api.documents = async () => documents()
  api.goals = async () => goals()
  api.scopeRules = async () => fenceRules()
  api.egressProxy = async () => egressProxy()
  api.runWindow = async () => runWindow()
  api.wafPolicy = async () => wafPolicy()
  window.location.pathname = '/p/alpha/'
  window.location.search = '?view=settings'
  window.location.hash = ''
})

after(async () => {
  if (oldWindow) Object.defineProperty(globalThis, 'window', oldWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  if (oldDocument) Object.defineProperty(globalThis, 'document', oldDocument)
  else Reflect.deleteProperty(globalThis, 'document')
  await server.close()
})

const input = (label: string) => renderer!.root.findAllByType('input').find(node => node.props['aria-label'] === label)
const pageText = () => JSON.stringify(renderer!.toJSON())

test('project settings shows only the shell project even when ?project= names another', async () => {
  // 旧页把 ?project= 当选择器：共享一个指向别的项目链接会改到别的项目。
  // 现在参数只是历史残留，页面仍编辑 shell 当前项目且不改写 URL。
  window.location.search = '?view=settings&project=p_beta'
  await act(async () => { renderer = create(React.createElement(ProjectSettings, {current: 'p_alpha'})) })
  assert.ok(input('Alpha 的executor并发'), 'the shell project must be the edited one')
  assert.equal(input('Beta 的executor并发'), undefined)
  assert.equal(window.location.search, '?view=settings&project=p_beta', 'the page must not navigate to another project')
  assert.match(pageText(), /Alpha 范围/)
  assert.match(pageText(), /Alpha 简报/)
  assert.doesNotMatch(pageText(), /Beta 范围/)
  assert.doesNotMatch(pageText(), /Beta 简报/)
})

test('the current project page shows the effective dispatch defaults', async () => {
  await act(async () => { renderer = create(React.createElement(ProjectSettings, {current: 'p_alpha'})) })
  const page = pageText()
  for (const label of ['项目概览', '派发默认值', '生效并发', '单轮时限', '创建日期']) {
    assert.match(page, new RegExp(label), `${label} must be visible on the current-project page`)
  }
  assert.match(page, /15m/, 'the instance round timeout is shown when the project inherits it')
  // 账本计数留在页头条里，概览不再排一遍同一组数字。
  assert.doesNotMatch(page, /"意图"/, 'the overview must not repeat the header counters')
})

test('a zero project round-timeout override is shown as unlimited', async () => {
  api.projectIndex = async () => projectIndex([{ ...project('p_alpha', 'Alpha'), round_timeout: '0' }])
  await act(async () => { renderer = create(React.createElement(ProjectSettings, {current: 'p_alpha'})) })
  assert.match(pageText(), /不限/, 'a zero project override means no cap, not the literal 0')
  assert.match(pageText(), /项目覆盖/, 'the overview must say the unlimited value is a project override')
})

test('the overview keeps one row of three policy tiles', async () => {
  // 六块指标里前三块和页头条的意图/事实/证据重复；概览只留派发参数与创建日期，
  // 三列一行排满，不留空格子。
  await act(async () => { renderer = create(React.createElement(ProjectSettings, {current: 'p_alpha'})) })
  const page = pageText()
  for (const label of ['生效并发', '单轮时限', '创建日期']) {
    assert.equal(page.split(`"${label}"`).length - 1, 1, `${label} must be one metric tile`)
  }
  assert.equal(page.split('执行中').length - 1, 1, '执行中 stays the header badge, not a metric tile')
})

test('the page gathers the task definition, the fence and the egress proxy', async () => {
  // 这一页回答的是"这单是什么、会拒绝什么、从哪出去"：三份文本给摘要，
  // 围栏与出口给状态，各自一个接口。
  await act(async () => { renderer = create(React.createElement(ProjectSettings, {current: 'p_alpha'})) })
  const page = pageText()
  for (const label of ['任务定义', '起点', '目标', '约束', '范围规则', '出口代理', '运行窗口', 'WAF 识别', '派发默认值']) {
    assert.match(page, new RegExp(label), `${label} must be on the page`)
  }
  assert.match(page, /portal\.example\.test/, 'the 起点 summary shows the brief text')
  assert.match(page, /拿到至少一个可复现的控制点/, 'the 目标 summary shows the goal statement')
  assert.match(page, /第 2 版/, 'each document names the revision it read')
})

test('the overview says whether the fence is actually enforcing', async () => {
  // 未配置 = 节点拿不到任何围栏扩展，这是"能不能继续跑"的第一条事实。
  api.scopeRules = async () => ({ configured: false, revision: 0 })
  await act(async () => { renderer = create(React.createElement(ProjectSettings, {current: 'p_alpha'})) })
  assert.match(pageText(), /"children":\["围栏 ","未配置"\]/, 'an unconfigured fence must be called out')

  await act(async () => { renderer?.unmount() })
  api.scopeRules = async () => fenceRules({ enabled: false })
  await act(async () => { renderer = create(React.createElement(ProjectSettings, {current: 'p_alpha'})) })
  assert.match(pageText(), /"children":\["围栏 ","已停用"\]/, 'a disabled table must not read as enforcing')
})

test('the overview carries the current goal status', async () => {
  await act(async () => { renderer = create(React.createElement(ProjectSettings, {current: 'p_alpha'})) })
  assert.match(pageText(), /"children":\["目标 ","进行中"\]/,
    'an open goal is 进行中, not silently green')

  await act(async () => { renderer?.unmount() })
  api.goals = async () => [{ id: 'g_alpha', statement: '拿到至少一个可复现的控制点。', met: true, receipt_stale: true }]
  await act(async () => { renderer = create(React.createElement(ProjectSettings, {current: 'p_alpha'})) })
  assert.match(pageText(), /"children":\["目标 ","收据失效"\]/,
    'a met goal whose cited facts changed must say so')
})

test('the fence and egress editors live on this page, not on 项目文档', async () => {
  // 一份资源一个编辑入口：设置页拿页面已经取到的数据渲染卡片本体，文档页只剩
  // 三份文本，不再挂第二份围栏/出口编辑器。
  const page = await readFile(fileURLToPath(new URL('../src/views/ProjectSettings.tsx', import.meta.url)), 'utf8')
  assert.match(page, /<ScopeRulesPanel scope=\{scope\}/)
  assert.match(page, /<EgressProxyPanel egress=\{egress\}/)
  assert.match(page, /<WafPolicyPanel settings=\{wafPolicy\}/)
  const docs = await readFile(fileURLToPath(new URL('../src/views/Documents.tsx', import.meta.url)), 'utf8')
  assert.doesNotMatch(docs, /ScopeRulesCard|EgressProxyCard/, 'the documents page must not mount a second editor')
})

test('the page uses Page’s own gutter instead of adding a second one', async () => {
  // 横向页边只有外壳一处；页面内容再加一次会把左右留白翻倍，
  // 和别的页面错位。旧实现用 scroll={false} 才需要自己补 gutter。
  const source = await readFile(fileURLToPath(new URL('../src/views/ProjectSettings.tsx', import.meta.url)), 'utf8')
  assert.doesNotMatch(source, /\bpageGutter\b/, 'the shell supplies the horizontal edge; a page must not add one')
})

test('a shell project missing from the index shows an empty state, not another project', async () => {
  window.location.search = '?view=settings&project=p_beta'
  await act(async () => { renderer = create(React.createElement(ProjectSettings, {current: 'p_gone'})) })
  assert.equal(input('Alpha 的executor并发'), undefined)
  assert.equal(input('Beta 的executor并发'), undefined)
  assert.match(pageText(), /当前项目不可用/)
})
