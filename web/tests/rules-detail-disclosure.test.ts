// The rule detail is a disclosure, not a permanent second pane: first paint
// shows the selected rule's name and one labelled switch, and the metadata +
// YAML body only render after the operator opens it (or picks a row). Rendered
// against a stubbed API so a regression that prints the detail by default fails.
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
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
const CONTENT = 'id: activemq-login\ninfo:\n  name: activemq-default-password\n'
const KIND = { id: 'pocs', label: 'POC', extensions: ['.yaml', '.yml'], format: 'nuclei 模板，单文档或列表；身份是 id', layout: 'pocs/<文件名>.yaml', identity: 'id', builtin_content: true, category: false }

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
    else if (path.startsWith('/api/rules/content')) body = { content: CONTENT }
    else if (path.startsWith('/api/rules/status')) body = { reported: false }
    else if (path.startsWith('/api/rules')) body = { rules: [RULE], matched: 1, builtin: { pocs: 1 } }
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
  // Flush the rules, status and content reads started by the mount effects.
  await act(async () => { await Promise.resolve(); await Promise.resolve() })
}

function button(id: string): any {
  return renderer!.root.findAll(
    (node: any) => node.type === 'button' && node.props['data-testid'] === id,
  )[0]
}

function markup(): string {
  return JSON.stringify(renderer!.toJSON())
}

test('first paint hides the detail body and shows a labelled, closed switch', async () => {
  await mount()
  const toggle = button('rule-detail-toggle')
  assert.ok(toggle, 'the disclosure needs a visible trigger')
  assert.equal(toggle.props['aria-expanded'], false)
  assert.equal(toggle.props['aria-controls'], undefined, 'nothing to point at while closed')
  assert.match(markup(), /展开详情/)
  assert.ok(!markup().includes('id: activemq-login'), 'the rule YAML must not render by default')
  assert.ok(!markup().includes('未绑定指纹'), 'detail metadata must not render by default')
  assert.equal(renderer!.root.findAll((n: any) => n.type === 'pre').length, 0)
})

test('the switch opens the detail body and collapses it again', async () => {
  await mount()
  await act(async () => { button('rule-detail-toggle').props.onClick() })
  const open = button('rule-detail-toggle')
  assert.equal(open.props['aria-expanded'], true)
  assert.equal(open.props['aria-controls'], 'rule-detail-content')
  assert.match(markup(), /收起详情/)
  assert.match(markup(), /id: activemq-login/)
  assert.match(markup(), /未绑定指纹/)
  assert.equal(renderer!.root.findAll((n: any) => n.type === 'pre').length, 1)

  await act(async () => { button('rule-detail-toggle').props.onClick() })
  assert.equal(button('rule-detail-toggle').props['aria-expanded'], false)
  assert.ok(!markup().includes('id: activemq-login'))
})

test('picking a row opens the details it selected', async () => {
  await mount()
  const row = button('rule-row')
  assert.ok(row, 'the library row is the other trigger')
  await act(async () => { row.props.onClick() })
  assert.equal(button('rule-detail-toggle').props['aria-expanded'], true)
  assert.match(markup(), /id: activemq-login/)
})

test('the right rail stays full width when stacked, then pins itself at lg', async () => {
  const src = await readFile(fileURLToPath(new URL('../src/views/Rules.tsx', import.meta.url)), 'utf8')
  // The split moved xl → lg (2026-11-29 review): with a 100-row list the
  // detail rail sat below the whole list until 1280px, so "select a row →
  // read it" crossed thousands of pixels on every laptop-width viewport.
  assert.match(src, /grid-cols-1 gap-4 lg:grid-cols-3/, 'narrow screens keep the single-column stack')
  assert.match(src, /justify-end/, 'form actions align with the right edge')
  // Read the rail's own class string, not the surrounding prose: a sticky
  // keyword in a comment proves nothing. The page body owns the scroll, so
  // without sticky the rail scrolls away with the 473-row list; sticky
  // without self-start is inert because the grid stretches a default-aligned
  // item to the list's height, leaving it no room to stick. The cap +
  // overflow keep an expanded rule body from pushing the import form below
  // the viewport. Every one of them is lg-only — below lg it is a stacked
  // row that scrolls with the page.
  const rail = /<div className="([^"]*lg:sticky[^"]*)"/.exec(src)?.[1] ?? ''
  assert.ok(rail, 'the rail element carries the sticky classes')
  assert.match(rail, /w-full space-y-3/, 'full width below lg')
  assert.match(rail, /lg:ml-auto lg:max-w-\[28rem\]/, 'right-aligned at lg')
  assert.match(rail, /lg:sticky lg:top-0/, 'pinned to the scroll container content box: the resting position is the rail initial line')
  assert.match(rail, /lg:self-start/, 'a stretched grid item cannot stick')
  assert.match(rail, /lg:max-h-\[calc\(100dvh-7rem\)\] lg:overflow-y-auto/, 'a long body scrolls inside the rail')
  assert.ok(!/(?:^|\s)sticky\b/.test(rail), 'no unprefixed sticky: narrow screens keep the stacked scroll')
})
