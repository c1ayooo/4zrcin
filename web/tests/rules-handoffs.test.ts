// The rules page shows the node's unfinished handoffs and only the fallback
// kinds the node actually reported. Rendered against a synthetic state file
// (the 20a engine side is parallel), so a regression in pass-through or
// display fails without a live node.
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { installFormElementShim } from './helpers/dom.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let Rules: React.ComponentType
let ConfirmProvider: React.ComponentType<any>
let renderer: ReactTestRenderer | undefined

const RULE = {
  kind: 'pocs',
  origin: 'builtin',
  name: 'activemq-default-password',
  id: 'activemq-login',
  path: 'activemq-default-password.yaml',
  severity: 'high',
  tags: ['activemq-manager'],
}
const KIND = { id: 'pocs', label: 'POC', extensions: ['.yaml', '.yml'], format: 'nuclei 模板，单文档或列表；身份是 id', layout: 'pocs/<文件名>.yaml', identity: 'id', builtin_content: true, category: false }

let handoffs: Record<string, { error?: string; at?: string }> | undefined
let fallbackKinds: string[] = []

const globals = globalThis as Record<string, any>
const saved: Record<string, any> = {}
const noop = () => {}

before(async () => {
  installFormElementShim()
  for (const key of ['window', 'document', 'fetch', 'HTMLFormElement']) saved[key] = globals[key]
  globals.window = {
    location: { pathname: '/g/rules', search: '', hash: '', origin: 'http://localhost' },
    sessionStorage: { getItem: () => null, setItem: noop },
    addEventListener: noop,
    removeEventListener: noop,
    dispatchEvent: noop,
    setInterval: () => 0,
    clearInterval: noop,
    setTimeout: (fn: () => void, ms?: number) => setTimeout(fn, ms),
    clearTimeout: (id: any) => clearTimeout(id),
    requestAnimationFrame: (fn: () => void) => { fn(); return 0 },
    cancelAnimationFrame: noop,
  }
  globals.document = {
    visibilityState: 'visible',
    addEventListener: noop,
    removeEventListener: noop,
  }
  globals.fetch = async (url: string) => {
    const path = String(url)
    let body: unknown = {}
    if (path.startsWith('/api/rules/kinds')) body = { kinds: [KIND] }
    else if (path.startsWith('/api/rules/content')) body = { content: '' }
    else if (path.startsWith('/api/rules/status')) {
      body = { reported: true, state: { brick: 3, available: true, handoffs }, nodes: [] }
    } else if (path.startsWith('/api/rules')) {
      body = { rules: [RULE], matched: 1, builtin: { pocs: 1 }, fallback_kinds: fallbackKinds }
    }
    return new Response(JSON.stringify(body), {
      status: 200,
      headers: { 'content-type': 'application/json' },
    })
  }

  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  Rules = (await server.ssrLoadModule('/src/views/Rules.tsx')).Rules
  ConfirmProvider = (await server.ssrLoadModule('/packages/ui/src/index.ts')).ConfirmProvider
})

afterEach(async () => {
  await act(async () => {
    renderer?.unmount()
    renderer = undefined
  })
})

after(async () => {
  await server?.close()
  for (const [key, value] of Object.entries(saved)) globals[key] = value
})

async function mount(): Promise<void> {
  await act(async () => {
    renderer = create(React.createElement(ConfirmProvider, null, React.createElement(Rules)))
  })
  await act(async () => { await Promise.resolve(); await Promise.resolve() })
}

function markup(): string {
  return JSON.stringify(renderer!.toJSON())
}

test('unfinished handoffs are named with engine, reason and time', async () => {
  handoffs = {
    gogo_fingers: { error: 'gogo: fingers rejected', at: '2026-12-01T01:02:03Z' },
    zombie: { error: 'zombie: dictionaries failed' },
  }
  fallbackKinds = []
  await mount()
  const page = markup()
  assert.match(page, /交接未完成/)
  assert.match(page, /gogo 指纹/)
  assert.match(page, /gogo: fingers rejected/)
  assert.match(page, /2026-12-01T01:02:03Z/)
  assert.match(page, /zombie/)
  assert.match(page, /zombie: dictionaries failed/)
  // An engine with no entry is not invented.
  assert.ok(!page.includes('gogo POC'), 'an absent engine must not render')
})

test('a node that clears its handoffs shows no warning', async () => {
  handoffs = {}
  fallbackKinds = []
  await mount()
  assert.ok(!markup().includes('交接未完成'))
})

test('a cleared engine key disappears while the others stay', async () => {
  fallbackKinds = []
  handoffs = {
    gogo_fingers: { error: 'gogo: fingers rejected' },
    zombie: { error: 'zombie: dicts failed' },
  }
  await mount()
  assert.match(markup(), /gogo 指纹/)
  assert.match(markup(), /zombie/)

  await act(async () => { renderer?.unmount() })
  // The real writeback drops the engine's key; it is not an empty object.
  handoffs = { zombie: { error: 'zombie: dicts failed' } }
  await mount()
  const page = markup()
  assert.ok(!page.includes('gogo 指纹'), 'a cleared engine must disappear')
  assert.match(page, /zombie/)

  await act(async () => { renderer?.unmount() })
  // A state file with no handoffs key at all is the cleared report.
  handoffs = undefined
  await mount()
  assert.ok(!markup().includes('交接未完成'))
})

test('the fallback badge follows the node list, not the kind', async () => {
  handoffs = undefined
  fallbackKinds = ['fingers']
  await mount()
  assert.ok(!markup().includes('库内嵌兜底'), 'a kind the node no longer falls back on must not show the badge')

  await act(async () => { renderer?.unmount() })
  fallbackKinds = ['pocs']
  await mount()
  assert.match(markup(), /库内嵌兜底/)
})
