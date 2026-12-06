// JEV 经验库的纯函数投影：节点自己的词表到控制台文案。
// mode: off/auto，learning: auto/frozen，status: ready/off/unavailable，
// ClaimType: unspecified/choice/score/noul —— 全部是节点（cyber.jev）的原词。

import type { JevClaim, JevReflex } from './types.ts'

/** 判断类型：Claim 的 type 字段。 */
export function jevClaimTypeLabel(type: string): string {
  switch (type) {
    case 'choice':
      return '单选'
    case 'score':
      return '评分'
    case 'noul':
      return '效用'
    default:
      return '未指定'
  }
}

/** Reflex 的行内状态：归档是它唯一的生命周期标记。 */
export function jevReflexStateLabel(reflex: Pick<JevReflex, 'archived'>): string {
  return reflex.archived ? '已归档' : '在用'
}

/** 库的配置判定徽标：就绪/关闭/模型不可用。 */
export function jevStatusLabel(status: string): { label: string; tone: 'success' | 'muted' | 'warning' } {
  switch (status) {
    case 'ready':
      return { label: '就绪', tone: 'success' }
    case 'off':
      return { label: '已关闭', tone: 'muted' }
    case 'unavailable':
      return { label: '模型不可用', tone: 'warning' }
    default:
      return { label: status || '未知', tone: 'muted' }
  }
}

export function jevModeLabel(mode: string): string {
  return mode === 'auto' ? '接管开' : mode === 'off' ? '接管关' : mode
}

export function jevLearningLabel(learning: string): string {
  return learning === 'auto' ? '学习开' : learning === 'frozen' ? '学习冻结' : learning
}

/** Claim 的一行摘要：判断语境 + 有选项时列出选项。 */
export function jevClaimSummary(claim: Pick<JevClaim, 'context' | 'options'>): string {
  return claim.options?.length ? `${claim.context}（选项：${claim.options.join('、')}）` : claim.context
}

/** Reflex 的一行摘要：到什么情况、决定什么、观察什么。 */
export function jevReflexSummary(reflex: Pick<JevReflex, 'when' | 'decide' | 'observe'>): string {
  return [reflex.when, reflex.decide, reflex.observe].filter(Boolean).join(' → ')
}
