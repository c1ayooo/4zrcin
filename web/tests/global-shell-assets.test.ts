// 资产库是项目所属的（docs/assets.md）：全局导航不再有「资产库」这一项，
// /g/?view=assets 这种旧深链接落到默认页（态势），而不是一个还读实例库的
// 全局页。此前全局壳有 8 项导航与对应的 PAGE_LOADERS / 渲染分支；撤掉入口
// 后，任何遗漏（导航项还在、加载器还在、渲染分支还在）都会在这里现形。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { confirmYesPlugin } from './helpers/confirm-yes.ts'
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
  // 全局壳 lazy 挂载漏洞库页：VulnSheet 的「按证据补写」走 useConfirm，测试
  // DOM shim 开不了 Radix portal，确认框 stub 成 resolve(true)（helpers/confirm-yes.ts）。
  server = await createTestServer({
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [{ ...confirmYesPlugin }],
  })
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

test('全局壳：导航没有「资产库」，view=assets 落到态势而不是库页', async () => {
  api.projectIndex = async () => ({ projects: [], skipped_projects: [] })
  api.fleet = async () => ({ projects: [] })

  const text = await renderShell('?view=assets')

  assert.ok(!text.includes('资产库'), '全局导航不应再有资产库入口')
  assert.ok(!text.includes('库里还没有资产'), 'view=assets 不该落到资产库页')
  assert.ok(!text.includes('模型连接'), 'view=assets 也不该落到设置页（兜底分支错位）')
})

test('全局壳：相邻导航项的落点不变', async () => {
  api.projectIndex = async () => ({ projects: [], skipped_projects: [] })
  api.vulns = async () => ({ vulns: [], total: 0, matched: 0 })

  const vulns = await renderShell('?view=vulns')
  assert.ok(!vulns.includes('库里还没有资产'), 'view=vulns 不该落到资产库')
  assert.ok(!vulns.includes('模型连接'), 'view=vulns 不该落到设置页')

  const fleet = await renderShell('?view=fleet')
  assert.ok(!fleet.includes('库里还没有资产'), 'view=fleet 不该落到资产库')
})
