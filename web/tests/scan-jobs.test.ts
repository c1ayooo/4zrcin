import { test } from 'node:test'
import assert from 'node:assert/strict'
import { ApiError, api } from '../src/lib/api.ts'
import {
  scanArtifactLabel,
  scanJobCancelable,
  scanJobLive,
  scanJobOptionsLabel,
  scanJobStatusKind,
  scanJobStatusLabel,
  SCAN_JOB_STATUSES,
} from '../src/lib/scan-jobs.ts'
import type { ScanJob, ScanJobStatus } from '../src/lib/types.ts'

function job(status: ScanJobStatus, scanID?: string): ScanJob {
  return {
    id: 'sc_x',
    request_id: 'scq_x',
    scan_id: scanID,
    target: '10.0.0.5',
    mode: 'quick',
    status,
    submitted_at: '2026-12-06T02:00:00Z',
    updated_at: '2026-12-06T02:00:00Z',
  }
}

test('scan job statuses project onto labels and indicator kinds', () => {
  for (const status of SCAN_JOB_STATUSES) {
    const label = scanJobStatusLabel(status)
    assert.ok(label.length > 0, `status ${status} has a label`)
    assert.ok(scanJobStatusKind(status), `status ${status} has an indicator kind`)
  }
  assert.equal(scanJobStatusLabel('submitting'), '提交中')
  // submitting 不是排队：答案还没回来，不该显示成 Hub 的 queued。
  assert.notEqual(scanJobStatusLabel('submitting'), scanJobStatusLabel('queued'))
  assert.equal(scanJobStatusLabel('rejected'), '已拒绝')
})

test('live statuses drive the poll; terminal ones stop it', () => {
  for (const live of ['submitting', 'queued', 'running'] as const) {
    assert.equal(scanJobLive(live), true, `${live} is live`)
  }
  for (const done of ['rejected', 'completed', 'failed', 'canceled'] as const) {
    assert.equal(scanJobLive(done), false, `${done} is terminal`)
  }
})

test('only hub-accepted live jobs are cancelable', () => {
  assert.equal(scanJobCancelable(job('queued', 'hub-1')), true)
  assert.equal(scanJobCancelable(job('running', 'hub-1')), true)
  // Hub 还没接受（没有 scan_id）的作业没有可取消的扫描。
  assert.equal(scanJobCancelable(job('queued')), false)
  assert.equal(scanJobCancelable(job('submitting')), false)
  // 终态不可取消，哪怕 scan_id 还在。
  assert.equal(scanJobCancelable(job('completed', 'hub-1')), false)
})

test('options label names the non-default choices only', () => {
  assert.equal(scanJobOptionsLabel({ mode: 'quick' }), 'quick')
  assert.equal(scanJobOptionsLabel({ mode: 'full', verify: false }), 'full · 验证关')
  assert.equal(scanJobOptionsLabel({ mode: 'quick', verify: true, sniper: true }), 'quick · 验证开 · 狙击')
  assert.equal(scanArtifactLabel({ tool: 'gogo', kind: 'service', target: '10.0.0.5:80' }), 'gogo/service · 10.0.0.5:80')
})

test('scan job API calls hit the project namespace', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  const calls: { url: string; method: string; body?: string }[] = []
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async (url, init) => {
    calls.push({ url: String(url), method: init?.method ?? 'GET', body: typeof init?.body === 'string' ? init.body : undefined })
    return new Response('{"scans":[],"job":{"id":"sc_x","request_id":"scq_x","target":"10.0.0.5","mode":"quick","status":"queued","submitted_at":"2026-12-06T02:00:00Z","updated_at":"2026-12-06T02:00:00Z"},"artifacts":[]}')
  }
  try {
    await api.scans()
    await api.createScan({ target: '10.0.0.5', mode: 'quick', verify: undefined, sniper: false })
    await api.cancelScan('sc_x')
    await api.scanArtifacts('sc_x')
    await api.pullScanArtifacts('sc_x')
    await api.importScanAssets('sc_x')
    assert.deepEqual(calls.map((c) => ({ url: c.url, method: c.method })), [
      { url: '/p/fixture/api/scans', method: 'GET' },
      { url: '/p/fixture/api/scans', method: 'POST' },
      { url: '/p/fixture/api/scans/sc_x/cancel', method: 'POST' },
      { url: '/p/fixture/api/scans/sc_x/artifacts', method: 'GET' },
      { url: '/p/fixture/api/scans/sc_x/artifacts', method: 'POST' },
      { url: '/p/fixture/api/scans/sc_x/import', method: 'POST' },
    ])
    // 不指定 = 不传值，不是 false：三态由执行节点解析默认。
    const submitBody = JSON.parse(calls[1].body ?? '{}') as Record<string, unknown>
    assert.deepEqual(submitBody, { target: '10.0.0.5', mode: 'quick', sniper: false })
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('a hub rejection surfaces its own message, not a transport error', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async () =>
    new Response('{"error":"no scan execution nodes connected; connect a cyber-scan agent with --server-url","code":"FAILED_PRECONDITION","job":{"status":"rejected"}}', {
      status: 422,
    })
  try {
    let message = ''
    try {
      await api.createScan({ target: '10.0.0.9', mode: 'full' })
    } catch (e) {
      message = e instanceof Error ? e.message : String(e)
      assert.ok(e instanceof ApiError && e.status === 422)
    }
    assert.ok(message.includes('no scan execution nodes connected'), `rejection text kept: ${message}`)
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})
