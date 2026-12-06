// 观测导出面板的纯规则：键白名单与服务器同一条，顺序稳定，工具组多选的
// payload 是排序后的全量清单。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  optionalToolsPayload,
  optionalToolsProblem,
  otelEnvProblem,
  sortedOtelEntries,
} from '../src/lib/settings.ts'
import type { OptionalToolInfo } from '../src/lib/types.ts'

test('OTEL_ 键白名单：标准形状放行，外来键与非法值拒绝', () => {
  assert.equal(otelEnvProblem({
    OTEL_EXPORTER_OTLP_ENDPOINT: 'http://collector.internal:4318',
    OTEL_EXPORTER_OTLP_HEADERS: 'x-tenant=acme',
    OTEL_PROPAGATORS: 'tracecontext,baggage',
  }), null)

  for (const env of [
    { CYBER_OTEL_PROJECT: 'p' },
    { otel_service_name: 'x' },
    { 'OTEL A': 'x' },
    { 'OTEL-KEY': 'x' },
    { '': 'x' },
    { OTEL_SERVICE_NAME: '' },
    { OTEL_SERVICE_NAME: '   ' },
    { OTEL_SERVICE_NAME: 'a\nb' },
  ]) {
    assert.match(otelEnvProblem(env) ?? '', /OTEL_|不能为空|不能包含换行/)
  }
})

test('错误信息点名具体的键', () => {
  assert.match(otelEnvProblem({ FOO: 'x' }) ?? '', /FOO/)
  assert.match(otelEnvProblem({ OTEL_SERVICE_NAME: '' }) ?? '', /OTEL_SERVICE_NAME/)
})

test('sortedOtelEntries 按 key 排序并容忍缺省', () => {
  assert.deepEqual(sortedOtelEntries(undefined), [])
  assert.deepEqual(
    sortedOtelEntries({ OTEL_SERVICE_NAME: 'z', OTEL_PROPAGATORS: 't' }),
    [['OTEL_PROPAGATORS', 't'], ['OTEL_SERVICE_NAME', 'z']],
  )
})

const KNOWN: OptionalToolInfo[] = [
  { name: 'search', label: '搜索' },
  { name: 'browser', label: '浏览器' },
  { name: 'record', label: '录屏' },
]

test('工具组 payload 是排序后的全量清单，空选 = []（全部启用）', () => {
  assert.deepEqual(optionalToolsPayload(['browser', 'search']), ['browser', 'search'])
  assert.deepEqual(optionalToolsPayload(['record', 'browser']), ['browser', 'record'])
  assert.deepEqual(optionalToolsPayload([]), [])
})

test('名单外的工具组在提交前点名', () => {
  assert.equal(optionalToolsProblem(['search'], KNOWN), null)
  assert.match(optionalToolsProblem(['sniper'], KNOWN) ?? '', /sniper/)
})
