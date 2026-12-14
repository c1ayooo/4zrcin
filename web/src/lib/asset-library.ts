import type { AssetCoverageState, AssetGroup, AssetMember, AssetCandidate } from './types.ts'

/**
 * 资产库（4zassets）的前端面：类型、覆盖三态与候选行的纯函数。判定都在
 * 服务端（模块的 testedSQL 与复核），这里只做展示映射——码换文案、按钮的
 * 出现条件，不重新推导任何状态。
 */

export type AssetLibraryChip = 'all' | 'tested' | 'untested' | 'outside' | 'candidates'

export const ASSET_LIBRARY_CHIPS: readonly { id: AssetLibraryChip; label: string }[] = [
  { id: 'all', label: '全部' },
  { id: 'tested', label: '已测' },
  { id: 'untested', label: '范围内未测' },
  { id: 'outside', label: '范围外' },
  { id: 'candidates', label: '候选' },
]

/** 覆盖三态 → 状态点语义；范围外的成员不在列表里，只有计数。 */
export function coverageDot(state: AssetCoverageState | undefined): {
  label: string
  tone: 'success' | 'warning' | 'muted'
} | undefined {
  switch (state) {
    case 'tested': return { label: '已测', tone: 'success' }
    case 'untested': return { label: '范围内未测', tone: 'warning' }
    default: return undefined
  }
}

/** 页头 meta：已测 N / 范围内 M（分母不含范围外）。 */
export function coverageMeta(coverage: { tested: number; untested: number; outside: number }): string {
  return `已测 ${coverage.tested} / 范围内 ${coverage.tested + coverage.untested}`
}

export interface CandidateActions {
  canEvaluate: boolean
  canRegister: boolean
  needsConfirm: boolean
  canDrop: boolean
}

/** 候选行的按钮条件，只看机器状态：评估在 pending/evaluated 两态可重发；
 *  登记只在 evaluated；带未处理 review 命中就是待确认（确认登记）；放弃在
 *  未登记前都可用。 */
export function candidateActions(c: AssetCandidate): CandidateActions {
  const evaluated = c.status === 'evaluated'
  const pending = c.status === 'pending'
  const needsConfirm = evaluated && (c.review_hits?.length ?? 0) > 0
  return {
    canEvaluate: pending || evaluated,
    canRegister: evaluated,
    needsConfirm,
    canDrop: pending || evaluated,
  }
}

/** 按当前 Chip 过滤分组树：候选 Chip 切换数据源，其余按状态点筛行。 */
export function groupVisibleUnderChip(chip: AssetLibraryChip, groups: AssetGroup[]): AssetGroup[] {
  if (chip === 'all' || chip === 'candidates') return groups
  return groups
    .map((group) => ({
      ...group,
      children: group.children.filter((child: AssetMember) => child.coverage === chip),
    }))
    .filter((group) => group.asset.coverage === chip || group.children.length > 0)
}

/** 覆盖计数是否真的为零（空库与新项目的空态，不渲染数字 0 的骨架）。 */
export function coverageIsEmpty(coverage: { tested: number; untested: number; outside: number }): boolean {
  return coverage.tested + coverage.untested + coverage.outside === 0
}
