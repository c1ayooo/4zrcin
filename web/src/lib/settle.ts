import { fmtTime } from './format'
import type { Intent } from './types'

/**
 * A completion can come from two places: a run closing on its own result, or a
 * person/commander declaring the direction done on recorded evidence. The row
 * carries the second kind in `done_declared_by`, and every surface that shows
 * 完成 must say which one it was — a declared close is not an executor result.
 */
export function doneDeclaredByLabel(by?: string): string {
  switch (by) {
    case 'commander':
      return 'commander判定完成'
    case 'operator':
      return '操作员判定完成'
    default:
      return by ? '判定完成' : ''
  }
}

/** The same fact in a tight row (roster line, graph list), where the full badge
 *  does not fit: "commander判定" still keeps it apart from a run-produced 完成. */
export function doneDeclaredByShort(by?: string): string {
  switch (by) {
    case 'commander':
      return 'commander判定'
    case 'operator':
      return '操作员判定'
    default:
      return by ? '判定完成' : ''
  }
}

/** Hover text for the badge: the settler's note and exactly which records it
 *  cited, with the claim version each one had at settlement. A changed claim is
 *  named separately; the original judgement is never rewritten. */
export function doneDeclaredDetail(
  done: Pick<
    Intent,
    | 'done_note'
    | 'done_fact_ids'
    | 'done_run_ids'
    | 'done_at'
    | 'done_fact_claims'
    | 'done_receipt_stale'
    | 'done_receipt_changed'
    | 'done_receipt_partial'
  >,
): string {
  const lines: string[] = []
  if (done.done_note) lines.push(`说明：${done.done_note}`)
  if (done.done_fact_ids?.length) {
    const claims = done.done_fact_ids.map((id) => {
      const version = done.done_fact_claims?.[id]
      const part = version ? `断言 v${version}` : '断言版本未知'
      return `${id}（${part}）`
    })
    lines.push(`证据事实：${claims.join('，')}`)
  }
  if (done.done_run_ids?.length) lines.push(`证据运行：${done.done_run_ids.join('，')}`)
  if (done.done_at) lines.push(`判定于 ${fmtTime(done.done_at)}`)
  if (done.done_receipt_stale) {
    lines.push(`依据已变化：${(done.done_receipt_changed ?? []).join('，') || '引用的断言已更新'}；原回执保留，请按 ID 重读后重新确认`)
  } else if (done.done_receipt_partial?.length) {
    const items = done.done_receipt_partial.map((m) => `${m.fact}（${m.reason}）`)
    lines.push(`材料不全：${items.join('，')}；原回执保留，请按 ID 重读后重新确认`)
  } else if (done.done_fact_ids?.length) {
    lines.push('材料完整：引用的断言仍在判定版本，且各自留有可核对的保全摘要；字节完整性按证据页复核')
  }
  return lines.join('\n')
}

/** The three grades a declared completion's material can be in, read from the
 *  same two fields the store derives: a moved/withdrawn claim wins over
 *  incomplete material, because it is the stronger observation. */
export type DoneReceiptGrade = 'intact' | 'partial' | 'broken'

export function doneReceiptGrade(done: Pick<Intent, 'done_receipt_stale' | 'done_receipt_partial'>): DoneReceiptGrade {
  if (done.done_receipt_stale) return 'broken'
  return done.done_receipt_partial?.length ? 'partial' : 'intact'
}

/** The grade as a short label. An intact receipt still says so: "no marker"
 *  would leave the reader guessing whether anyone checked the material. */
export function doneReceiptGradeLabel(
  done: Pick<Intent, 'done_receipt_stale' | 'done_receipt_partial'>,
): string {
  switch (doneReceiptGrade(done)) {
    case 'broken':
      return '缺失或已撤回'
    case 'partial':
      return '材料不全'
    default:
      return '材料完整'
  }
}

/** A short marker for tight rows: the grade unless it is intact. */
export function doneReceiptMarker(
  done: Pick<Intent, 'done_receipt_stale' | 'done_receipt_partial'>,
): string {
  return doneReceiptGrade(done) === 'intact' ? '' : doneReceiptGradeLabel(done)
}
