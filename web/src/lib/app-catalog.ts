// 应用目录的接入清单：静态目录 + 每张卡片「配置在哪」的换算。
//
// 卡片自己不承载连接逻辑，只把操作员带到真正存凭据的地方：
// - 办公协作（飞书/钉钉/企业微信）的收发在通知 tab 的「IM 双向助手」，
//   推送通道也在同一 tab；卡片显示该平台 IM 的启用与连接状态。
// - 外部 Agent 没有实例侧账号，它们用的是 scan 节点的 MCP 服务器注册表，
//   卡片只指向 MCP tab，不虚构「读账本」之类的本地端点。
// 这两个换算都是纯函数，便于 node --test 锁住落地位置与坏参数处理。

import type { IMConfigView } from './types'

export type AppKind = 'collab' | 'agent'
export type CollabPlatform = 'feishu' | 'dingtalk' | 'wecom'

export interface AppEntry {
  id: string
  name: string
  kind: AppKind
  desc: string
  capability: string
  glyph: string
  /** 办公协作平台对应的 IM 配置键；外部 Agent 没有独立配置。 */
  platform?: CollabPlatform
}

export const COLLAB_PLATFORMS: readonly CollabPlatform[] = ['feishu', 'dingtalk', 'wecom']

export const COLLAB_APPS: AppEntry[] = [
  {
    id: 'feishu', name: '飞书', kind: 'collab', glyph: '飞', platform: 'feishu',
    capability: '通知推送 · 知识库报告 · IM 对话',
    desc: '群机器人或自建应用推送通知、把报告发布到知识库；绑定群聊后直接对话，助手回复与意图草案回到同一聊天。',
  },
  {
    id: 'dingtalk', name: '钉钉', kind: 'collab', glyph: '钉', platform: 'dingtalk',
    capability: 'Stream 长连接 · 通知推送',
    desc: 'Stream 模式接机器人消息，绑定项目后对话与意图草案回到聊天；通知推送走群机器人 Webhook。',
  },
  {
    id: 'wecom', name: '企业微信', kind: 'collab', glyph: '企', platform: 'wecom',
    capability: '应用回调 · 通知推送',
    desc: '自建应用的回调接收消息，绑定项目后对话与意图草案回到聊天；通知推送走群机器人 Webhook。',
  },
]

const AGENT_DESC = 'MCP 客户端：把实例注册表里的服务器登记到它自己的 MCP 配置，与 scan 节点用同一批工具。'

export const AGENT_APPS: AppEntry[] = [
  'Claude Code', 'Cursor', 'VS Code', 'Codex', 'Python', 'Trae', 'Qwen Code',
  'Kimi Code CLI', 'Windsurf', 'Cline', 'Roo Code', 'Gemini CLI',
].map((name) => ({
  id: name.toLowerCase().replace(/[^a-z0-9]+/g, '-'),
  name, kind: 'agent' as const, glyph: name.slice(0, 1),
  capability: 'MCP · 与 scan 节点共用注册表', desc: AGENT_DESC,
}))

export const ALL_APPS: AppEntry[] = [...COLLAB_APPS, ...AGENT_APPS]

export type AppsTargetTab = 'notifications' | 'mcp'

export interface AppsTarget {
  tab: AppsTargetTab
  platform?: CollabPlatform
}

/** 卡片按钮落到哪个 tab；办公协作再带上平台，通知 tab 据此定位到该平台。 */
export function appTarget(app: AppEntry): AppsTarget {
  return app.kind === 'collab' && app.platform
    ? { tab: 'notifications', platform: app.platform }
    : { tab: 'mcp' }
}

/** 卡片按钮的地址：与页内 tab 同一套 `?view=apps&tab=`，外加 `im=` 定位平台。 */
export function appsHref(app: AppEntry): string {
  const target = appTarget(app)
  const im = target.platform ? `&im=${target.platform}` : ''
  return `/g/?view=apps&tab=${target.tab}${im}`
}

/** `?im=` 只接受办公协作平台；其它值当成「没有指定」，不落到别的平台。 */
export function imFocus(raw: string | null | undefined): CollabPlatform | null {
  return COLLAB_PLATFORMS.includes(raw as CollabPlatform) ? (raw as CollabPlatform) : null
}

export interface ConnectionState {
  label: string
  variant: 'success' | 'info' | 'muted' | 'destructive'
}

/** 办公协作卡的连接状态，口径同 IM 面板：连接中/等待回调=已连接，否则看开关。 */
export function collabState(view: IMConfigView | undefined, platform: CollabPlatform): ConnectionState | null {
  if (!view) return null
  const status = view.status?.[platform] ?? ''
  if (status === '连接中' || status === '等待回调') return { label: '已连接', variant: 'success' }
  if (status === '已断开') return { label: '已断开', variant: 'destructive' }
  return view[platform]?.enabled
    ? { label: '已启用', variant: 'info' }
    : { label: '未启用', variant: 'muted' }
}

/** 外部 Agent 区的小结：注册表里已登记的服务器数；读取失败写成失败而不是 0。 */
export function registrySummary(settings: { mcp_servers?: Record<string, unknown> } | undefined, error?: string): string {
  if (error) return '注册表读取失败'
  if (!settings) return '注册表读取中…'
  const count = Object.keys(settings.mcp_servers ?? {}).length
  return count > 0 ? `注册表 ${count} 个服务器` : '注册表为空'
}
