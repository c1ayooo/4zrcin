import { test } from 'node:test'
import assert from 'node:assert/strict'
import { File } from 'node:buffer'
import { ApiError, api, formatIntentActionError } from '../src/lib/api.ts'
import type { VulnEntry } from '../src/lib/types.ts'

test('native IOA project and instance views use distinct read-only endpoints', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  const calls: { url: string; method: string }[] = []
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async (url, init) => {
    calls.push({ url: String(url), method: init?.method ?? 'GET' })
    return new Response('{"records":[],"sessions":{}}')
  }
  try {
    await api.ioaObservations()
    await api.instanceIOAObservations()
    assert.deepEqual(calls, [
      { url: '/p/fixture/api/ioa/events', method: 'GET' },
      { url: '/api/ioa/events', method: 'GET' },
    ])
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('expired login preserves the selected view, record and graph selection', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  let redirect = ''
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: {
    pathname: '/p/example/', search: '?view=runs&run=r_example', hash: '#selection',
    assign: (url: string) => { redirect = url },
  } } })
  globalThis.fetch = async () => new Response('{}', { status: 401 })
  try {
    await assert.rejects(api.health(), /需要登录/)
    assert.equal(new URL(redirect, 'http://localhost').searchParams.get('next'), '/p/example/?view=runs&run=r_example#selection')
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('unavailable human action is sent as a distinct receipt, not completed login', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  let sent: { url?: string; body?: unknown } = {}
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async (url, init) => {
    sent = {url: String(url), body: JSON.parse(String(init?.body))}
    return new Response('{"accepted":true}')
  }
  try {
    await api.completeOperator('in_example', 'op_example', '没有账号，本次仅测未登录面', 'unavailable')
    assert.equal(sent.url, '/p/fixture/api/intents/in_example/operator/complete')
    assert.deepEqual(sent.body, {request_id:'op_example', response:'没有账号，本次仅测未登录面', resolution:'unavailable'})
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('parkIntent refuses an empty reason before any request, sends a trimmed reason, and cancelIntent is removed', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  const calls: { url: string; body: unknown }[] = []
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async (url, init) => {
    calls.push({ url: String(url), body: init?.body ? JSON.parse(String(init.body)) : null })
    return new Response('{"id":"in_example","status":"parked","park_reason":"意图越界","stopped_by":"operator"}')
  }
  try {
    assert.equal('cancelIntent' in api, false, 'cancelIntent route was removed')
    await assert.rejects(api.parkIntent('in_example', '   '), /没有理由的停放等于丢工作/)
    assert.equal(calls.length, 0, 'an empty reason must not reach the wire')
    const result = await api.parkIntent('in_example', '  意图越界  ')
    assert.equal(calls.length, 1)
    assert.equal(calls[0].url, '/p/fixture/api/intents/in_example/park')
    assert.deepEqual(calls[0].body, { reason: '意图越界' })
    assert.equal(result.status, 'parked')
    assert.equal(result.stopped_by, 'operator')
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('a 409 park or stopped_by_operator keeps the server reason, status and code', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async () =>
    new Response('{"error":"意图由操作员停止：请让操作员处理","code":"stopped_by_operator"}', { status: 409 })
  try {
    await assert.rejects(api.reopenIntent('in_example'), (error: unknown) => {
      assert.ok(error instanceof ApiError)
      assert.equal(error.status, 409)
      assert.equal(error.code, 'stopped_by_operator')
      assert.match(formatIntentActionError(error), /stopped_by_operator/)
      assert.match(formatIntentActionError(error), /操作员/)
      return true
    })
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('project export is a JSON POST and import uploads the archive as the body', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  const calls: { url: string; method: string; type: string; body: unknown }[] = []
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/g/' } } })
  globalThis.fetch = async (url, init) => {
    const headers = (init?.headers ?? {}) as Record<string, string>
    calls.push({ url: String(url), method: init?.method ?? 'GET', type: headers['Content-Type'] ?? '', body: init?.body })
    return new Response('{"name":"p-1.zrcinproj","url":"/api/exports/p-1.zrcinproj","size":1,"manifest":{},"project":{}}')
  }
  try {
    await api.exportProject('p-1')
    // Import uploads the archive byte-for-byte: the page never inspects the
    // suffix, so the server stays the one place that validates the format.
    const archive = new File(['PK'], 'p-1.zrcinproj', { type: 'application/zip' })
    await api.importProject(archive)
    assert.deepEqual(calls.map(c => ({ url: c.url, method: c.method, type: c.type })), [
      { url: '/api/projects/p-1/export', method: 'POST', type: 'application/json' },
      { url: '/api/projects/import', method: 'POST', type: 'application/zip' },
    ])
    // The archive must stay a binary body: base64-in-JSON would triple its size
    // in the page and defeat the server's temp-file streaming path.
    assert.ok(calls[1].body instanceof File)
    assert.equal(typeof calls[1].body, 'object')
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('editing an intent is a PATCH of the plan text carrying the edit_version read', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  const calls: { url: string; method: string; body: unknown }[] = []
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async (url, init) => {
    calls.push({ url: String(url), method: init?.method ?? 'GET', body: init?.body ? JSON.parse(String(init.body)) : null })
    return new Response('{"id":"in_1","title":"新标题","description":"旧说明","eval":"新验收","edit_version":1,"status":"pending"}')
  }
  try {
    const updated = await api.editIntent('in_1', { version: 0, title: '新标题', eval: '新验收' })
    assert.deepEqual(calls, [{
      url: '/p/fixture/api/intents/in_1',
      method: 'PATCH',
      body: { version: 0, title: '新标题', eval: '新验收' },
    }])
    assert.equal(updated.edit_version, 1)
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('a refused intent edit keeps its stable code so the editor can explain the lock', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async () =>
    new Response('{"error":"意图已有运行记录，计划正文不能再改","code":"intent_not_editable"}', { status: 409 })
  try {
    await assert.rejects(api.editIntent('in_1', { version: 2, eval: 'x' }), (error: unknown) => {
      assert.ok(error instanceof ApiError)
      assert.equal(error.status, 409)
      assert.equal(error.code, 'intent_not_editable')
      return true
    })
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('project-scoped health and bundle download stay under the project base', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  const calls: string[] = []
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async (url) => {
    calls.push(String(url))
    return new Response('{"ok":true,"executor":"fixture"}')
  }
  try {
    await api.health()
    assert.deepEqual(calls, ['/p/fixture/api/health'])
    // The download handler only exists on the project mux; an instance-level
    // /api/bundles/... URL would fall through to the instance 404.
    assert.equal(api.bundleURL('b-1.zip'), '/p/fixture/api/bundles/b-1.zip')
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('a GitHub candidate is parsed at instance level and registered on the chosen project face', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  const calls: { url: string; method: string; body: unknown }[] = []
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/g/' } } })
  globalThis.fetch = async (url, init) => {
    calls.push({
      url: String(url),
      method: init?.method ?? 'GET',
      body: init?.body ? JSON.parse(String(init.body)) : null,
    })
    return new Response(String(url).includes('connection-candidates')
      ? '{"candidates":[]}'
      : '{"connection":{"id":"oc_1"}}')
  }
  const candidate = {
    finding_id: 'f_1', rule_id: 'mysql-dsn', repo: 'org/repo', path: 'a.yml', line: 4,
    kind: 'mysql', host: 'db.internal', port: 3306, username: 'reader', auth: 'password',
    database: 'app', fingerprint: '', allow_write: false, tls: 'off',
    credential: { password: 'dbpass' },
  }
  try {
    await api.githubConnectionCandidates('f_1')
    const saved = await api.githubRegisterConnection('p_2', candidate)
    assert.deepEqual(calls, [
      { url: '/api/github/findings/f_1/connection-candidates', method: 'GET', body: null },
      { url: '/p/p_2/api/ops/connections', method: 'POST', body: {
        kind: 'mysql', host: 'db.internal', port: 3306, username: 'reader', auth: 'password',
        database: 'app', fingerprint: '', allow_write: false, tls: 'off',
        credential: { password: 'dbpass' },
      } },
    ])
    assert.equal(saved.connection.id, 'oc_1')
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('GitHub rules are read, edited and toggled through the instance API', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  const calls: { url: string; method: string; body: unknown }[] = []
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/g/' } } })
  globalThis.fetch = async (url, init) => {
    calls.push({
      url: String(url),
      method: init?.method ?? 'GET',
      body: init?.body ? JSON.parse(String(init.body)) : null,
    })
    const target = String(url)
    if (target.endsWith('/api/github/rules') && (init?.method ?? 'GET') === 'GET') {
      return new Response('{"rules":[{"id":"aws-session-token","name":"AWS Session Token","category":"credential","severity":"critical","pattern":"x","entropy":0,"enabled":true,"builtin":true}],"builtin_changed":false}')
    }
    if (target.endsWith('/api/github/rules/test')) {
      return new Response('{"hits":[{"rule_id":"draft","rule_name":"草稿","category":"credential","severity":"medium","match":"acme_abcd1234","context":"token = acme_abcd1234","line":1}]}')
    }
    if (target.endsWith('/api/github/rules/sync')) return new Response('{"added":2}')
    if (target.endsWith('/api/github/rules/restore')) return new Response('{"ok":true}')
    if ((init?.method ?? 'GET') === 'DELETE') return new Response('{"ok":true}')
    return new Response('{"id":"acme/token","name":"n","category":"credential","severity":"high","pattern":"p","entropy":0,"enabled":true,"builtin":false}')
  }
  const rule = {
    id: 'acme/token', name: 'Acme 令牌', category: 'credential', severity: 'high',
    pattern: '\\bacme_[a-z0-9]{32}\\b', entropy: 0, enabled: true,
  }
  try {
    const page = await api.githubRules()
    assert.equal(page.rules.length, 1)
    assert.equal(page.rules[0].builtin, true)

    const created = await api.githubCreateRule(rule)
    assert.equal(created.id, 'acme/token')
    await api.githubUpdateRule(rule.id, { ...rule, severity: 'critical' })
    await api.githubSetRuleEnabled(rule.id, false)
    const tested = await api.githubTestRule({ pattern: '\\bacme_[a-z0-9]{8}\\b', entropy: 0, text: 'token = acme_abcd1234' })
    assert.equal(tested.hits[0].match, 'acme_abcd1234')
    await api.githubDeleteRule(rule.id)
    assert.equal((await api.githubSyncRules()).added, 2)
    await api.githubRestoreRules()

    assert.deepEqual(calls.map((c) => `${c.method} ${c.url}`), [
      'GET /api/github/rules',
      'POST /api/github/rules',
      'PUT /api/github/rules/acme%2Ftoken',
      'PUT /api/github/rules/acme%2Ftoken/enabled',
      'POST /api/github/rules/test',
      'DELETE /api/github/rules/acme%2Ftoken',
      'POST /api/github/rules/sync',
      'POST /api/github/rules/restore',
    ])
    assert.deepEqual(calls[3].body, { enabled: false })
    assert.deepEqual(calls[6].body, {})
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

// 漏洞库单页上限 500 条（vulnlib.MaxPageSize）：概览的整项目读取曾经一次要
// limit=5000，服务端回 400 bad_page_size，漏洞日历因此一直空着。整读按页取齐，
// 且任何一页都不超过上限。
test('a whole-project vulnerability read pages through the library cap', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  const sent: string[] = []
  const row = (id: string) => ({ id }) as unknown as VulnEntry
  globalThis.fetch = async (url) => {
    const u = new URL(String(url), 'http://zrcin.test')
    sent.push(u.pathname + u.search)
    const page = Number(u.searchParams.get('page'))
    return new Response(JSON.stringify({
      vulns: page === 1 ? Array.from({ length: 500 }, (_, i) => row(`v${i}`)) : [row('v500')],
      total: 900, matched: 501, page, page_size: 500,
    }))
  }
  try {
    const out = await api.vulnsAll({ project: 'p_x' })
    assert.equal(out.vulns.length, 501)
    assert.equal(out.vulns[500].id, 'v500')
    assert.equal(out.total, 900)
    assert.equal(out.matched, 501)
    assert.deepEqual(sent, [
      '/api/vulns?project=p_x&page_size=500&page=1',
      '/api/vulns?project=p_x&page_size=500&page=2',
    ])
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

// 工具目录按项目读取（/p/<项目>/api/tools），实例面没有这条路由：应用目录在
// 实例面时必须点名项目，裸的 /api/tools 只会 404。
test('the tool catalog is read on a named project face', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  const sent: string[] = []
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/g/' } } })
  globalThis.fetch = async (url, init) => {
    sent.push(`${init?.method ?? 'GET'} ${String(url)}`)
    return new Response('{}', { status: 200 })
  }
  try {
    await api.tools('p_x')
    await api.runtimeTools('p_x')
    assert.deepEqual(sent, ['GET /p/p_x/api/tools', 'GET /p/p_x/api/tools/runtime'])
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})
