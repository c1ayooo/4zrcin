// The rule source panel: the token is write-only (the page shows only whether
// one is stored), a running pass offers cancel instead of a second start, the
// last pass's counts and skips are shown as the server reported them, and the
// sync button enters the one shared path.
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

interface Recorded {
  method: string
  path: string
  body?: string
}
let requests: Recorded[] = []
let sourceView: any
let sourceFailure = false
let ruleStatus: any = { reported: false }

const globals = globalThis as Record<string, any>
const saved: Record<string, any> = {}
const noop = () => {}

function json(data: unknown, status = 200): Response {
  return new Response(JSON.stringify(data), {
    status,
    headers: { 'content-type': 'application/json' },
  })
}

function fixture(overrides: Record<string, unknown> = {}) {
  return {
    settings: {
      repo: 'acme/rules',
      ref: 'main',
      token_set: true,
      proxy: 'http://***@proxy:8080',
      interval_minutes: 6,
      ...(overrides.settings as object ?? {}),
    },
    status: {
      running: false,
      state: {
        repo: 'acme/rules',
        ref: 'main',
        commit: 'abcdef1234567890',
        previous_commit: '1234567890abcdef',
        last_check_at: '2026-12-01T00:00:00Z',
        last_result: {
          at: '2026-12-01T00:00:00Z',
          commit: 'abcdef1234567890',
          status: 'synced',
          added: 2,
          updated: 1,
          deleted: 4,
          skipped: 3,
          skipped_files: [
            { path: 'fingers/http/web.yaml', reason: '与实例文件 fingers/custom/hand.yaml 里的指纹 "web" 同名，跳过' },
          ],
        },
        ...(overrides.state as object ?? {}),
      },
      ...(overrides.status as object ?? {}),
    },
  }
}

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
  globals.document = { visibilityState: 'visible', addEventListener: noop, removeEventListener: noop }
  globals.fetch = async (url: string, init?: any) => {
    const path = String(url)
    const method = (init?.method ?? 'GET').toUpperCase()
    if (sourceFailure && method === 'GET' && path.startsWith('/api/rules/source')) {
      return json({ error: '规则源不可用' }, 500)
    }
    if (path.startsWith('/api/rules/source')) {
      requests.push({ method, path, body: init?.body })
      if (method === 'PUT') {
        const body = init?.body ? JSON.parse(init.body) : {}
        sourceView = fixture({
          settings: {
            ...sourceView.settings,
            repo: body.repo ?? sourceView.settings.repo,
            ref: body.ref ?? sourceView.settings.ref,
            interval_minutes: body.interval_minutes ?? sourceView.settings.interval_minutes,
            proxy: body.proxy ?? sourceView.settings.proxy,
            token_set: body.clear_token ? false : sourceView.settings.token_set,
          },
        })
      }
      return json(sourceView)
    }
    if (path.startsWith('/api/rules/status')) return json(ruleStatus)
    if (path.startsWith('/api/rules')) return json({ rules: [], matched: 0 })
    return json({})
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
  requests = []
  sourceFailure = false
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

function byTestId(id: string): any {
  return renderer!.root.findAll((node: any) => node.props?.['data-testid'] === id)[0]
}

function markup(): string {
  return JSON.stringify(renderer!.toJSON())
}

test('the panel shows the saved source, the last pass and never a token', async () => {
  sourceView = fixture()
  await mount()
  const text = markup()
  assert.match(text, /acme\/rules/)
  assert.match(text, /已存令牌/)
  assert.match(text, /当前提交 abcdef12/)
  assert.match(text, /新增 2/)
  assert.match(text, /更新 1/)
  assert.match(text, /删除 4/)
  assert.match(text, /跳过 3/)
  assert.match(text, /与实例文件 fingers\/custom\/hand\.yaml/)
  assert.ok(byTestId('rule-source-rollback'), 'a previous commit offers rollback')
  assert.ok(!text.includes('ghp_'), 'the token never reaches the page')
  const token = renderer!.root.findAll((node: any) => node.props?.['aria-label'] === '规则源令牌')[0]
  assert.equal(token.props.value, '', 'the token input starts empty')
})

test('the immediate sync enters the one shared path', async () => {
  sourceView = fixture()
  await mount()
  await act(async () => { byTestId('rule-source-sync').props.onClick() })
  await act(async () => { await Promise.resolve(); await Promise.resolve() })
  assert.ok(requests.some(r => r.method === 'POST' && r.path.endsWith('/api/rules/source/sync')))
})

test('a running pass offers cancel instead of a second start', async () => {
  sourceView = fixture({ status: { running: true, phase: '下载规则包', started_at: '2026-12-01T00:00:00Z' } })
  await mount()
  assert.match(markup(), /同步中：下载规则包/)
  assert.ok(byTestId('rule-source-cancel'), 'cancel is the action while a pass runs')
  assert.equal(byTestId('rule-source-sync').props.disabled, true, 'no second start while one runs')
  await act(async () => { byTestId('rule-source-cancel').props.onClick() })
  await act(async () => { await Promise.resolve(); await Promise.resolve() })
  assert.ok(requests.some(r => r.method === 'POST' && r.path.endsWith('/api/rules/source/cancel')))
})

test('a failed first read never renders an editable empty form', async () => {
  sourceFailure = true
  await mount()
  const text = markup()
  assert.match(text, /读取规则源失败/)
  assert.match(text, /规则源不可用/)
  assert.equal(byTestId('rule-source-save'), undefined, 'no save from a state that never loaded')
  assert.equal(byTestId('rule-source-sync'), undefined, 'no sync from a state that never loaded')
})

test('a failed pass keeps its reason visible', async () => {
  sourceView = fixture({
    state: {
      last_result: {
        at: '2026-12-01T00:00:00Z',
        commit: 'abcdef1234567890',
        status: 'failed',
        added: 0,
        updated: 0,
        deleted: 0,
        skipped: 0,
        error: 'GitHub 令牌无效或已过期（HTTP 401）',
      },
    },
  })
  await mount()
  const text = markup()
  assert.match(text, /同步失败：GitHub 令牌无效或已过期/)
  assert.match(text, /当前提交 abcdef12/, 'the applied commit stays visible after a failure')
  assert.match(text, /新增 0/)
})

test('the node push block shows each node\'s content and reload result', async () => {
  sourceView = fixture()
  ruleStatus = {
    reported: false,
    push: {
      revision: 'abcdef1234567890',
      triggered_at: '2026-12-01T00:00:01Z',
      nodes: [
        { id: 'n1', name: 'remote', revision: 'abcdef1234567890', content: 'ok', reload: 'failed', error: '版本不符' },
        { id: 'n2', name: 'lab', revision: 'abcdef1234567890', content: 'pending', reload: 'pending', error: '节点不在线，重连后补发' },
      ],
    },
  }
  await mount()
  const text = markup()
  assert.match(text, /节点下发/)
  assert.match(text, /remote/)
  assert.match(text, /内容已到/)
  assert.match(text, /重载失败/)
  assert.match(text, /版本不符/)
  assert.match(text, /内容等待/)
  ruleStatus = { reported: false }
})

test('a never-synced source says so without inventing a schedule', async () => {
  sourceView = fixture({ settings: { interval_minutes: 0 }, state: { last_result: undefined } })
  await mount()
  const text = markup()
  assert.match(text, /尚未同步/)
  assert.ok(!text.includes('自动检查一次'), 'the field hint already explains the interval')
})

test('a save never sends an empty token, and clearing is explicit', async () => {
  sourceView = fixture()
  await mount()
  await act(async () => { byTestId('rule-source-save').props.onClick() })
  await act(async () => { await Promise.resolve(); await Promise.resolve() })
  const first = requests.filter(r => r.method === 'PUT').at(-1)
  assert.ok(first?.body)
  const body = JSON.parse(first!.body!)
  assert.equal(body.repo, 'acme/rules')
  assert.ok(!('ref' in body), 'no branch is sent: the server stores its default')
  assert.equal(body.interval_minutes, 6)
  assert.ok(!('token' in body), 'an empty token field is not sent')
  assert.ok(!('clear_token' in body), 'nothing is cleared by a plain save')

  await act(async () => { byTestId('rule-source-clear-token').props.onClick() })
  await act(async () => { byTestId('rule-source-save').props.onClick() })
  await act(async () => { await Promise.resolve(); await Promise.resolve() })
  const second = requests.filter(r => r.method === 'PUT').at(-1)
  assert.equal(JSON.parse(second!.body!).clear_token, true)
})
