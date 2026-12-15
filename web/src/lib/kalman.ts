import type { Fact, PremiseFlip, PremiseNote, Run, SettleRecord, SettledFactClaim } from './types.ts'
import { runStatusLabel, statusLabel } from './format.ts'

// 卡尔曼支线的控制台读面：运行行的结束类别与结算记录、运行完成意图的溯源。
// 这里只把接口已经给出的记录翻译成界面文字——结束类别与结算记录都是读时/结算
// 时已经定死的记录，这里不重算任何账本判断；缺结算记录的旧行如实说「没有记录」，
// 不冒充零产出。词汇用账本既有说法（事实、线索、前提、运行）。

/** The run's outcome category. `outcome_category` rides the runs list wrapper;
 *  where a row reaches the view unwrapped, the same read-time rule derives it
 *  from the status and the settlement record. No record → no category. */
export function outcomeCategory(run: Pick<Run, 'status' | 'settle' | 'outcome_category'>): string {
  if (run.outcome_category !== undefined) return run.outcome_category
  const settle = run.settle
  if (!settle) return ''
  switch (run.status) {
    case 'canceled':
      return 'canceled'
    case 'done':
      return hasOutput(settle) ? 'completed_with_output' : 'completed_silent'
    case 'failed':
      return hasOutput(settle) ? 'failed_with_output' : 'failed_silent'
    default:
      return ''
  }
}

/** The one "did anything land" judgement the category shares: any fact of this
 *  run in the ledger, notes (线索) included. */
function hasOutput(settle: SettleRecord): boolean {
  return settle.facts > 0 || settle.notes > 0
}

/** The category in words the console already uses: the status word it shows
 *  everywhere, plus the output half the settlement adds. Empty for no category. */
export function outcomeLabel(category?: string): string {
  switch (category) {
    case 'completed_with_output':
      return '已完成 · 有产出'
    case 'completed_silent':
      return '已完成 · 无产出'
    case 'failed_with_output':
      return '失败 · 有产出'
    case 'failed_silent':
      return '失败 · 无产出'
    case 'canceled':
      return '已取消'
    default:
      return ''
  }
}

/** The mark's semantic class. 失败但有产出 is the one thing this branch exists
 *  to make visible: harness said failed, the ledger has output — warning, not
 *  the plain failure red. Canceled keeps the detail panel's existing treatment. */
export function outcomeClass(category?: string): string {
  switch (category) {
    case 'completed_with_output':
      return 'text-success'
    case 'completed_silent':
    case 'failed_with_output':
      return 'text-warning'
    case 'failed_silent':
    case 'canceled':
      return 'text-destructive'
    default:
      return 'text-ink-3'
  }
}

/** The end-state mark for a run row (session list) or the run detail's status
 *  bar. A running run has none yet; an old row without a settlement record
 *  falls back to its plain status word — never a fabricated output claim. */
export function runOutcomeMark(
  run: Pick<Run, 'status' | 'settle' | 'outcome_category' | 'cancel_cause'>,
): { label: string; cls: string } | undefined {
  if (run.status === 'running') return undefined
  const category = outcomeCategory(run)
  if (!category) {
    return {
      label: runStatusLabel(run),
      cls: run.status === 'failed' || run.status === 'canceled' ? 'text-destructive' : 'text-ink-3',
    }
  }
  return { label: outcomeLabel(category), cls: outcomeClass(category) }
}

/** The settlement record as one counts line for the run detail. No record reads
 *  「没有记录」 — absence, not zeros. 前提已变 follows the frontier marker's
 *  established wording; the gain's four categories are named by what they count
 *  (事实/能力/访问/覆盖), the word 增益 itself stays out of the interface. */
export function settleLine(settle?: SettleRecord): string {
  if (!settle) return '没有记录'
  const head = [`事实 ${settle.facts}`, `线索 ${settle.notes}`, `证据可校验 ${settle.verified_evidence}`]
  if (settle.missing_evidence > 0) head.push(`缺原件 ${settle.missing_evidence}`)
  const gain = [
    `事实 ${settle.gain.facts}`,
    `能力 ${settle.gain.capabilities}`,
    `访问 ${settle.gain.access}`,
    `覆盖 ${settle.gain.coverage}`,
  ]
  const parts = [`${head.join(' · ')} ｜ 新增 ${gain.join(' · ')}`]
  if ((settle.premise_drift?.length ?? 0) > 0) parts.push(`前提已变 ${settle.premise_drift?.length}`)
  return parts.join(' ｜ ')
}

/** The silent category as the completion annotation (user story 23): a run
 *  closed the direction but nothing in the ledger backs it. */
export const SILENT_COMPLETION_LABEL = '完成但无产出依据'

/** One provenance entry's mark. `changed` is the server's comparison; the
 *  intent's fact page only refines the word into 更正/撤回. A changed id the
 *  page cannot show (truncated) reads 已变化 — an absent page row must not be
 *  presented as an absent ledger row. '' for an entry the server did not flag. */
export function provenanceMark(
  claim: SettledFactClaim,
  changed: readonly string[],
  fact?: Fact,
): string {
  if (!changed.includes(claim.fact_id)) return ''
  if (!fact) return '已变化'
  if (fact.withdrawn) return '已撤回'
  if ((fact.claim_version ?? 0) !== claim.claim_version) return '已更正'
  return '已变化'
}

// 卡尔曼工单 08：待派发意图行的前提标注、共享现场的翻转清单与决策轮序列。
// 这里只把接口已经算好的读时标注翻译成界面文字——观察次数、一致、否定、年龄、
// 更正、核验与复测都是账本既有记录，不合成分数、不重算归属。单次观察永远
// 不读成「已确认/已核验」；「一致」只表示同格多次观察结果相同。

/** Seconds as a compact mono age for tight chips: 45s / 12m / 5h / 3d. */
export function ageText(seconds?: number): string {
  if (seconds === undefined || seconds === null || !Number.isFinite(seconds) || seconds < 0) return ''
  if (seconds < 60) return `${Math.round(seconds)}s`
  const m = Math.round(seconds / 60)
  if (m < 60) return `${m}m`
  const h = Math.round(m / 60)
  if (h < 48) return `${h}h`
  return `${Math.round(h / 24)}d`
}

/** One premise annotation as a frontier-row chip. `text` is the chip body
 *  after the fact id; `warning` tints the chip when the premise is a negative
 *  conclusion or its cell's observations disagree — a colour for "read me
 *  before relying", never a verdict; `detail` is the tooltip's full reading. */
export interface PremiseMark {
  fact: string
  text: string
  warning: boolean
  detail: string
}

export function premiseMark(note: PremiseNote): PremiseMark {
  const parts: string[] = []
  const obs = note.observations ?? 0
  if (obs === 1) parts.push('单次')
  else if (obs >= 2) parts.push(note.consistent ? `${obs} 次一致` : `${obs} 次 · 结果不同`)
  if (note.negative) parts.push('否定')
  const age = ageText(note.age_seconds)
  if (age) parts.push(age)
  if ((note.corrections ?? 0) > 0) parts.push(`更正 ${note.corrections}`)

  const detail: string[] = []
  if (obs === 1) detail.push('同格只有一次可归属观察；单次观察不是已核验')
  else if (obs >= 2 && note.consistent) detail.push(`同格可归属观察 ${obs} 次、结果相同；多次一致不是已核验`)
  else if (obs >= 2) detail.push(`同格 ${obs} 次可归属观察、结果不同`)
  else if (!note.cell) detail.push('没有可归属的观察：缺结果标签、多份原件、原件不在账或假设')
  if (note.negative) detail.push('否定结论')
  if (age) detail.push(`观察于 ${age} 前`)
  if ((note.corrections ?? 0) > 0) detail.push(`断言被更正 ${note.corrections} 次`)
  const verdicts = new Map<string, number>()
  for (const v of note.verifications ?? []) verdicts.set(v.verdict, (verdicts.get(v.verdict) ?? 0) + 1)
  if (verdicts.size > 0) detail.push([...verdicts].map(([v, n]) => `核验 ${statusLabel(v)} ${n}`).join(' · '))
  const retests = new Map<string, number>()
  for (const r of note.retests ?? []) retests.set(r.status, (retests.get(r.status) ?? 0) + 1)
  if (retests.size > 0) detail.push([...retests].map(([s, n]) => `复测 ${retestLabel(s)} ${n}`).join(' · '))
  if (note.unreconciled) detail.push('实体上有已完成的动作、之后没有新事实')
  return {
    fact: note.fact,
    text: parts.join(' · '),
    warning: Boolean(note.negative) || (obs >= 2 && note.consistent === false),
    detail: detail.length > 0 ? `${detail.join('；')}。` : '',
  }
}

/** One retest row's word, the vuln detail's established labels (进行中／
 *  仍可复现／已修复／无法确认); unknown statuses stay as recorded. */
export function retestLabel(status: string): string {
  switch (status) {
    case 'in_progress':
      return '进行中'
    case 'reproduced':
      return '仍可复现'
    case 'fixed':
      return '已修复'
    case 'inconclusive':
      return '无法确认'
    default:
      return status
  }
}

/** One flipped coverage cell's head line: host · kind · selector · condition.
 *  The segments all join with 「 · 」: a `kind:selector` colon would fuse
 *  `http` and `/admin` into `http:/admin`, which reads as a mangled URL rather
 *  than a tested selector. */
export function flipHead(flip: PremiseFlip): string {
  const head = `${flip.host} · ${flip.selector_kind} · ${flip.selector}`
  return flip.condition ? `${head} · ${flip.condition}` : head
}

/** A round's column header: MM-DD HH:mm local; the full time goes to title. */
export function roundAt(iso?: string): string {
  const d = iso ? new Date(iso) : undefined
  if (!d || Number.isNaN(d.getTime())) return ''
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}
