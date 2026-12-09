// 全局壳的渲染分支必须接上导航里登记的每一页：侧栏点「资产库」，落下的应是资产库，
// 不是兜底的设置页。此前 PAGE_LOADERS 与导航项都有 assets，渲染 switch 里却没有这一
// 支——导航高亮「资产库」、内容是「设置」（对组合构建做截图走查时发现）。组件级测试
// 直接渲染 AssetLibrary，看不见这一层，所以这条从壳渲染起。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { installFormElementShim } from './helpers/dom.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let GlobalShell: React.ComponentType
let api: any
const storage = new Map<string, string>()

function renderedText(node: any): string {
  if (typeof node === 'string') return node
  return ((node?.children ?? []) as any[]).map(renderedText).join('')
}

async function renderShell(search: string): Promise<string> {
  window.location.search = search
  await act(async () => { renderer = create(React.createElement(GlobalShell)) })
  // 懒加载的分片与页面自己的数据加载各让一轮。
  for (let i = 0; i < 4; i++) await act(async () => { await new Promise(resolve => setTimeout(resolve, 30)) })
  return renderedText(renderer!.toJSON())
}

before(async () => {
  installFormElementShim()
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  GlobalShell = (await server.ssrLoadModule('/src/views/GlobalShell.tsx')).GlobalShell
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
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
    setTimeout, clearTimeout, setInterval, clearInterval,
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
  window.location.search = ''
})

after(async () => {
  const descriptor = Object.getOwnPropertyDescriptor(globalThis, 'window')
  if (descriptor && 'configurable' in descriptor) {
    Object.defineProperty(globalThis, 'window', { configurable: true, value: undefined })
    Reflect.deleteProperty(globalThis, 'window')
  }
  await server.close()
})

test('全局壳：view=assets 渲染资产库，不是兜底的设置页', async () => {
  api.projectIndex = async () => ({ projects: [], skipped_projects: [] })
  api.assetLibraryTree = async () => ({ roots: [], meta: { mirrored: 0, skipped: 0, failed: 0 } })

  const text = await renderShell('?view=assets')

  assert.ok(text.includes('库里还没有资产'), 'view=assets 应渲染资产库的库面板')
  assert.ok(!text.includes('模型连接'), 'view=assets 落到了设置页（渲染 switch 缺 assets 分支）')
})

test('全局壳：加分支不改变相邻导航项的落点', async () => {
  api.projectIndex = async () => ({ projects: [], skipped_projects: [] })
  api.vulns = async () => ({ vulns: [], total: 0, matched: 0 })

  const vulns = await renderShell('?view=vulns')
  assert.ok(!vulns.includes('库里还没有资产'), 'view=vulns 不该落到资产库')
  assert.ok(!vulns.includes('模型连接'), 'view=vulns 不该落到设置页')

  const fleet = await renderShell('?view=fleet')
  assert.ok(!fleet.includes('库里还没有资产'), 'view=fleet 不该落到资产库')
})
