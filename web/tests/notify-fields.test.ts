import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  CHANNEL_FIELDS,
  SEVERITY_OPTIONS,
  buildChannelConfig,
  formatHeaderLines,
  formatRecipients,
  parseHeaderLines,
  parseRecipients,
  type ChannelFieldDef,
} from '../src/lib/notify-fields.ts'



test('parseHeaderLines 解析多行 Key: Value，忽略空行与缺冒号的行', () => {
  assert.deepEqual(parseHeaderLines('Authorization: Bearer t\nX-Token: s\n\n没有冒号\n: 空'), {
    Authorization: 'Bearer t',
    'X-Token': 's',
  })
})

test('formatHeaderLines/parseHeaderLines 往返一致', () => {
  const headers = { Authorization: 'Bearer t', 'X-Token': 's' }
  assert.deepEqual(parseHeaderLines(formatHeaderLines(headers)), headers)
})

test('parseRecipients 兼容逗号/中文逗号/分号/换行分隔并去空白', () => {
  assert.deepEqual(parseRecipients('a@x.com, b@x.com\nc@x.com；d@x.com； e@x.com'), [
    'a@x.com', 'b@x.com', 'c@x.com', 'd@x.com', 'e@x.com',
  ])
})

test('formatRecipients 把数组渲染回文本框内容', () => {
  assert.equal(formatRecipients(['a@x.com', 'b@x.com']), 'a@x.com, b@x.com')
  assert.equal(formatRecipients(undefined), '')
})

test('buildConfig 按 dingtalk 字段表产出 webhook/secret', () => {
  const cfg = buildChannelConfig('dingtalk', { webhook: 'https://oapi…', secret: 'SEC1' })
  assert.deepEqual(cfg, { webhook: 'https://oapi…', secret: 'SEC1' })
})

test('钉钉/企微的 auto_report 转布尔', () => {
  assert.deepEqual(buildChannelConfig('wecom', { webhook: 'https://qy…', auto_report: 'true' }),
    { webhook: 'https://qy…', auto_report: true })
  assert.deepEqual(buildChannelConfig('dingtalk', { webhook: 'https://oapi…', auto_report: 'false' }),
    { webhook: 'https://oapi…', auto_report: false })
})

test('buildConfig 把 email 的收件人转数组、端口转数字、TLS 转布尔', () => {
  const cfg = buildChannelConfig('email', {
    host: 'smtp.example.com', port: '465', tls: 'true',
    from: 'noreply@x.com', to: 'a@x.com, b@x.com',
  })
  assert.deepEqual(cfg, {
    host: 'smtp.example.com',
    port: 465,
    tls: true,
    from: 'noreply@x.com',
    to: ['a@x.com', 'b@x.com'],
  })
})

test('buildConfig 的 webhook 自定义头转映射，空值字段不落库', () => {
  const cfg = buildChannelConfig('webhook', {
    url: 'https://x/hook', method: 'POST',
    headers: 'X-Token: s', body_template: '', content_type: '',
  })
  assert.deepEqual(cfg, { url: 'https://x/hook', method: 'POST', headers: { 'X-Token': 's' } })
})

test('buildConfig 的 feishu 应用模式产出 app_id/app_secret/receive_id/receive_id_type', () => {
  const cfg = buildChannelConfig('feishu', {
    mode: 'app', app_id: 'cli_abc', app_secret: 's3cret',
    receive_id_type: 'chat_id', receive_id: 'oc_123',
    webhook: '', secret: '',
  })
  assert.deepEqual(cfg, {
    mode: 'app', app_id: 'cli_abc', app_secret: 's3cret',
    receive_id_type: 'chat_id', receive_id: 'oc_123',
  })
})

test('feishu 字段按接入方式条件显示：webhook 模式不含 app 字段，反之亦然', () => {
  const fields = CHANNEL_FIELDS.feishu ?? []
  const shown = (values: Record<string, string>) =>
    fields.filter((f) => !f.when || f.when(values)).map((f) => f.key)
  assert.deepEqual(shown({}), ['mode', 'webhook', 'secret'])
  assert.deepEqual(shown({ mode: 'webhook' }), ['mode', 'webhook', 'secret'])
  assert.deepEqual(shown({ mode: 'app' }), ['mode', 'app_id', 'app_secret', 'receive_id_type', 'receive_id', 'auto_report'])
  assert.deepEqual(shown({ mode: 'app', auto_report: 'true' }),
    ['mode', 'app_id', 'app_secret', 'receive_id_type', 'receive_id', 'auto_report', 'wiki_space', 'wiki_node', 'wiki_base_url'])
})

test('buildConfig 的 feishu auto_report 开关联动 wiki 字段并转布尔', () => {
  const cfg = buildChannelConfig('feishu', {
    mode: 'app', app_id: 'cli_x', app_secret: 's',
    auto_report: 'true', wiki_space: '报告库', wiki_node: '', wiki_base_url: '',
  })
  assert.deepEqual(cfg, { mode: 'app', app_id: 'cli_x', app_secret: 's', auto_report: true, wiki_space: '报告库' })
})

test('feishu 的 app_secret 是 password 字段且在 secret_keys 语义下不应明文回显', () => {
  const f = (CHANNEL_FIELDS.feishu ?? []).find((d) => d.key === 'app_secret')
  assert.equal(f?.type, 'password')
})

test('每种通道类型都有字段表，secret 类字段用 password 控件', () => {
  for (const kind of ['dingtalk', 'feishu', 'wecom', 'webhook', 'telegram', 'email']) {
    assert.ok(CHANNEL_FIELDS[kind]?.length, `${kind} 缺字段表`)
  }
  assert.equal(CHANNEL_FIELDS.dingtalk.find((f) => f.key === 'secret')?.type, 'password')
  assert.equal(CHANNEL_FIELDS.email.find((f) => f.key === 'password')?.type, 'password')
})

test('级别门槛选项覆盖完整四级并可回到不限', () => {
  assert.deepEqual(SEVERITY_OPTIONS.map((o) => o.value), ['', 'low', 'medium', 'high', 'critical'])
})
