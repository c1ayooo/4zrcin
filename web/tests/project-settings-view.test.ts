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

before(async () => {
  server = await createTestServer({
    root: fileURLToPath(new URL('..', import.meta.url)),
  })
  ProjectSettings = (await server.ssrLoadModule('/src/views/ProjectSettings.tsx')).ProjectSettings
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  api.projectIndex = async () => projectIndex()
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
  assert.ok(input('Alpha 的执行者并发'), 'the shell project must be the edited one')
  assert.equal(input('Beta 的执行者并发'), undefined)
  assert.equal(window.location.search, '?view=settings&project=p_beta', 'the page must not navigate to another project')
  assert.match(pageText(), /Alpha 范围/)
  assert.match(pageText(), /Alpha 简报/)
  assert.doesNotMatch(pageText(), /Beta 范围/)
  assert.doesNotMatch(pageText(), /Beta 简报/)
})

test('the current project page aggregates ledger counts and effective defaults', async () => {
  await act(async () => { renderer = create(React.createElement(ProjectSettings, {current: 'p_alpha'})) })
  const page = pageText()
  for (const label of ['项目概览', '派发默认值', '意图', '事实', '证据', '执行中', '生效并发', '单轮时限', '创建日期']) {
    assert.match(page, new RegExp(label), `${label} must be visible on the current-project page`)
  }
  assert.match(page, /15m/, 'the instance round timeout is shown when the project inherits it')
})

test('a zero project round-timeout override is shown as unlimited', async () => {
  api.projectIndex = async () => projectIndex([{ ...project('p_alpha', 'Alpha'), round_timeout: '0' }])
  await act(async () => { renderer = create(React.createElement(ProjectSettings, {current: 'p_alpha'})) })
  assert.match(pageText(), /不限/, 'a zero project override means no cap, not the literal 0')
  assert.match(pageText(), /项目覆盖/, 'the overview must say the unlimited value is a project override')
})

test('the overview metrics fill two rows of three instead of leaving a ragged cell', async () => {
  // 七个指标放在四列里会让最后一行只剩一个，宽屏上右边空一格。执行中已由页头
  // 徽标表达，这里保持六个指标、三列两行。
  await act(async () => { renderer = create(React.createElement(ProjectSettings, {current: 'p_alpha'})) })
  const page = pageText()
  for (const label of ['意图', '事实', '证据', '生效并发', '单轮时限', '创建日期']) {
    assert.equal(page.split(`"${label}"`).length - 1, 1, `${label} must be one metric tile`)
  }
  assert.equal(page.split('执行中').length - 1, 1, '执行中 stays the header badge, not a seventh tile')
})

test('the page uses Page’s own gutter instead of adding a second one', async () => {
  // Page 默认滚动容器已经带 pageGutter；页面内容再加一次会把左右留白翻倍，
  // 和别的页面错位。旧实现用 scroll={false} 才需要自己补 gutter。
  const source = await readFile(fileURLToPath(new URL('../src/views/ProjectSettings.tsx', import.meta.url)), 'utf8')
  assert.doesNotMatch(source, /\bpageGutter\b/, 'Page scroll already supplies the horizontal gutter')
})

test('a shell project missing from the index shows an empty state, not another project', async () => {
  window.location.search = '?view=settings&project=p_beta'
  await act(async () => { renderer = create(React.createElement(ProjectSettings, {current: 'p_gone'})) })
  assert.equal(input('Alpha 的执行者并发'), undefined)
  assert.equal(input('Beta 的执行者并发'), undefined)
  assert.match(pageText(), /当前项目不可用/)
})
