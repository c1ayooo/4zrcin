// LLM 账号链的纯函数：分组、状态判定、写体构造。组件（LlmRouteSwitcher、
// AccountManagerDialog）只做渲染与请求，全部决策在这里——可独立测试。
//
// 链的一条不变量由服务端校验：同一连接的号在 keys 数组里必须连续。这里的
// 移动/增删只产出保持连续性的写体；服务端仍是唯一裁判（400 原样上屏）。
import type { LlmRouteConnection, LlmRouteKey, LlmRouteView, LlmRouteWrite } from './types.ts'

export interface RouteKeyRow {
  key: LlmRouteKey
  /** current | standby | cooldown | disabled；pinned 但冷却按 cooldown 显示 */
  state: 'current' | 'standby' | 'cooldown' | 'disabled'
  /** 冷却截止的展示文案（HH:MM）；非冷却为空 */
  cooldownLabel: string
  /** 该号的最近错误（tracker），列表行 title 用 */
  lastError: string
  /** 操作员手动指定：'' | 'manual'（手动）| 'strict'（严格钉住）。与 state 正交——
   *  当前号同时被手动指定时两个徽章都显示。 */
  pin: '' | 'manual' | 'strict'
}

export interface RouteGroup {
  connection: LlmRouteConnection
  rows: RouteKeyRow[]
  /** 该组内可用号数（未停用且连接未停用） */
  usable: number
}

/** 连接是否可用：自身未停用。号可用的另一半天在 keyUsable。 */
export function connectionUsable(c: LlmRouteConnection): boolean {
  return !c.disabled
}

function keyUsable(view: LlmRouteView, k: LlmRouteKey): boolean {
  if (k.disabled) return false
  const c = view.connections.find((item) => item.id === k.connection_id)
  return Boolean(c && !c.disabled)
}

function cooldownUntil(view: LlmRouteView, id: string): Date | null {
  const st = view.run.tracker?.[id]
  if (!st?.cooldown_until) return null
  const t = new Date(st.cooldown_until)
  return Number.isNaN(t.getTime()) || t.getTime() <= Date.now() ? null : t
}

function hhmm(t: Date): string {
  return `${String(t.getHours()).padStart(2, '0')}:${String(t.getMinutes()).padStart(2, '0')}`
}

/** 一个号在链上的角色。手动指定（pinned）优先于冷却显示：它仍然是操作员的意图。 */
export function keyRow(view: LlmRouteView, k: LlmRouteKey): RouteKeyRow {
  const current = view.current.key_id === k.id
  const cooling = cooldownUntil(view, k.id)
  let state: RouteKeyRow['state'] = 'standby'
  if (k.disabled || !connectionUsable(view.connections.find((c) => c.id === k.connection_id) ?? { id: '', label: '', base_url: '', model: '' } as LlmRouteConnection)) {
    state = 'disabled'
  } else if (current) {
    state = 'current'
  } else if (cooling) {
    state = 'cooldown'
  }
  return {
    key: k,
    state,
    cooldownLabel: cooling ? hhmm(cooling) : '',
    lastError: view.run.tracker?.[k.id]?.last_error ?? '',
    pin: view.pinned === k.id ? (view.strict_pin ? 'strict' : 'manual') : '',
  }
}

/** 按连接分组、保持链序。同一连接的号在链上连续（服务端校验），组内即链内顺序。 */
export function routeGroups(view: LlmRouteView): RouteGroup[] {
  const out: RouteGroup[] = []
  for (const k of view.keys) {
    const last = out[out.length - 1]
    if (last && last.connection.id === k.connection_id) {
      last.rows.push(keyRow(view, k))
    } else {
      const connection = view.connections.find((c) => c.id === k.connection_id) ?? {
        id: k.connection_id, label: k.connection_id, base_url: '', model: '',
      }
      out.push({ connection, rows: [keyRow(view, k)], usable: 0 })
    }
  }
  for (const g of out) {
    g.usable = g.rows.filter((r) => r.state !== 'disabled').length
  }
  return out
}

/** 可用号总数（页头 +N 与「是否渲染入口」都读它）。 */
export function usableCount(view: LlmRouteView): number {
  return view.keys.filter((k) => keyRow(view, k).state !== 'disabled').length
}

/** 写体基座：读面整体回传，secret 一律留空（保留已存值）。 */
export function writeBody(view: LlmRouteView, patch: { pinned?: string; strict_pin?: boolean }): LlmRouteWrite {
  return {
    connections: view.connections.map((c) => ({ ...c })),
    keys: view.keys.map((k) => ({
      id: k.id, connection_id: k.connection_id, label: k.label, disabled: k.disabled,
    })),
    pinned: patch.pinned ?? view.pinned ?? '',
    strict_pin: patch.strict_pin ?? view.strict_pin ?? false,
  }
}

export function pinBody(view: LlmRouteView, keyID: string): LlmRouteWrite {
  return writeBody(view, { pinned: keyID })
}

/** 恢复自动：清掉手动指定（严格钉住随之失效）。 */
export function autoBody(view: LlmRouteView): LlmRouteWrite {
  return writeBody(view, { pinned: '', strict_pin: false })
}

/** 开/关严格钉住：只在手动指定时有意义（服务端校验 pinned 非空）。 */
export function strictBody(view: LlmRouteView, on: boolean): LlmRouteWrite {
  return writeBody(view, { pinned: view.pinned ?? '', strict_pin: on })
}

/** 组内上移/下移：交换 keys 数组里的相邻两项（同连接连续性天然保持）。 */
export function moveKey(view: LlmRouteView, keyID: string, dir: -1 | 1): LlmRouteWrite {
  const keys = view.keys.map((k) => ({ ...k }))
  const i = keys.findIndex((k) => k.id === keyID)
  const j = i + dir
  if (i >= 0 && j >= 0 && j < keys.length && keys[i].connection_id === keys[j].connection_id) {
    ;[keys[i], keys[j]] = [keys[j], keys[i]]
  }
  return { connections: view.connections.map((c) => ({ ...c })), keys, pinned: view.pinned ?? '', strict_pin: view.strict_pin ?? false }
}

/** 停用/恢复：只翻转该号，其余原样。 */
export function toggleKey(view: LlmRouteView, keyID: string, disabled: boolean): LlmRouteWrite {
  const keys = view.keys.map((k) => (k.id === keyID ? { ...k, disabled } : { ...k }))
  // 停用被指定的号时服务端会清 pinned；写体同步带上，避免一次多余的往返。
  const clearing = view.pinned === keyID && disabled
  return {
    connections: view.connections.map((c) => ({ ...c })),
    keys,
    pinned: clearing ? '' : view.pinned ?? '',
    // strict_pin 必须配 pinned（服务端校验）：pinned 被清时严格钉住一并失效。
    strict_pin: clearing ? false : view.strict_pin ?? false,
  }
}

/** 追加一个号：挂在它所属连接的块尾（连续性）；新号必须带 secret。 */
export function appendKey(
  view: LlmRouteView,
  entry: { connectionId: string; label: string; apiKey: string },
  avoid?: ReadonlySet<string>,
): LlmRouteWrite {
  const id = nextKeyID(view, avoid)
  const keys: LlmRouteWrite['keys'] = view.keys.map((k) => ({
    id: k.id, connection_id: k.connection_id, label: k.label, disabled: k.disabled,
  }))
  let at = keys.length
  for (let i = keys.length - 1; i >= 0; i--) {
    if (keys[i].connection_id === entry.connectionId) {
      at = i + 1
      break
    }
  }
  keys.splice(at, 0, { id, connection_id: entry.connectionId, label: entry.label, ...(entry.apiKey ? { api_key: entry.apiKey } : {}) })
  return { connections: view.connections.map((c) => ({ ...c })), keys, pinned: view.pinned ?? '', strict_pin: view.strict_pin ?? false }
}

/** 新号 id：k + 十进制序号，避开已占用与历史上出现过的（删除不复用）。 */
export function nextKeyID(view: LlmRouteView, avoid?: ReadonlySet<string>): string {
  let n = view.keys.length + 1
  const taken = new Set(view.keys.map((k) => k.id))
  while (taken.has(`k${n}`) || avoid?.has(`k${n}`)) n++
  return `k${n}`
}

/** 删除一个号（管理弹窗用）：新连接在弹窗草稿里，这里只处理已保存的文档。 */
export function removeKey(view: LlmRouteView, keyID: string): LlmRouteWrite {
  const keys = view.keys.filter((k) => k.id !== keyID)
  const clearing = view.pinned === keyID
  return {
    connections: view.connections.map((c) => ({ ...c })),
    keys,
    pinned: clearing ? '' : view.pinned ?? '',
    strict_pin: clearing ? false : view.strict_pin ?? false,
  }
}

/** 删除一条模型记录（一个家及其全部号）：剩余记录顺序不变。删除最后一条
 *  记录会得到空链，服务端校验拒绝（路由至少一个号），错误原样上屏。 */
export function removeConnection(view: LlmRouteView, connectionID: string): LlmRouteWrite {
  const keys = view.keys.filter((k) => k.connection_id !== connectionID)
  const connections = view.connections.filter((c) => c.id !== connectionID)
  const clearing = view.keys.some((k) => k.connection_id === connectionID && k.id === view.pinned)
  return { connections, keys, pinned: clearing ? '' : view.pinned ?? '', strict_pin: clearing ? false : view.strict_pin ?? false }
}

/** 追加一条连接 + 它的第一个号（设置卡与页头面板共用）。 */
export function appendConnection(
  view: LlmRouteView,
  entry: {
    label: string
    baseURL: string
    provider: string
    model: string
    contextWindow?: number
    maxTokens?: number
    keyLabel: string
    apiKey: string
  },
  avoid?: ReadonlySet<string>,
): LlmRouteWrite {
  const id = nextConnectionID(view, avoid)
  const keyID = nextKeyID(view, avoid)
  return {
    connections: [
      ...view.connections.map((c) => ({ ...c })),
      {
        id,
        label: entry.label,
        base_url: entry.baseURL,
        provider: entry.provider,
        model: entry.model,
        ...(entry.contextWindow !== undefined ? { context_window: entry.contextWindow } : {}),
        ...(entry.maxTokens !== undefined ? { max_tokens: entry.maxTokens } : {}),
      },
    ],
    keys: [
      ...view.keys.map((k) => ({ id: k.id, connection_id: k.connection_id, label: k.label, disabled: k.disabled })),
      { id: keyID, connection_id: id, label: entry.keyLabel, api_key: entry.apiKey },
    ],
    pinned: view.pinned ?? '',
    strict_pin: view.strict_pin ?? false,
  }
}

function nextConnectionID(view: LlmRouteView, avoid?: ReadonlySet<string>): string {
  let n = view.connections.length + 1
  const taken = new Set(view.connections.map((c) => c.id))
  while (taken.has(`conn-${n}`) || avoid?.has(`conn-${n}`)) n++
  return `conn-${n}`
}

/** 修改一个号：备注；Key 留空 = 保留已存值（写体不带 api_key 字段）。 */
export function updateKeyBody(
  view: LlmRouteView,
  keyID: string,
  patch: { label?: string; apiKey?: string },
): LlmRouteWrite {
  const keys = view.keys.map((k) => {
    if (k.id !== keyID) return { id: k.id, connection_id: k.connection_id, label: k.label, disabled: k.disabled }
    return {
      id: k.id,
      connection_id: k.connection_id,
      label: patch.label?.trim() ? patch.label.trim() : k.label,
      ...(patch.apiKey?.trim() ? { api_key: patch.apiKey.trim() } : {}),
      disabled: k.disabled,
    }
  })
  return { connections: view.connections.map((c) => ({ ...c })), keys, pinned: view.pinned ?? '', strict_pin: view.strict_pin ?? false }
}

/** 修改一家的连接字段：对它名下所有号生效（号行不变）。数值缺省 = 不带该字段。 */
export function updateConnectionBody(
  view: LlmRouteView,
  connectionID: string,
  patch: { label?: string; baseURL?: string; provider?: string; model?: string; contextWindow?: number; maxTokens?: number },
): LlmRouteWrite {
  const connections = view.connections.map((c) => {
    if (c.id !== connectionID) return { ...c }
    return {
      ...c,
      label: patch.label?.trim() || c.label,
      base_url: patch.baseURL?.trim() || c.base_url,
      provider: patch.provider !== undefined ? patch.provider.trim() : c.provider,
      model: patch.model?.trim() || c.model,
      ...(patch.contextWindow !== undefined ? { context_window: patch.contextWindow } : {}),
      ...(patch.maxTokens !== undefined ? { max_tokens: patch.maxTokens } : {}),
    }
  })
  return { connections, keys: view.keys.map((k) => ({ id: k.id, connection_id: k.connection_id, label: k.label, disabled: k.disabled })), pinned: view.pinned ?? '', strict_pin: view.strict_pin ?? false }
}

/** 链的起始态：还没有任何记录时，把草稿（预填自 GET /api/settings，可改）
 *  作为第一条记录写进文档。keys[0] 不带 api_key——服务端让它继承当前生效的
 *  Key；apiKey 显式给出时（操作员填了自己的 Key）原样带上。 */
export function startView(
  settings: {
    base_url: string
    model: string
    provider?: string
    context_window?: number
    max_tokens?: number
    configured: boolean
  },
  keyLabel = '主号',
  connectionLabel = '默认',
  apiKey?: string,
): LlmRouteView {
  return {
    connections: [{
      id: 'conn-1',
      label: connectionLabel,
      base_url: settings.base_url,
      provider: settings.provider,
      model: settings.model,
      ...(settings.context_window !== undefined ? { context_window: settings.context_window } : {}),
      ...(settings.max_tokens !== undefined ? { max_tokens: settings.max_tokens } : {}),
    }],
    keys: [{ id: 'k1', connection_id: 'conn-1', label: keyLabel, hint: '', ...(apiKey ? { api_key: apiKey } : {}) }],
    run: {},
    managed: false,
    current: { configured: settings.configured },
  }
}

/** 当前生效连接不在链上（休眠，或前提不满足时宿主仍跑着旧连接）：有连接
 *  信息、但 current.key_id 对不上任何链上号。设置卡据此展示它的真实配置。 */
export function offChainCurrent(view: LlmRouteView): boolean {
  const onChain = view.keys.some((k) => k.id === view.current.key_id)
  return !onChain && Boolean(view.current.base_url || view.current.model)
}

/** 卡片顶部只读行的文案：当前生效「备注 · 家 · 模型」。current.key_id 不在
 *  链上（尚未接管或刚被清空）时退回 GET 里的 current 字段。 */
export function currentLine(view: LlmRouteView): string {
  const key = view.keys.find((k) => k.id === view.current.key_id)
  if (key) {
    const conn = view.connections.find((c) => c.id === key.connection_id)
    return [key.label, conn?.label ?? key.connection_id, conn?.model ?? view.current.model ?? '']
      .filter(Boolean)
      .join(' · ')
  }
  if (view.current.label || view.current.model || view.current.base_url) {
    return [view.current.label, view.current.model].filter(Boolean).join(' · ')
  }
  return '未接管'
}

/** 页头入口的出现条件：只要有账号链（至少一把 Key）就显示——只有一把时，
 *  面板里能做的是停用与「添加号」。没有链的部署，页头与从前逐字节一致。
 *  （空链的 null 数组已在接口层归一成空数组。） */
export function hasChain(view: Pick<LlmRouteView, 'keys'> | null | undefined): boolean {
  return (view?.keys?.length ?? 0) > 0
}

/** 页头触发器的文案：当前号名 + 备用数。 */
export function triggerLabel(view: LlmRouteView): string {
  const label = view.current.label || view.current.key_id || ''
  const spare = usableCount(view) - 1
  return spare > 0 ? `${label} +${spare}` : label
}

/** 深链：页头面板的「添加供应商」跳 /g/?view=settings&tab=model&add=supplier，
 *  设置卡挂载时读它决定要不要自动打开对话框。只认 add=supplier；消费方打开
 *  后用 replaceState 把参数摘掉，刷新不再弹出。 */
export function wantsAddSupplier(search: string): boolean {
  return new URLSearchParams(search).get('add') === 'supplier'
}

