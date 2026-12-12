// The rule page's kind list comes from the shell's registry, and the three
// sources are told apart on screen: an executioner's generated entry, a
// built-in from the library's embedded fallback, and a kind whose manifest the
// node never wrote ("not reported", never zero). Rendered against a stubbed
// API with a synthetic listing shaped like the D5 supplement's state file.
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

const KIND = {
  id: 'dicts', label: '字典', extensions: ['.txt'],
  format: '每行一个词', layout: 'dicts/<文件名>.txt；executor生成的放 dicts/gen/',
  identity: 'file', builtin_content: false, category: false,
}

const GENERATED = {
  kind: 'dicts', origin: 'generated', name: 'custom', path: 'dicts/gen/custom.txt',
  source: 'generated', state: 'applied', lines: 2, revision: 'rev-1', size: 10,
  generated_by: { project: 'p1', intent: 'in_1', run: 'r_1', node: 'local', at: '2026-12-01T00:00:00Z' },
}

let listing: unknown = {
  rules: [GENERATED], matched: 1, fallback_kinds: ['dicts'], builtin: { dicts: 2 },
}
const listURLs: string[] = []
const promotions: string[] = []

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
  globals.fetch = async (url: string, init?: any) => {
    const path = String(url)
    let body: unknown = {}
    if (path.startsWith('/api/rules/kinds')) {
      body = { kinds: [KIND] }
    } else if (path.startsWith('/api/rules/promote')) {
      promotions.push(String(init?.body ?? ''))
      body = { from: 'dicts/gen/custom.txt', to: 'dicts/custom.txt' }
    } else if (path.startsWith('/api/rules/content')) {
      body = { content: 'alpha\nbeta\n' }
    } else if (path.startsWith('/api/rules/status')) {
      body = { reported: true, state: { available: true, updated_at: '2026-12-01T00:00:01Z' } }
    } else if (path.startsWith('/api/rules')) {
      listURLs.push(path)
      body = listing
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
  listURLs.length = 0
  promotions.length = 0
  listing = { rules: [GENERATED], matched: 1, fallback_kinds: ['dicts'], builtin: { dicts: 2 } }
})

after(async () => {
  await server?.close()
  for (const [key, value] of Object.entries(saved)) globals[key] = value
})

async function mount(): Promise<void> {
  await act(async () => {
    renderer = create(React.createElement(ConfirmProvider, null, React.createElement(Rules)))
  })
  // Flush the kinds read, the kind switch it triggers, and the list/content.
  for (let i = 0; i < 8; i++) {
    await act(async () => { await Promise.resolve() })
  }
}

function markup(): string {
  return JSON.stringify(renderer!.toJSON())
}

function button(id: string): any {
  return renderer!.root.findAll(
    (node: any) => node.type === 'button' && node.props['data-testid'] === id,
  )[0]
}

test('the page asks for the kind the registry names and shows generated, fallback and built-in counts', async () => {
  await mount()
  assert.ok(listURLs.some(url => url.includes('kind=dicts')), `list URL should use the registry kind: ${listURLs}`)
  const text = markup()
  assert.match(text, /字典/, 'the kind label comes from the registry')
  assert.match(text, /executor生成/, 'the generated row is labelled by its source')
  assert.match(text, /已生效/, 'the node remains the judge of whether it runs')
  assert.match(text, /内置 2 条/, 'the reported built-in count is shown')
  assert.match(text, /库内嵌兜底/, 'the fallback kind is marked')
  assert.match(text, /dicts\/gen\/custom\.txt/, 'the path is shown as it is')
})

test('an unreported built-in manifest says so instead of zero', async () => {
  listing = { rules: [GENERATED], matched: 1, fallback_kinds: [], builtin: {} }
  await mount()
  const text = markup()
  assert.match(text, /内置未上报/)
  assert.ok(!text.includes('内置 0 条'), 'a missing manifest must not be rendered as a reported zero')
})

test('the detail names the generated source block and offers the explicit promotion', async () => {
  await mount()
  await act(async () => { button('rule-detail-toggle').props.onClick() })
  const text = markup()
  assert.match(text, /来源：p1 · in_1 · r_1 · local · 2026-12-01T00:00:00Z/)
  assert.match(text, /转正/)
  const promote = button('promote-rule')
  assert.ok(promote, 'the promotion action is a button')
  await act(async () => { promote.props.onClick() })
  for (let i = 0; i < 4; i++) {
    await act(async () => { await Promise.resolve() })
  }
  assert.equal(promotions.length, 1, 'promoting is one explicit request')
  assert.match(promotions[0], /dicts\/gen\/custom\.txt/)
  assert.match(promotions[0], /rev-1/)
})
