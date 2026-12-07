// 项目设置进了项目壳（?view=settings）：侧栏列项目，`?project=` 选要编辑的
// 项目。锁定两条行为——缺省编辑当前所在项目（不落在别的项目上）；点击侧栏
// 另一项目会写 ?project= 并换成对应卡片，而不是只改本地状态（刷新/分享链接
// 后选择还在）。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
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
    id, name, created: '2026-01-01T00:00:00Z',
    intents: 0, facts: 0, evidence: 0, running: 0, max_runs_effective: 4,
  }
}

before(async () => {
  server = await createTestServer({
    root: fileURLToPath(new URL('..', import.meta.url)),
  })
  ProjectSettings = (await server.ssrLoadModule('/src/views/ProjectSettings.tsx')).ProjectSettings
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  api.projectIndex = async () => ({
    projects: [project('p_alpha', 'Alpha'), project('p_beta', 'Beta')],
    max_runs: 4, round_timeout_seconds: 900,
  })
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
const row = (name: string) => renderer!.root.findAllByType('button').find(node => node.findAllByType('span').some(span => span.children.includes(name)))

test('project settings opens on the project the shell is in, not another one', async () => {
  await act(async () => { renderer = create(React.createElement(ProjectSettings, {current: 'p_alpha'})) })
  assert.ok(input('Alpha 的执行者并发'), 'the current project must be the edited one by default')
  assert.equal(input('Beta 的执行者并发'), undefined)
})

test('picking another project in the sidebar deep-links through ?project=', async () => {
  await act(async () => { renderer = create(React.createElement(ProjectSettings, {current: 'p_alpha'})) })
  await act(async () => { row('Beta')!.props.onClick() })
  assert.equal(window.location.search, '?view=settings&project=p_beta',
    'the selection must be in the URL so reload and Back keep it')
  assert.ok(input('Beta 的执行者并发'))
  assert.equal(input('Alpha 的执行者并发'), undefined)
})

test('an explicit ?project= names the edited project and an unknown one falls back', async () => {
  window.location.search = '?view=settings&project=p_beta'
  await act(async () => { renderer = create(React.createElement(ProjectSettings, {current: 'p_alpha'})) })
  assert.ok(input('Beta 的执行者并发'), 'the explicit record param wins over the shell project')
  await act(async () => { renderer!.unmount() })
  window.location.search = '?view=settings&project=p_gone'
  await act(async () => { renderer = create(React.createElement(ProjectSettings, {current: 'p_alpha'})) })
  assert.ok(input('Alpha 的执行者并发'), 'a stale project id must not blank the page')
})
