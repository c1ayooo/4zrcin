// Tool-approval (guardrail/JEV) presentation helpers.
//
// The server relays the host's questions; this module only turns the read
// projection into operator language. It deliberately keeps "unavailable" and
// "never checked" out of the error vocabulary: no guardrail configured is a
// configuration state, not a failure the operator has to fix in this pane.

import type {
  GuardrailPendingItem,
  GuardrailResolveResult,
} from './types.ts'

export type GuardrailStateTone = 'success' | 'warning' | 'muted' | 'info' | 'outline'

/** Short state label for a badge. Availability with a zero count is valid. */
export function guardrailStateLabel(state: string | undefined, count = 0): string {
  switch (state) {
    case 'available':
      return count > 0 ? `${count} 项待审批` : '已查询，暂无待审批'
    case 'unavailable':
      // The reason below says whether it is "no JEV", "session ended" or "host
      // down"; the label stays one word so the badge does not become a paragraph.
      // One vocabulary across the rail badge and this card: 不可用 means asked and
      // got no usable answer, which is not the same as 「没有待审批」.
      return '不可用'
    case 'never_checked':
    case '':
    case undefined:
      return '未查询'
    default:
      return state
  }
}

/** The reason line under the state. Falls back to what the state means. */
export function guardrailStateReason(
  summary: { state?: string; reason?: string } | undefined,
): string {
  if (summary?.reason?.trim()) return summary.reason.trim()
  switch (summary?.state) {
    case 'available':
      return '已读取宿主的待审批清单。'
    case 'unavailable':
      return '宿主没有启用工具审批（guardrail/JEV），或当前没有可读取的会话。'
    case 'never_checked':
    case undefined:
      return '还没有读取过工具审批；展开或刷新后会向宿主查询一次。'
    default:
      return ''
  }
}

/** Badge variant for the state: never red — this is not a failed request. */
export function guardrailStateVariant(
  state: string | undefined,
  count = 0,
): 'success' | 'warning' | 'muted' | 'info' | 'outline' {
  switch (state) {
    case 'available':
      return count > 0 ? 'warning' : 'success'
    case 'unavailable':
      return 'muted'
    case 'never_checked':
    case '':
    case undefined:
      return 'outline'
    default:
      return 'info'
  }
}

/** A pending row's human title: the tool name, else its kind, else unknown. */
export function guardrailItemTitle(item: GuardrailPendingItem): string {
  return item.tool?.trim() || item.kind?.trim() || '未命名工具调用'
}

/**
 * The arguments, rendered for reading. The server relays valid provider JSON
 * verbatim and clips undecodable bytes into arguments_text; both shapes are
 * shown as text and clipped again so one huge payload cannot own the panel.
 */
export function guardrailArgumentsText(item: GuardrailPendingItem, limit = 1200): string {
  let text = ''
  if (item.arguments !== undefined && item.arguments !== null) {
    try {
      text = JSON.stringify(item.arguments, null, 2)
    } catch {
      text = String(item.arguments)
    }
  } else if (item.arguments_text?.trim()) {
    text = item.arguments_text.trim()
  }
  if (!text.trim()) return '（无参数）'
  return text.length > limit ? `${text.slice(0, limit)}…` : text
}

/**
 * The expiry the operator must beat. `known: false` means the host sent no
 * deadline (nothing to count down); an invalid date is reported as unknown, not
 * as "expired", because that would claim the host refused it.
 */
export function guardrailExpiry(
  expiresAt: string | undefined,
  now = Date.now(),
): { label: string; expired: boolean; known: boolean } {
  if (!expiresAt) return { label: '无到期时间', expired: false, known: false }
  const at = Date.parse(expiresAt)
  if (!Number.isFinite(at)) return { label: '到期时间无效', expired: false, known: false }
  const remaining = at - now
  if (remaining <= 0) return { label: '已过期', expired: true, known: true }
  const seconds = Math.ceil(remaining / 1000)
  if (seconds < 60) return { label: `剩余 ${seconds}s`, expired: false, known: true }
  const minutes = Math.ceil(remaining / 60_000)
  if (minutes < 60) return { label: `剩余 ${minutes} 分钟`, expired: false, known: true }
  return { label: `剩余 ${Math.ceil(remaining / 3_600_000)} 小时`, expired: false, known: true }
}

/** One row's stable key: operation id is unique within a session. */
export function guardrailItemKey(item: GuardrailPendingItem): string {
  return `${item.session_id}/${item.operation_id}`
}

/**
 * Feedback after POST /api/guardrail/resolve. A 409 "failed"/"unavailable" is a
 * host answer with its own reason: it must be shown, not folded into a generic
 * transport error.
 */
export function guardrailResolveNotice(result: GuardrailResolveResult): {
  tone: 'success' | 'warning' | 'destructive'
  text: string
} {
  const action = result.approve ? '批准' : '拒绝'
  switch (result.state) {
    case 'resolved':
      return { tone: 'success', text: `已${action}该工具调用。宿主已解除拦截，会话会继续本轮。` }
    case 'failed':
      return {
        tone: 'warning',
        text: `宿主没有接受这次${action}：${result.reason?.trim() || '可能已过期或已由别处处理'}`,
      }
    case 'unavailable':
      return { tone: 'warning', text: `工具审批暂不可用：${result.reason?.trim() || '宿主或 guardrail 命名空间不可达'}` }
    default:
      return { tone: 'warning', text: `审批结果未确认（state=${result.state}）${result.reason ? `：${result.reason}` : ''}` }
  }
}

/** Session id shortened for a dense row, with the full id in the title. */
export function guardrailSessionShort(sessionID: string): string {
  return sessionID.length > 12 ? `${sessionID.slice(0, 12)}…` : sessionID
}
