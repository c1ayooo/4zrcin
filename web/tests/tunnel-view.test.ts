// 隧道 tab：没有中继记录时如实说"还没有"；有记录时画出控制面→引擎→中继→
// 发布端口→节点 的代理关系，中继凭据只以打码形态出现，引擎未运行给出恢复指引。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { installFormElementShim } from './helpers/dom.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let TunnelView: React.ComponentType
let renderer: ReactTestRenderer | undefined

const globals = globalThis as Record<string, any>
const saved: Record<string, any> = {}
const noop = () => {}

function json(data: unknown, status = 200): Response {
  return new Response(JSON.stringify(data), {
    status,
    headers: { 'content-type': 'application/json' },
  })
}

let relay: any = {
  addr: '203.0.113.5:18443',
  auth: 'pier:***',
  hub_port: 28095,
  console_port: 28096,
  publish_addr: '127.0.0.1',
  join_host: '127.0.0.1',
}
let published: any = {
  alive: true,
  forwards: [
    { publish_port: 28095, local: '127.0.0.1:18767', bind: '127.0.0.1', host: '127.0.0.1:28095', reachable: null },
    { publish_port: 28096, local: '127.0.0.1:28091', bind: '127.0.0.1', host: '127.0.0.1:28096', reachable: null },
  ],
}
let pierNodes: any = {
  nodes: [
    { id: 'n1', name: 's9-node', scan_node: 'scan_n1', host: '203.0.113.5', online: true, scan_running: true, rules_revision: 'abcdef1234567890', workspace: '/data/cases', last_seen: '2026-12-15T10:00:00Z' },
    { id: 'n2', name: 'lab', scan_node: 'scan_n2', online: false, scan_running: false },
  ],
}

before(async () => {
  installFormElementShim()
  for (const key of ['window', 'document', 'fetch', 'HTMLFormElement']) saved[key] = globals[key]
  globals.window = {
    location: { pathname: '/p/p1', search: '?view=exec&tab=tunnel', hash: '', origin: 'http://localhost' },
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
  globals.document = { visibilityState: 'visible', addEventListener: noop, removeEventListener: noop }
  globals.fetch = async (url: string) => {
    const path = String(url)
    if (path.startsWith('/api/pier/tunnel')) return json({ relay, published })
    if (path.startsWith('/api/pier/nodes')) return json(pierNodes)
    return json({})
  }

  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  TunnelView = (await server.ssrLoadModule('/src/views/Tunnel.tsx')).TunnelView
})

afterEach(async () => {
  await act(async () => {
    renderer?.unmount()
    renderer = undefined
  })
})

function markup(): string {
  // JSON.stringify carries every text node; testids stay greppable too.
  const json = JSON.stringify(renderer!.toJSON())
  const ids: string[] = []
  const seen = new Set<string>()
  for (const m of json.matchAll(/"data-testid":"([^"]+)"/g)) {
    if (!seen.has(m[1])) { seen.add(m[1]); ids.push(`[${m[1]}]`) }
  }
  return json + ' ' + ids.join(' ')
}

test('隧道页画出代理关系、发布端口与节点，凭据保持打码', async () => {
  await act(async () => {
    renderer = create(React.createElement(TunnelView))
  })
  const text = markup()
  assert.match(text, /\[tunnel-view\]/)
  assert.match(text, /203\.0\.113\.5:18443/)
  assert.match(text, /\[tunnel-forward-28095\]/)
  assert.match(text, /\[tunnel-forward-28096\]/)
  assert.match(text, /\[tunnel-node-n1\]/)
  assert.match(text, /s9-node/)
  assert.match(text, /在线/)
  assert.match(text, /已发布|无法从本机探测/)
  assert.doesNotMatch(text, /secret/, '视图里不出现未打码的凭据')
  await act(async () => { await Promise.resolve(); await Promise.resolve() })
})

test('引擎未在跑时给出恢复指引而不是空白', async () => {
  published = { alive: false, forwards: [] }
  await act(async () => {
    renderer = create(React.createElement(TunnelView))
  })
  const text = markup()
  assert.match(text, /发布进程没有在跑/)
  assert.match(text, /自动恢复/)
  assert.match(text, /未发布/)
})

test('没有部署记录时如实说还没有', async () => {
  relay = null
  published = null
  pierNodes = { nodes: [], relay: null }
  await act(async () => {
    renderer = create(React.createElement(TunnelView))
  })
  assert.match(markup(), /还没有经中继的部署/)
  relay = {
    addr: '203.0.113.5:18443', auth: 'pier:***', hub_port: 28095, console_port: 28096,
    publish_addr: '127.0.0.1', join_host: '127.0.0.1',
  }
})
