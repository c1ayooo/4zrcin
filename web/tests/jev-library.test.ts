import { test } from 'node:test'
import assert from 'node:assert/strict'
import { api } from '../src/lib/api.ts'
import {
  jevClaimSummary,
  jevClaimTypeLabel,
  jevLearningLabel,
  jevModeLabel,
  jevReflexStateLabel,
  jevReflexSummary,
  jevStatusLabel,
} from '../src/lib/jev.ts'
import type { JevLibraryView } from '../src/lib/types.ts'

test('JEV node vocabulary projects onto console labels', () => {
  // ClaimType 是节点的原词：choice/score/noul。
  assert.equal(jevClaimTypeLabel('choice'), '单选')
  assert.equal(jevClaimTypeLabel('score'), '评分')
  assert.equal(jevClaimTypeLabel('noul'), '效用')
  assert.equal(jevClaimTypeLabel('unspecified'), '未指定')
  // 归档是 Reflex 唯一的生命周期标记。
  assert.equal(jevReflexStateLabel({ archived: false }), '在用')
  assert.equal(jevReflexStateLabel({ archived: true }), '已归档')
  // mode/learning/status 是节点的配置判定。
  assert.equal(jevModeLabel('auto'), '接管开')
  assert.equal(jevModeLabel('off'), '接管关')
  assert.equal(jevLearningLabel('auto'), '学习开')
  assert.equal(jevLearningLabel('frozen'), '学习冻结')
  assert.deepEqual(jevStatusLabel('ready'), { label: '就绪', tone: 'success' })
  assert.equal(jevStatusLabel('off').label, '已关闭')
  assert.equal(jevStatusLabel('unavailable').label, '模型不可用')
})

test('summaries keep the row one line: context with options, reflex as when→decide→observe', () => {
  assert.equal(
    jevClaimSummary({ context: '先试哪个入口', options: ['后台', '登录页'] }),
    '先试哪个入口（选项：后台、登录页）',
  )
  assert.equal(jevClaimSummary({ context: '先试哪个入口' }), '先试哪个入口')
  assert.equal(
    jevReflexSummary({ when: '看到登录页', decide: '先试默认口令', observe: '记录响应码' }),
    '看到登录页 → 先试默认口令 → 记录响应码',
  )
  // 缺段不产生空箭头。
  assert.equal(jevReflexSummary({ when: '看到登录页' }), '看到登录页')
})

test('the library read hits the project namespace with the optional session', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  const calls: string[] = []
  const available: JevLibraryView = {
    state: 'available',
    session_id: 'sess-1',
    checked_at: '2026-12-07T02:00:00Z',
    library: { mode: 'auto', status: 'ready', revision: 'rev-9', learning: 'auto', claims: [], reflexes: [] },
  }
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async (url) => {
    calls.push(String(url))
    return new Response(JSON.stringify(available))
  }
  try {
    await api.jevLibrary()
    await api.jevLibrary('sess-7')
    assert.deepEqual(calls, ['/p/fixture/api/jev/library', '/p/fixture/api/jev/library?session=sess-7'])
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})

test('an unavailable read keeps the node reason so the page can show an error, not an empty table', async () => {
  const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
  const originalFetch = globalThis.fetch
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { location: { pathname: '/p/fixture/' } } })
  globalThis.fetch = async () =>
    new Response(JSON.stringify({
      state: 'unavailable',
      reason: 'sess-1：aop: JEV_DENIED：session is not open on this node',
      checked_at: '2026-12-07T02:00:00Z',
    }))
  try {
    const view = await api.jevLibrary()
    assert.equal(view.state, 'unavailable')
    assert.ok(view.reason?.includes('JEV_DENIED'))
    assert.equal(view.library, undefined)
  } finally {
    globalThis.fetch = originalFetch
    if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
    else Reflect.deleteProperty(globalThis, 'window')
  }
})
