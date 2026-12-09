// 漏洞库 orphaned 条目的徽章文案：内部状态名不进界面文案（UI DESIGN.md §8.2）。
// 失败原因：列表与详情曾把内部状态名 `orphaned` 原样当徽章文字渲染，操作员
// 看不懂；语义应为「来源项目已删除」（docs/01-architecture.md §14：删除项目
// 不删条目，只标为 orphaned，条目留在全局库、只能从实例页看到）。
// 边界：徽章文字与 title 在列表、详情两处必须一致；整个渲染树（含详情面板）
// 不得再出现 `orphaned` 字样。渲染详情用 Sheet 的内联替身（测试渲染器没有
// DOM 可挂 Radix portal）。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { confirmYesPlugin } from './helpers/confirm-yes.ts'
import { installFormElementShim } from './helpers/dom.ts'

const ORPHAN_TITLE = '来源项目已删除：条目保留在全局漏洞库，只能从实例页查看'
const ORPHAN_TEXT = '项目已删'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let Vulns: React.ComponentType<any>
let api: any
const storage = new Map<string, string>()

function renderedText(node: any): string {
  if (typeof node === 'string') return node
  return ((node?.children ?? []) as any[]).map(renderedText).join('')
}

before(async () => {
  // 项目筛选是 Radix Select：它读 `HTMLFormElement` 全局，测试渲染器没有 DOM。
  installFormElementShim()
  server = await createTestServer({
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [// VulnSheet 的「按证据补写」走 useConfirm：Radix Dialog 在测试 DOM shim
      // 下开不了 portal，确认框 stub 成 resolve(true)（helpers/confirm-yes.ts）。
      {
        ...confirmYesPlugin,
      },,
      {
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
  Vulns = (await server.ssrLoadModule('/src/views/Vulns.tsx')).Vulns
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

/** The orphaned badge by its title (the title is the contract under test too). */
function orphanBadges() {
  return renderer!.root.findAllByType('span').filter((node) => node.props.title === ORPHAN_TITLE)
}

test('orphaned entries read 项目已删 in list and detail, and the internal state name never surfaces', async () => {
  const entries = [
    {
      id: 'v_live', project_id: 'p_alpha', project: 'alpha', source_id: 'f_live',
      title: '示例：仍在项目里', created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
    },
    {
      id: 'v_orphan', project_id: 'p_gone', project: 'gone', source_id: 'f_gone',
      title: '示例：来源项目已删除', created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z',
      orphaned: true,
    },
  ]
  api.vulns = async () => ({ vulns: entries, total: entries.length, matched: entries.length })
  await act(async () => { renderer = create(React.createElement(Vulns)) })

  // 列表：只有 orphaned 那一行有这块徽章，文案与 title 对齐。
  assert.equal(orphanBadges().length, 1, 'only the orphaned row carries the badge')
  assert.equal(renderedText(orphanBadges()[0]), ORPHAN_TEXT)
  const page = JSON.stringify(renderer!.toJSON())
  assert.ok(!page.includes('orphaned'), 'the internal state name must not reach the list')

  // 打开该条详情：同一文案、同一 title，渲染树里仍然没有 orphaned。
  // 行内的标题按钮会先 stopPropagation 再开详情，给一个事件替身。
  const row = renderer!.root.findAllByType('button')
    .find((node) => node.children.includes('示例：来源项目已删除'))!
  await act(async () => { row.props.onClick({ stopPropagation() {} }) })
  assert.equal(orphanBadges().length, 2, 'list and detail show the badge side by side')
  for (const badge of orphanBadges()) assert.equal(renderedText(badge), ORPHAN_TEXT)
  assert.ok(!JSON.stringify(renderer!.toJSON()).includes('orphaned'),
    'the internal state name must not reach the detail sheet')
})
