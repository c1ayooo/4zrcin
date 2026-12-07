// 设置页读取失败的唯一出口。
//
// 曾经 GatewayPanel / ExtensionsPanel / TrafficRetentionPanel / OptionalToolsPanel /
// ObservabilityPanel / ReconCard 各自渲染一份「读取设置失败：…」，且网关、扩展工具
// 用 destructive、其余用 warning——同一个 settings.error 是页面级状态，「模型」
// 页签里两块面板同屏时会一红一黄各出一份。现在它只在 SettingsPage 顶部报一次、
// 一律 destructive；面板自己的保存错误（apply / error / notice）语义不同，仍留在
// 各自面板，不受本契约约束——那是边界：本测试只锁「同一个 settings.error 不重复」。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { installFormElementShim } from './helpers/dom.ts'

interface Node {
  type: string | ((props: unknown) => unknown)
  props: Record<string, unknown>
  children: (Node | string)[] | null
}

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let SettingsPage: any, ConfirmProvider: any, api: any
const storage = new Map<string, string>()
const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const originalDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')

before(async () => {
  // The settings page contains a Switch; Radix reads `HTMLFormElement` directly,
  // and react-test-renderer has no DOM to provide it (same shim fa1 uses).
  installFormElementShim()
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  SettingsPage = (await server.ssrLoadModule('/src/views/Settings.tsx')).SettingsPage
  ConfirmProvider = (await server.ssrLoadModule('@cyber/ui')).ConfirmProvider
  ;({ api } = await server.ssrLoadModule('/src/lib/api.ts'))
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      location: { pathname: '/g/', search: '', hash: '' },
      sessionStorage: { getItem: (key: string) => storage.get(key) ?? null, setItem: (key: string, value: string) => storage.set(key, value) },
      addEventListener() {},
      removeEventListener() {},
      setInterval,
      clearInterval,
      setTimeout,
      clearTimeout,
      requestAnimationFrame: (cb: (now: number) => void) => setTimeout(() => cb(performance.now()), 0) as unknown as number,
      cancelAnimationFrame: (id: number) => clearTimeout(id),
    },
  })
  Object.defineProperty(globalThis, 'document', { configurable: true, value: { visibilityState: 'visible', addEventListener() {}, removeEventListener() {} } })
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
  storage.clear()
})

after(async () => {
  if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  if (originalDocument) Object.defineProperty(globalThis, 'document', originalDocument)
  else Reflect.deleteProperty(globalThis, 'document')
  await server?.close()
})

function walk(node: Node | string, visit: (node: Node) => void) {
  if (typeof node === 'string') return
  visit(node)
  for (const child of node.children ?? []) walk(child, visit)
}

function renderedText(node: Node): string {
  if (typeof node === 'string') return node
  return ((node.children ?? []) as (Node | string)[]).map((child) => (typeof child === 'string' ? child : renderedText(child))).join('')
}

test('a failed settings read reports exactly once, at page level, in destructive', async () => {
  // The read itself fails; every other endpoint answers so the panels still
  // mount and would each have printed their own copy of the same error before.
  api.settings = async () => { throw new Error('hub 500') }
  api.llmRoute = async () => ({ connections: [], keys: [], run: {}, managed: false, current: { configured: false } })
  api.projectIndex = async () => ({ projects: [] })
  api.runtimeSettings = async () => ({ auxiliary_concurrency: 1, max_auxiliary_concurrency: 8 })
  api.egress = async () => ({ mode: 'direct', configured: false, capture: true })

  await act(async () => {
    renderer = create(React.createElement(ConfirmProvider, null, React.createElement(SettingsPage)))
  })
  const root = renderer!.toJSON() as unknown as Node

  // Count text leaves, not ancestors: every node on the path to the message
  // contains its text, so a subtree text match would over-count.
  let sentences = 0
  const destructive: Node[] = []
  walk(root, (node) => {
    for (const child of node.children ?? []) {
      if (typeof child === 'string' && child.includes('读取设置失败')) sentences++
    }
    const className = node.props.className
    if (typeof className === 'string' && className.includes('border-destructive/30') && renderedText(node).includes('读取设置失败')) {
      destructive.push(node)
    }
  })
  assert.equal(sentences, 1, `the same settings.error must render once, got ${sentences}`)
  assert.equal(destructive.length, 1, 'the single copy must be the destructive Callout (never warning)')

  // 源码边界：文案只允许出现在页面级那一处；面板里再写第二份渲染就会破坏本契约。
  const source = await readFile(fileURLToPath(new URL('../src/views/Settings.tsx', import.meta.url)), 'utf8')
  assert.equal(source.split('读取设置失败').length - 1, 1, 'the sentence lives only at the page-level render')
})
