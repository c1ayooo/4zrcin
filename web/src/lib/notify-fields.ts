// 通知通道的字段表（docs/05-im-notify.md）。
//
// 表驱动与 4zreco 的 channel-fields.ts 同思路：新增一种通道类型（或调整某
// 通道的连接参数）只需要改这个数据文件，页面与请求层不动。secret_keys /
// destination_keys 由服务端下发，这里只描述「表单怎么渲染」。

import type { IMConfigView } from './types'

export interface ChannelFieldDef {
  key: string
  label: string
  type: 'text' | 'password' | 'number' | 'textarea' | 'select'
  placeholder?: string
  hint?: string
  options?: { value: string; label: string }[]
  /** 只在同通道其他字段的当前值满足条件时显示（如飞书的接入方式切换）。 */
  when?: (values: Record<string, string>) => boolean
}

export const CHANNEL_FIELDS: Record<string, ChannelFieldDef[]> = {
  dingtalk: [
    { key: 'webhook', label: 'Webhook 地址', type: 'text', placeholder: 'https://oapi.dingtalk.com/robot/send?access_token=…' },
    { key: 'secret', label: '加签密钥', type: 'password', placeholder: 'SEC…（留空保持不变）', hint: '机器人安全设置选择「加签」时填写' },
  ],
  feishu: [
    {
      key: 'mode', label: '接入方式', type: 'select',
      hint: '群机器人用 Webhook 地址',
      options: [
        { value: 'webhook', label: '群自定义机器人（Webhook）' },
        { value: 'app', label: '自建应用（App ID + Secret）' },
      ],
    },
    { key: 'webhook', label: 'Webhook 地址', type: 'text', placeholder: 'https://open.feishu.cn/open-apis/bot/v2/hook/…', when: (v) => (v.mode ?? 'webhook') !== 'app' },
    { key: 'secret', label: '签名校验密钥', type: 'password', placeholder: '留空表示未启用签名校验', when: (v) => (v.mode ?? 'webhook') !== 'app' },
    { key: 'app_id', label: 'App ID', type: 'text', placeholder: 'cli_…', when: (v) => v.mode === 'app' },
    { key: 'app_secret', label: 'App Secret', type: 'password', placeholder: '编辑时留空表示保持不变', when: (v) => v.mode === 'app' },
    {
      key: 'receive_id_type', label: '接收者 ID 类型', type: 'select', when: (v) => v.mode === 'app',
      options: [
        { value: 'open_id', label: 'open_id（默认）' },
        { value: 'user_id', label: 'user_id' },
        { value: 'union_id', label: 'union_id' },
        { value: 'email', label: 'email' },
        { value: 'chat_id', label: 'chat_id（发到群）' },
      ],
    },
    { key: 'receive_id', label: '接收者 ID', type: 'text', placeholder: '留空=发给自己；群填 oc_…', hint: '要发到群需先把机器人拉进群再填 chat_id', when: (v) => v.mode === 'app' },
    { key: 'wiki_space', label: '知识库名称', type: 'text', placeholder: '应用可见的知识库空间名称', hint: '填写后即作为自动报告的目的地（需先把应用加为空间成员）', when: (v) => v.mode === 'app' },
    { key: 'wiki_node', label: '父节点（可选）', type: 'text', placeholder: '留空写到知识库根', when: (v) => v.mode === 'app' },
    { key: 'wiki_base_url', label: 'Wiki 链接域名（可选）', type: 'text', placeholder: '留空用 feishu.cn 通用链接', when: (v) => v.mode === 'app' },
  ],
  wecom: [
    { key: 'webhook', label: 'Webhook 地址', type: 'text', placeholder: 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=…' },
  ],
  webhook: [
    { key: 'url', label: '目标 URL', type: 'text', placeholder: 'https://…' },
    {
      key: 'method', label: 'HTTP 方法', type: 'select',
      options: [
        { value: 'POST', label: 'POST（默认）' },
        { value: 'GET', label: 'GET' },
        { value: 'PUT', label: 'PUT' },
        { value: 'PATCH', label: 'PATCH' },
      ],
    },
    { key: 'content_type', label: 'Content-Type', type: 'text', placeholder: 'application/json' },
    { key: 'headers', label: '自定义请求头', type: 'textarea', placeholder: 'Authorization: Bearer …\nX-Token: …', hint: '每行一条「Key: Value」' },
    { key: 'body_template', label: '请求体模板', type: 'textarea', placeholder: '{"title": {{json .Title}}, …}', hint: 'Go template；留空用默认模板。{{json .X}} 会做 JSON 转义' },
  ],
  telegram: [
    { key: 'bot_token', label: 'Bot Token', type: 'password', placeholder: '123456:ABC-DEF…' },
    { key: 'chat_id', label: 'Chat ID', type: 'text', placeholder: '群组 -100… 或个人数字 id' },
    { key: 'base_url', label: 'API 地址', type: 'text', placeholder: '默认 https://api.telegram.org（可填代理）' },
  ],
  email: [
    { key: 'host', label: 'SMTP 主机', type: 'text', placeholder: 'smtp.example.com' },
    { key: 'port', label: '端口', type: 'number', placeholder: '465 / 587' },
    {
      key: 'tls', label: 'TLS', type: 'select',
      options: [
        { value: 'false', label: 'STARTTLS（587 常用）' },
        { value: 'true', label: '隐式 TLS（465 常用）' },
      ],
    },
    { key: 'username', label: '用户名', type: 'text' },
    { key: 'password', label: '密码 / 授权码', type: 'password' },
    { key: 'from', label: '发件人', type: 'text', placeholder: 'noreply@example.com' },
    { key: 'to', label: '收件人', type: 'textarea', placeholder: 'a@example.com, b@example.com', hint: '多个收件人用逗号或换行分隔' },
  ],
}

/** 级别门槛选项；空=不限。门槛只作用于携带级别的漏洞事件。 */
export const SEVERITY_OPTIONS = [
  { value: '', label: '不限' },
  { value: 'low', label: '低危及以上' },
  { value: 'medium', label: '中危及以上' },
  { value: 'high', label: '高危及以上' },
  { value: 'critical', label: '仅严重' },
]

/** 把表单字符串转成后端布尔口径的字段（TLS）。自动报告开关已移到项目清单
 *  （报告页），通知表单不再产出 auto_report。 */
const BOOL_KEYS = new Set(['tls'])

/** 按通道字段表把表单字符串转成后端期望的 config 形状：email 的收件人与
 *  TLS、webhook 的自定义头是表单口径到存储口径的换算点。 */
export function buildChannelConfig(kind: string, values: Record<string, string>): Record<string, unknown> {
  const defs = CHANNEL_FIELDS[kind] ?? []
  const out: Record<string, unknown> = {}
  for (const def of defs) {
    const v = values[def.key]
    if (def.key === 'to') {
      const list = parseRecipients(v ?? '')
      if (list.length > 0) out.to = list
      continue
    }
    if (def.key === 'headers') {
      const headers = parseHeaderLines(v ?? '')
      if (Object.keys(headers).length > 0) out.headers = headers
      continue
    }
    if (v === undefined || v === '') continue
    if (BOOL_KEYS.has(def.key)) {
      out[def.key] = v === 'true'
      continue
    }
    if (def.type === 'number') {
      const n = Number(v)
      if (Number.isFinite(n) && n > 0) out[def.key] = n
      continue
    }
    out[def.key] = v
  }
  return out
}

/** 把多行文本框内容解析成 webhook 的自定义头。 */
export function parseHeaderLines(raw: string): Record<string, string> {
  const out: Record<string, string> = {}
  for (const line of (raw ?? '').split(/\r?\n/)) {
    const i = line.indexOf(':')
    if (i <= 0) continue
    const k = line.slice(0, i).trim()
    const v = line.slice(i + 1).trim()
    if (k) out[k] = v
  }
  return out
}

/** 把自定义头渲染回多行文本。 */
export function formatHeaderLines(headers: Record<string, unknown> | undefined): string {
  if (!headers || typeof headers !== 'object') return ''
  return Object.entries(headers)
    .map(([k, v]) => `${k}: ${String(v ?? '')}`)
    .join('\n')
}

/** 把收件人文本解析成后端要求的字符串数组。 */
export function parseRecipients(raw: string): string[] {
  return (raw ?? '')
    .split(/[\r\n,，;；]/)
    .map((s) => s.trim())
    .filter(Boolean)
}

/** 把收件人数组渲染回文本框内容。 */
export function formatRecipients(v: unknown): string {
  if (Array.isArray(v)) return v.join(', ')
  return typeof v === 'string' ? v : ''
}

// ---- IM 双向网关表单（internal/imhub/config.go 的掩码口径）----
//
// 服务端回显的凭据只有 *_set 布尔；表单里已设置的凭据显示掩码。掩码原样回传
// 表示保留原值，空串表示清除，其它字符串表示替换——这段换算单独放在 lib 里，
// 便于用 node --test 锁住语义，也避免每个平台各写一份。

export const IM_SECRET_MASK = '***'

export interface IMDraft {
  feishu: { enabled: boolean; app_id: string; app_secret: string; source: 'notify-channel' | 'im_bot' | 'none' }
  dingtalk: { enabled: boolean; client_id: string; client_secret: string }
  telegram: { enabled: boolean; bot_token: string; proxy: string }
  wecom: {
    enabled: boolean; corp_id: string; corp_secret: string; agent_id: number
    callback_token: string; encoding_aes_key: string
  }
  /** `platform:chat_id` → 项目 id；整份替换。 */
  bindings: Record<string, string>
}

function imSecret(set: boolean | undefined): string {
  return set ? IM_SECRET_MASK : ''
}

/** 服务端回显 → 可编辑草稿；凭据一律以掩码占位，value 不来自明文。 */
export function imDraftFromView(view: IMConfigView): IMDraft {
  return {
    feishu: {
      enabled: Boolean(view.feishu?.enabled),
      app_id: view.feishu?.app_id ?? '',
      app_secret: imSecret(view.feishu?.app_secret_set),
      source: view.feishu?.source ?? 'im_bot',
    },
    dingtalk: {
      enabled: Boolean(view.dingtalk?.enabled),
      client_id: view.dingtalk?.client_id ?? '',
      client_secret: imSecret(view.dingtalk?.client_secret_set),
    },
    telegram: {
      enabled: Boolean(view.telegram?.enabled),
      bot_token: imSecret(view.telegram?.bot_token_set),
      proxy: view.telegram?.proxy ?? '',
    },
    wecom: {
      enabled: Boolean(view.wecom?.enabled),
      corp_id: view.wecom?.corp_id ?? '',
      corp_secret: imSecret(view.wecom?.corp_secret_set),
      agent_id: view.wecom?.agent_id ?? 0,
      callback_token: imSecret(view.wecom?.callback_token_set),
      encoding_aes_key: imSecret(view.wecom?.encoding_aes_key_set),
    },
    bindings: { ...(view.bindings ?? {}) },
  }
}

/** 草稿 → PUT body。带上全部字段让 masked 值显式表达「保留」，空值表达「清除」。 */
export function imWriteBody(draft: IMDraft): Record<string, unknown> {
  const feishu: Record<string, unknown> = { enabled: draft.feishu.enabled }
  // 来源为通知通道时 app_id/app_secret 是服务端的派生值；随表单回写会让
  // im_bot 留下旧值，通知通道日后改凭据 IM 却不再跟着变。只提交开关。
  if (draft.feishu.source !== 'notify-channel') {
    feishu.app_id = draft.feishu.app_id
    feishu.app_secret = draft.feishu.app_secret
  }
  return {
    feishu,
    dingtalk: {
      enabled: draft.dingtalk.enabled, client_id: draft.dingtalk.client_id,
      client_secret: draft.dingtalk.client_secret,
    },
    telegram: {
      enabled: draft.telegram.enabled, bot_token: draft.telegram.bot_token, proxy: draft.telegram.proxy,
    },
    wecom: {
      enabled: draft.wecom.enabled, corp_id: draft.wecom.corp_id, corp_secret: draft.wecom.corp_secret,
      agent_id: draft.wecom.agent_id, callback_token: draft.wecom.callback_token,
      encoding_aes_key: draft.wecom.encoding_aes_key,
    },
    bindings: { ...draft.bindings },
  }
}

/** 一个聊天固定绑定一个项目，键与服务端 ChatKey 一致。 */
export function imChatKey(platform: string, chat: string): string {
  return `${platform}:${chat.trim()}`
}
