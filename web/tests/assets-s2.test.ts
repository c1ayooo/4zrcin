// assets-S2 修复的渲染契约（评审清单 S7/S8/S10/S11/S12）：
// - 成员截断的提示出现（truncated 字段驱动，不数行数）。
// - 候选列表加载失败有错误出口（与成员同一出口、同一重试）。
// - 空态描述不再预言（「会自动镜像进库」不回潮）、候选空态是事实陈述。
// - 资产页头 failed>0 与「未镜像」并列提示（项目自己的库，docs/assets.md）；
//   来源行的证据按列表渲染。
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

const memberGroup = (evidence: string[] = []) => ({
  asset: {
    id: 1, type: 'root_domain', key: 'root:example.com', label: 'example.com',
    parent_id: 0, first_seen: '2026-12-09T00:00:00Z', last_seen: '2026-12-09T00:00:00Z',
    coverage: 'tested',
  },
  children: [{
    id: 2, type: 'service', key: 'tcp:10.0.0.5:22', label: '10.0.0.5:22',
    parent_id: 1, first_seen: '2026-12-09T00:00:00Z', last_seen: '2026-12-09T00:00:00Z',
    coverage: 'tested',
  }],
})

test('成员截断时界面给出「用查询语言」提示', async () => {
  api.assetMembers = async () => ({
    groups: [memberGroup()], coverage: { tested: 1, untested: 0, outside: 0 }, truncated: true,
  })
  api.assetCandidates = async () => []
  await act(async () => { renderer = create(React.createElement(Assets)) })
  const text = JSON.stringify(renderer!.toJSON())
  assert.ok(text.includes('成员超过 500 条'), '截断提示上屏')
})

test('候选列表加载失败有错误出口与重试', async () => {
  api.assetMembers = async () => ({
    groups: [memberGroup()], coverage: { tested: 1, untested: 0, outside: 0 }, truncated: false,
  })
  api.assetCandidates = async () => { throw new Error('候选加载失败') }
  await act(async () => { renderer = create(React.createElement(Assets)) })
  const text = JSON.stringify(renderer!.toJSON())
  assert.ok(text.includes('候选加载失败'), '候选错误上屏')
  assert.ok(text.includes('重试'), '错误带重试')
})

test('空态文案只答为什么是空的：预言式描述不回潮，候选空态是事实陈述', async () => {
  api.assetMembers = async () => ({ groups: [], coverage: { tested: 0, untested: 0, outside: 0 }, truncated: false })
  api.assetCandidates = async () => []
  await act(async () => { renderer = create(React.createElement(Assets)) })
  const text = JSON.stringify(renderer!.toJSON())
  assert.ok(!text.includes('会自动镜像进库'), '预言式描述不回潮')
  // 候选空态在「候选」Chip 下：切过去再看。
  const chip = renderer!.root.findAllByType('button').find((node) => renderedText(node) === '候选')
  assert.ok(chip, '候选 Chip 存在')
  await act(async () => { chip!.props.onClick() })
  await act(async () => {})
  const candidateText = JSON.stringify(renderer!.toJSON())
  assert.ok(candidateText.includes('还没有产生候选的来源'), '候选空态是事实陈述')
})

test('资产页头 failed>0 与「未镜像」并列提示；详情抽屉里的证据按列表渲染', async () => {
  api.assetMembers = async () => ({
    groups: [memberGroup()], coverage: { tested: 1, untested: 0, outside: 0 }, truncated: false,
    meta: { mirrored: 5, skipped: 2, failed: 3 },
  })
  api.assetCandidates = async () => ({ candidates: [] })
  api.assetDetail = async (_id: number) => ({
    id: _id,
    sources: [{
      project_id: 'p1', fact_id: 'f1', assert_ver: 2,
      evidence: ['.evidence/objects/aaa', '.evidence/objects/bbb'],
      status: 'active', observed_at: '2026-12-09T00:00:00Z',
    }],
  })
  await act(async () => { renderer = create(React.createElement(Assets)) })
  let text = JSON.stringify(renderer!.toJSON())
  assert.ok(text.includes('未镜像 2'), '未镜像提示')
  assert.ok(text.includes('镜像失败 3'), 'failed 提示与未镜像并列')

  // 打开详情抽屉：来源行的证据按列表渲染（多条给计数，title 带全部引用）。
  const row = renderer!.root.findAllByType('button').find((node) => renderedText(node).includes('example.com'))
  assert.ok(row, '根资产行可点开')
  await act(async () => { row!.props.onClick() })
  await act(async () => {})
  text = JSON.stringify(renderer!.toJSON())
  assert.ok(text.includes('2 条证据'), '多条证据给计数')
  const badge = renderer!.root.findAllByType('span').find((node) => node.props.title === '.evidence/objects/aaa；.evidence/objects/bbb')
  assert.ok(badge, '悬停带全部证据引用')
})

test('查询语言搜索切换列表：结果行带类型与单位徽标', async () => {
  api.assetMembers = async () => ({
    groups: [memberGroup()], coverage: { tested: 1, untested: 0, outside: 0 }, truncated: false,
    meta: { mirrored: 1, skipped: 0, failed: 0 },
  })
  api.assetCandidates = async () => ({ candidates: [] })
  api.assetSearch = async (_expr: string) => ({
    items: [{
      id: 5, type: 'service', key: 'tcp:10.0.0.5:22', label: '10.0.0.5:22', parent_id: 1,
      first_seen: '2026-12-09T00:00:00Z', last_seen: '2026-12-09T00:00:00Z', unit: '星澜科技',
    }],
    next_cursor: '',
    meta: { mirrored: 1, skipped: 0, failed: 0 },
  })
  await act(async () => { renderer = create(React.createElement(Assets)) })
  const input = renderer!.root.findAllByType('input').find((node) => node.props.value !== undefined && String(node.props.placeholder || '').includes('type'))
  assert.ok(input, '查询语言搜索框存在')
  await act(async () => { input!.props.onChange({ target: { value: 'type=="service"' } }) })
  await act(async () => {})
  const text = JSON.stringify(renderer!.toJSON())
  assert.ok(text.includes('10.0.0.5:22'), '查询结果行上屏')
  assert.ok(text.includes('服务'), '类型徽标上屏')
  assert.ok(text.includes('星澜科技'), '单位徽标上屏')
})
