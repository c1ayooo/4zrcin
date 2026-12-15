// 工单 10：决策行带 context_line（token 交接线）时，在「上下文 N%」旁边写
// 「交接线 N」，让「20% 就是交接轮」读得懂；没有 context_line（窗口起作用）时
// 不出现这一段。渲染真实视图才能观察到这一行的取舍。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let Decisions: any, api: any
const timers = new Map<number, () => void>()
const storage = new Map<string, string>()
let timerID = 0
const oldWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const oldDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')
const oldFormElement = Object.getOwnPropertyDescriptor(globalThis, 'HTMLFormElement')

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  Decisions = (await server.ssrLoadModule('/src/views/Decisions.tsx')).Decisions
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      location: { pathname: '/p/alpha/', search: '', hash: '', origin: 'http://console.test', assign() {} },
      history: { replaceState() {}, pushState() {} },
      sessionStorage: {
        getItem: (key: string) => storage.get(key) ?? null,
        setItem: (key: string, value: string) => void storage.set(key, value),
      },
      setInterval: (fn: () => void) => { timers.set(++timerID, fn); return timerID },
      clearInterval: (id: number) => void timers.delete(id),
      setTimeout, clearTimeout,
      matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
      addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    },
  })
  Object.defineProperty(globalThis, 'document', {
    configurable: true,
    value: {
      title: '',
      visibilityState: 'visible',
      addEventListener() {}, removeEventListener() {},
    },
  })
  Object.defineProperty(globalThis, 'HTMLFormElement', { configurable: true, value: class {} })
})

afterEach(async () => {
  await act(async () => {
    renderer?.unmount()
    renderer = undefined
  })
  timers.clear()
  storage.clear()
})

after(async () => {
  if (oldWindow) Object.defineProperty(globalThis, 'window', oldWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  if (oldDocument) Object.defineProperty(globalThis, 'document', oldDocument)
  else Reflect.deleteProperty(globalThis, 'document')
  if (oldFormElement) Object.defineProperty(globalThis, 'HTMLFormElement', oldFormElement)
  else Reflect.deleteProperty(globalThis, 'HTMLFormElement')
  await server.close()
})

async function settle() {
  for (let i = 0; i < 3; i++) {
    await act(async () => { await Promise.resolve() })
  }
  await act(async () => { for (const tick of timers.values()) tick() })
  for (let i = 0; i < 3; i++) {
    await act(async () => { await Promise.resolve() })
  }
}

async function mount(element: React.ReactElement) {
  await act(async () => { renderer = create(element) })
  await settle()
}

function textContent(node: any): string {
  if (node == null) return ''
  if (typeof node === 'string') return node
  if (Array.isArray(node)) return node.map(textContent).join('')
  if (typeof node === 'object') return textContent(node.children)
  return ''
}

function pageText(): string {
  return textContent(renderer!.toJSON())
}

const decider = {
  enabled: true,
  model: 'fixture-model',
  rounds: 3,
  tokens_total: 1000,
  stalled: 0,
}

test('预算起作用的决策行在上下文旁写出交接线', async () => {
  api.decisions = async () => [
    {
      at: '2026-12-14T08:00:00Z', round: 12, wake: 'manual', board_digest: 'd',
      ms: 10, tokens: 5, new_facts: 0,
      context_percent: 20, context_line: 200000, handoff: true,
    },
  ]
  await mount(React.createElement(Decisions, { board: { decider } }))
  const text = pageText()
  assert.ok(text.includes('上下文 20%'), `真实占比没有照旧渲染：\n${text}`)
  // fmtInt 是现有数字格式（千分位），交接线沿用同一份格式。
  assert.ok(text.includes('交接线 200,000'), `交接线没有随决策行渲染：\n${text}`)
})

test('窗口起作用的决策行不出现交接线段', async () => {
  api.decisions = async () => [
    {
      at: '2026-12-14T08:00:00Z', round: 13, wake: 'manual', board_digest: 'd',
      ms: 10, tokens: 5, new_facts: 0,
      context_percent: 86, handoff: true,
    },
  ]
  await mount(React.createElement(Decisions, { board: { decider } }))
  const text = pageText()
  assert.ok(text.includes('上下文 86%'), `真实占比没有照旧渲染：\n${text}`)
  assert.ok(!text.includes('交接线'), `窗口起作用时不该出现交接线：\n${text}`)
})
