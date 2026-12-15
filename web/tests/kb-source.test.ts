// The knowledge source panel: the token is write-only, a running pass offers
// cancel instead of a second start, rollback appears only when a previous
// commit exists, and a first read that failed never renders an editable form.
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { installFormElementShim } from './helpers/dom.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let KBSourcePanel: React.ComponentType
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
      repo: 'acme/kb',
      ref: '4z/kb',
      token_set: true,
      proxy: 'http://***@proxy:8080',
      interval_minutes: 6,
      ...(overrides.settings as object ?? {}),
    },
    status: {
      running: false,
      state: {
        repo: 'acme/kb',
        ref: '4z/kb',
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
            { path: 'kb009.json', reason: '与实例文件 kb009.json 同名，跳过' },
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
    location: { pathname: '/g/knowledge', search: '', hash: '', origin: 'http://localhost' },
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
    if (sourceFailure && method === 'GET' && path.startsWith('/api/kb/source')) {
      return json({ error: '知识源不可用' }, 500)
    }
    if (path.startsWith('/api/kb/source')) {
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
      if (method === 'POST') {
        return json({ started: true, status: sourceView.status })
      }
      return json(sourceView)
    }
    return json({})
  }

  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  KBSourcePanel = (await server.ssrLoadModule('/src/components/KBSourcePanel.tsx')).KBSourcePanel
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
    renderer = create(React.createElement(ConfirmProvider, null, React.createElement(KBSourcePanel)))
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
  assert.match(text, /acme\/kb/)
  assert.match(text, /已存令牌/)
  assert.match(text, /当前提交 abcdef12/)
  assert.match(text, /新增 2/)
  assert.match(text, /更新 1/)
  assert.match(text, /删除 4/)
  assert.match(text, /跳过 3/)
  assert.match(text, /与实例文件 kb009\.json 同名/)
  assert.ok(byTestId('kb-source-rollback'), 'a previous commit offers rollback')
  assert.ok(!text.includes('ghp_'), 'the token never reaches the page')
  const token = renderer!.root.findAll((node: any) => node.props?.['aria-label'] === '知识源令牌')[0]
  assert.equal(token.props.value, '', 'the token input starts empty')
})

test('the immediate sync enters the one shared path', async () => {
  sourceView = fixture()
  await mount()
  await act(async () => { byTestId('kb-source-sync').props.onClick() })
  await act(async () => { await Promise.resolve(); await Promise.resolve() })
  assert.ok(requests.some(r => r.method === 'POST' && r.path.endsWith('/api/kb/source/sync')))
})

test('a running pass offers cancel instead of a second start', async () => {
  sourceView = fixture({ status: { running: true, phase: '下载知识包', started_at: '2026-12-01T00:00:00Z' } })
  await mount()
  assert.match(markup(), /同步中：下载知识包/)
  assert.ok(byTestId('kb-source-cancel'), 'cancel is the action while a pass runs')
  assert.equal(byTestId('kb-source-sync').props.disabled, true, 'no second start while one runs')
  await act(async () => { byTestId('kb-source-cancel').props.onClick() })
  await act(async () => { await Promise.resolve(); await Promise.resolve() })
  assert.ok(requests.some(r => r.method === 'POST' && r.path.endsWith('/api/kb/source/cancel')))
})

test('a failed first read never renders an editable empty form', async () => {
  sourceFailure = true
  await mount()
  const text = markup()
  assert.match(text, /读取知识源失败/)
  assert.match(text, /知识源不可用/)
  assert.equal(byTestId('kb-source-save'), undefined, 'no save from a state that never loaded')
  assert.equal(byTestId('kb-source-sync'), undefined, 'no sync from a state that never loaded')
})

test('a corrupt manifest is reported without hiding the last pass', async () => {
  sourceView = fixture({ status: { state_error: '同步清单无法读取：invalid character' } })
  await mount()
  assert.match(markup(), /同步清单不可用：同步清单无法读取/)
  assert.ok(byTestId('kb-source-sync'), 'a manifest error still allows an operator retry')
})

test('a save never sends an empty token, and clearing is explicit', async () => {
  sourceView = fixture()
  await mount()
  await act(async () => { byTestId('kb-source-save').props.onClick() })
  await act(async () => { await Promise.resolve(); await Promise.resolve() })
  const first = requests.filter(r => r.method === 'PUT').at(-1)
  assert.ok(first?.body)
  const body = JSON.parse(first!.body!)
  assert.equal(body.repo, 'acme/kb')
  assert.ok(!('ref' in body), 'no branch is sent: the server stores its default')
  assert.equal(body.interval_minutes, 6)
  assert.ok(!('token' in body), 'an empty token field is not sent')
  assert.ok(!('clear_token' in body), 'nothing is cleared by a plain save')

  await act(async () => { byTestId('kb-source-clear-token').props.onClick() })
  await act(async () => { byTestId('kb-source-save').props.onClick() })
  await act(async () => { await Promise.resolve(); await Promise.resolve() })
  const second = requests.filter(r => r.method === 'PUT').at(-1)
  assert.equal(JSON.parse(second!.body!).clear_token, true)
})
