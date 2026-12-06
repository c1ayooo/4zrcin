// 「Hub 实际生效的值」并排视图的纯规则：对照四行、一致判定（尾斜杠不算
// 差异、键只比「是否已配置」）、检查项的一句结论。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { hubCheckLine, hubConfigRows } from '../src/lib/settings.ts'
import type { HubConfigView } from '../src/lib/types.ts'

const FILE = { base_url: 'http://gw.test/v1', model: 'm-1', provider: 'openai', api_key_set: true }

function hub(active: Partial<NonNullable<HubConfigView['llm']>['active']>, loaded = true): HubConfigView {
  return { path: '/home/op/.cyber/cyber.yaml', loaded, llm: { activeProfile: 'main', active: active as never } }
}

test('两侧一致：四行全部 match，空值都算「未设置」', () => {
  const rows = hubConfigRows(FILE, hub({
    provider: 'openai', model: 'm-1', baseUrl: 'http://gw.test/v1', apiKeyConfigured: true,
  }))
  assert.deepEqual(rows.map((row) => row.field), ['provider', 'model', 'base_url', 'api_key'])
  assert.ok(rows.every((row) => row.match), rows.map((row) => `${row.field}:${row.file}/${row.hub}`).join())
})

test('尾斜杠不算 base_url 差异；大小写敏感的模型名算', () => {
  const slash = hubConfigRows(FILE, hub({ provider: 'openai', model: 'm-1', baseUrl: 'http://gw.test/v1///', apiKeyConfigured: true }))
  assert.ok(slash.every((row) => row.match))
  const cased = hubConfigRows(FILE, hub({ provider: 'openai', model: 'M-1', baseUrl: 'http://gw.test/v1', apiKeyConfigured: true }))
  assert.equal(cased.find((row) => row.field === 'model')?.match, false)
})

test('每一处不一致都被点名：provider、模型、键', () => {
  const rows = hubConfigRows(FILE, hub({ provider: 'anthropic', model: 'other', baseUrl: 'http://gw.test/v1', apiKeyConfigured: false }))
  assert.equal(rows.find((row) => row.field === 'provider')?.match, false)
  assert.equal(rows.find((row) => row.field === 'model')?.match, false)
  assert.equal(rows.find((row) => row.field === 'api_key')?.match, false)
  assert.deepEqual(
    rows.find((row) => row.field === 'api_key'),
    { field: 'api_key', file: '已配置', hub: '未配置', match: false },
  )
})

test('宿主视图缺省（不可达/未加载）时全部按「未设置」对照，不编值', () => {
  const rows = hubConfigRows(FILE, undefined)
  assert.equal(rows.find((row) => row.field === 'model')?.hub, '未设置')
  assert.equal(rows.find((row) => row.field === 'model')?.match, false)
})

test('检查项的一句结论：通过带延迟与详情，失败带错误原文', () => {
  assert.equal(hubCheckLine({ name: 'llm', ok: true, latency_ms: 420, detail: 'm-1' }), '通 · 420ms · m-1')
  assert.equal(hubCheckLine({ name: 'llm', ok: true, latency_ms: 0 }), '通 · 0ms')
  assert.equal(hubCheckLine({ name: 'gw', ok: false, latency_ms: 12, error: 'dial refused' }), '不通 · 12ms · dial refused')
})
