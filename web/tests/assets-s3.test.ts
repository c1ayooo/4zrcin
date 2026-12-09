// assets-S3 修复的渲染契约：
// - 登记被 block（403）时，界面显示的是服务端那句原因，不是「HTTP 403」
//   （mock fetch 回 403+error，走真实 api.ts 的错误提取）。
// - 详情请求失败在抽屉里按错误显示，不冒充「候选登记、无来源」。
// - 空态只答为什么是空的，行为描述（「会自动镜像进库」）不回潮。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { installFormElementShim } from './helpers/dom.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let Assets: React.ComponentType
let api: any
const storage = new Map<string, string>()

function renderedText(node: any): string {
  if (typeof node === 'string') return node
  return ((node?.children ?? []) as any[]).map(renderedText).join('')
}

before(async () => {
  installFormElementShim()
  server = await createTestServer({
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [{
      name: 'zrcin-test:inline-sheet',
      enforce: 'pre',
      transform(_, id) {
        if (!id.endsWith('/packages/ui/src/sheet.tsx')) return
        return `
          import { createElement } from 'react'
          export const Sheet = ({open, children}) => open ? children : null
          export const SheetTrigger = 'button'
          export const SheetClose = 'button'
          export const SheetContent = ({children}) => createElement('div', null, children)
          export const SheetHeader = 'header'
          export const SheetFooter = 'footer'
          export const SheetTitle = 'h2'
          export const SheetDescription = 'p'
        `
      },
    }],
  })
  Assets = (await server.ssrLoadModule('/src/views/Assets.tsx')).Assets
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  const listeners = new Map<string, Set<() => void>>()
  const applyURL = (url: string) => {
    const next = new URL(url, 'http://console.test')
    window.location.pathname = next.pathname
    window.location.search = next.search
    window.location.hash = next.hash
  }
  Object.defineProperty(globalThis, 'window', { configurable: true, value: {
    location: { pathname: '/p/fixture/', search: '', hash: '', origin: 'http://console.test' },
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
})

after(async () => {
  const descriptor = Object.getOwnPropertyDescriptor(globalThis, 'window')
  if (descriptor && 'configurable' in descriptor) {
    Object.defineProperty(globalThis, 'window', { configurable: true, value: undefined })
    Reflect.deleteProperty(globalThis, 'window')
  }
  await server.close()
})

const rootAsset = {
  id: 1, type: 'root_domain', key: 'root:example.com', label: 'example.com',
  parent_id: 0, first_seen: '2026-12-09T00:00:00Z', last_seen: '2026-12-09T00:00:00Z',
}

const oneGroupMembers = () => ({
  groups: [{ asset: rootAsset, children: [] }],
  coverage: { tested: 1, untested: 0, outside: 0 },
  truncated: false,
  meta: { mirrored: 1, skipped: 0, failed: 0 },
})

test('登记被 block 时界面显示服务端的原因，不是「HTTP 403」', async () => {
  api.assetMembers = async () => ({ groups: [], coverage: { tested: 0, untested: 0, outside: 0 }, truncated: false })
  api.assetCandidates = async () => ({ candidates: [{
    id: 7, origin: 'probe', raw: 'offlimits.example.com', status: 'evaluated',
    priority: 1, review_hits: [],
  }] })
  const originalFetch = globalThis.fetch
  globalThis.fetch = (async (_url: any, init: any) => {
    // 真实 api.ts 的错误提取只认 body 的 error 字段——没有它就显示 HTTP 403。
    return new Response(JSON.stringify({
      status: 'evaluated',
      error: '登记被范围判定拦截：subdomain offlimits.example.com（命中测试范围规则 R2（offlimits.example.com））',
    }), { status: 403 })
  }) as any
  try {
    await act(async () => { renderer = create(React.createElement(Assets)) })
    // 候选行只在「候选」Chip 下渲染。
    const chip = renderer!.root.findAllByType('button').find((node) => renderedText(node) === '候选')
    assert.ok(chip, '候选 Chip 存在')
    await act(async () => { chip!.props.onClick() })
    await act(async () => {})
    const button = renderer!.root.findAllByType('button').find((node) => renderedText(node) === '登记')
    assert.ok(button, '登记按钮存在')
    await act(async () => { button!.props.onClick() })
    await act(async () => {})
    const text = JSON.stringify(renderer!.toJSON())
    assert.ok(text.includes('登记被范围判定拦截'), '服务端原因上屏')
    assert.ok(text.includes('R2'), '规则名上屏')
    assert.ok(!text.includes('HTTP 403'), '不再显示裸状态码')
  } finally {
    globalThis.fetch = originalFetch
  }
})

test('详情请求失败按错误显示，不冒充「候选登记、无来源」', async () => {
  api.assetMembers = async () => oneGroupMembers()
  api.assetCandidates = async () => ({ candidates: [] })
  api.assetDetail = async (_id: number) => { throw new Error('详情加载失败') }
  await act(async () => { renderer = create(React.createElement(Assets)) })
  const row = renderer!.root.findAllByType('button').find((node) => renderedText(node).includes('example.com'))
  assert.ok(row, '根资产行可点开')
  await act(async () => { row!.props.onClick() })
  await act(async () => {})
  const text = JSON.stringify(renderer!.toJSON())
  assert.ok(text.includes('详情加载失败'), '失败原因上屏')
  assert.ok(!text.includes('来自候选登记'), '失败不冒充成无来源')
})

test('空态只答为什么是空的，行为描述不回潮', async () => {
  api.assetMembers = async () => ({ groups: [], coverage: { tested: 0, untested: 0, outside: 0 }, truncated: false, meta: { mirrored: 0, skipped: 0, failed: 0 } })
  api.assetCandidates = async () => ({ candidates: [] })
  await act(async () => { renderer = create(React.createElement(Assets)) })
  const text = JSON.stringify(renderer!.toJSON())
  assert.ok(text.includes('还没有资产'), '空态标题')
  assert.ok(!text.includes('会自动镜像进库'), '行为描述不回潮')
})
