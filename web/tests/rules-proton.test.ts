// The proton kind is routed by its subdirectory: the registry carries the
// three routes, the editor asks the operator to pick one, and the write sends
// it as the category. The page keeps no second list.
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
let SelectContent: React.ComponentType<any>
let renderer: ReactTestRenderer | undefined

const PROTON = {
  id: 'proton', label: 'proton 模板', extensions: ['.yaml', '.yml'],
  format: 'YAML 模板，单文档或列表；身份是 id',
  layout: 'proton/<keys|spray|spray-proton>/<文件名>.yaml；子目录决定写哪个资源键',
  identity: 'id', builtin_content: false, category: false,
  routes: ['keys', 'spray', 'spray-proton'],
  example: 'id: my-proton-template\ninfo:\n  name: My Proton Template\n',
}

let kinds: unknown[] = [PROTON]
const listURLs: string[] = []
const saves: string[] = []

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
    if (path.startsWith('/api/rules/kinds')) body = { kinds }
    else if (path.startsWith('/api/rules/status')) body = { reported: false }
    else if (path.startsWith('/api/rules/content')) body = { content: '' }
    else if (path.startsWith('/api/rules/file')) {
      saves.push(String(init?.body ?? ''))
      body = { rules: [] }
    } else if (path.startsWith('/api/rules')) {
      listURLs.push(path)
      body = { rules: [], matched: 0, builtin: {}, fallback_kinds: [] }
    }
    return new Response(JSON.stringify(body), {
      status: 200,
      headers: { 'content-type': 'application/json' },
    })
  }

  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  Rules = (await server.ssrLoadModule('/src/views/Rules.tsx')).Rules
  const ui = await server.ssrLoadModule('/packages/ui/src/index.ts')
  ConfirmProvider = ui.ConfirmProvider
  SelectContent = ui.SelectContent
})

afterEach(async () => {
  await act(async () => {
    renderer?.unmount()
    renderer = undefined
  })
  listURLs.length = 0
  saves.length = 0
  kinds = [PROTON]
})

after(async () => {
  await server?.close()
  for (const [key, value] of Object.entries(saved)) globals[key] = value
})

async function mount(): Promise<void> {
  await act(async () => {
    renderer = create(React.createElement(ConfirmProvider, null, React.createElement(Rules)))
  })
  for (let i = 0; i < 8; i++) {
    await act(async () => { await Promise.resolve() })
  }
}

function button(id: string): any {
  return renderer!.root.findAll(
    (node: any) => node.type === 'button' && node.props['data-testid'] === id,
  )[0]
}

test('the proton editor asks for a route and sends it as the category', async () => {
  await mount()
  assert.ok(listURLs.some(url => url.includes('kind=proton')), `the registry decides the kind: ${listURLs}`)
  await act(async () => { button('rule-new').props.onClick() })

  const routeContent = renderer!.root.findAllByType(SelectContent).find((content: any) => {
    const items = React.Children.toArray(content.props.children) as React.ReactElement[]
    return items.some(item => item.props.value === 'keys')
  })
  assert.ok(routeContent, 'the editor renders the route picker from the registry')
  const routes = (React.Children.toArray(routeContent!.props.children) as React.ReactElement[]).map(item => item.props.value)
  assert.deepEqual(routes, ['keys', 'spray', 'spray-proton'])

  const routeSelect = renderer!.root.findAll(
    (node: any) => node.props?.value === 'keys' && typeof node.props?.onValueChange === 'function',
  )[0]
  assert.ok(routeSelect, 'the default route is the first one')
  await act(async () => { routeSelect.props.onValueChange('spray') })
  await act(async () => { button('rule-save').props.onClick() })
  for (let i = 0; i < 4; i++) {
    await act(async () => { await Promise.resolve() })
  }
  assert.equal(saves.length, 1, 'saving is one write')
  const body = JSON.parse(saves[0])
  assert.equal(body.kind, 'proton')
  assert.equal(body.category, 'spray')
  assert.match(body.content, /my-proton-template/)
})
