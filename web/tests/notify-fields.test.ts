import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import {
  CHANNEL_FIELDS,
  IM_SECRET_MASK,
  SEVERITY_OPTIONS,
  buildChannelConfig,
  formatHeaderLines,
  formatRecipients,
  imChatKey,
  imDraftFromView,
  imWriteBody,
  parseHeaderLines,
  parseRecipients,
  type ChannelFieldDef,
} from '../src/lib/notify-fields.ts'
import type { IMConfigView } from '../src/lib/types.ts'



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

test('auto_report 已退役：通知表单不再暴露或产出该键（开关在项目清单）', () => {
  for (const kind of ['dingtalk', 'feishu', 'wecom']) {
    assert.equal(
      (CHANNEL_FIELDS[kind] ?? []).some((f) => f.key === 'auto_report'),
      false,
      `${kind} 的字段表仍暴露 auto_report`,
    )
  }
  // 旧表单值残留也不能再被写回配置：生成开关已不在通道上。
  assert.deepEqual(buildChannelConfig('wecom', { webhook: 'https://qy…', auto_report: 'true' }),
    { webhook: 'https://qy…' })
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
  assert.deepEqual(shown({ mode: 'app' }),
    ['mode', 'app_id', 'app_secret', 'receive_id_type', 'receive_id', 'wiki_space', 'wiki_node', 'wiki_base_url'])
})

test('buildConfig 的 feishu 应用模式带知识库目的地，不再产出 auto_report', () => {
  const cfg = buildChannelConfig('feishu', {
    mode: 'app', app_id: 'cli_x', app_secret: 's',
    auto_report: 'true', wiki_space: '报告库', wiki_node: '', wiki_base_url: '',
  })
  assert.deepEqual(cfg, { mode: 'app', app_id: 'cli_x', app_secret: 's', wiki_space: '报告库' })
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

const imView: IMConfigView = {
  feishu: { enabled: true, app_id: 'cli_1', app_secret_set: true },
  dingtalk: { enabled: false, client_id: 'ding_1', client_secret_set: false },
  telegram: { enabled: true, bot_token_set: true, proxy: 'http://proxy:7890' },
  wecom: {
    enabled: true, corp_id: 'ww_1', agent_id: 42, callback_token_set: true,
    encoding_aes_key_set: false, callback_url: 'https://x/api/im/wecom/callback',
  },
  bindings: { 'telegram:42': 'p1', 'feishu:oc_1': 'p2' },
  status: { feishu: '连接中' },
  projects: [{ id: 'p1', name: '项目一' }, { id: 'p2', name: '项目二' }],
}

test('IM 草稿把已保存凭据换成掩码，未保存的留空；写回时掩码保留、空串清除', () => {
  const draft = imDraftFromView(imView)
  assert.equal(draft.feishu.app_secret, IM_SECRET_MASK)
  assert.equal(draft.dingtalk.client_secret, '')
  assert.equal(draft.telegram.bot_token, IM_SECRET_MASK)
  assert.equal(draft.wecom.callback_token, IM_SECRET_MASK)
  assert.equal(draft.wecom.encoding_aes_key, '')
  assert.deepEqual(draft.bindings, imView.bindings)

  const body = imWriteBody(draft) as Record<string, Record<string, unknown> | Record<string, string>>
  assert.equal((body.feishu as Record<string, unknown>).app_secret, IM_SECRET_MASK)
  assert.equal((body.dingtalk as Record<string, unknown>).client_secret, '')
  assert.equal((body.wecom as Record<string, unknown>).encoding_aes_key, '')
  assert.equal((body.wecom as Record<string, unknown>).agent_id, 42)
  assert.deepEqual(body.bindings, imView.bindings)

  // 用户输入新值或清空时，原样上行；只有掩码是「保留」信号。
  draft.feishu.app_secret = 'new-secret'
  draft.telegram.bot_token = ''
  const changed = imWriteBody(draft) as Record<string, Record<string, unknown>>
  assert.equal(changed.feishu.app_secret, 'new-secret')
  assert.equal(changed.telegram.bot_token, '')
})

test('imChatKey 与服务端 ChatKey 同形，去掉聊天 ID 两端空白', () => {
  assert.equal(imChatKey('feishu', '  oc_1  '), 'feishu:oc_1')
  assert.equal(imChatKey('telegram', '42'), 'telegram:42')
})

// 失败原因：飞书已在通知通道表单配好，IM 面板却要求重填 App ID/Secret；
// 若把服务端的派生值随表单写回，im_bot 会留下旧值，通道改凭据后 IM 不再跟随。
test('飞书来源为通知通道时只提交开关，不回写派生凭据', () => {
  const derived: IMConfigView = {
    ...imView,
    feishu: {
      enabled: true,
      app_id: 'cli_from_channel',
      app_secret_set: true,
      source: 'notify-channel',
      source_channel_id: 'nfeishu01',
      source_channel_name: '飞书安全报告',
    },
  }
  const draft = imDraftFromView(derived)
  assert.equal(draft.feishu.source, 'notify-channel')
  const body = imWriteBody(draft) as Record<string, Record<string, unknown>>
  assert.equal(body.feishu.enabled, true)
  assert.equal('app_id' in body.feishu, false)
  assert.equal('app_secret' in body.feishu, false)
  assert.deepEqual(body.bindings, derived.bindings)
})

test('飞书卡沿用通知通道配置，不重复 App ID 输入且能打开既有通道编辑', () => {
  const panel = readFileSync(new URL('../src/components/ImConfigPanel.tsx', import.meta.url), 'utf8')
  assert.match(panel, /draft\.feishu\.source === 'notify-channel'/)
  assert.match(panel, /source_channel_name/, '卡片应显示来源通道名')
  assert.match(panel, /编辑通道配置/, '卡片应复用通知通道的编辑弹窗')
})

test('IM 面板挂在已合并的通知 tab，四平台与绑定表单都在同一份面板里', () => {
  const notifications = readFileSync(new URL('../src/views/Notifications.tsx', import.meta.url), 'utf8')
  const panel = readFileSync(new URL('../src/components/ImConfigPanel.tsx', import.meta.url), 'utf8')
  assert.match(notifications, /import \{ ImConfigPanel \} from '@\/components\/ImConfigPanel'/)
  assert.match(notifications, /<ImConfigPanel channels=/)
  for (const platform of ['feishu', 'dingtalk', 'telegram', 'wecom']) {
    assert.match(panel, new RegExp(`platform="${platform}"`), `${platform} 不在 IM 面板里`)
  }
  assert.match(panel, /聊天绑定/)
  assert.match(panel, /测试发送/)
  // 掩码口径只在 lib 定义一次，组件不得自造第二套保留值。
  assert.doesNotMatch(panel, /'\*\*\*'/)
})
