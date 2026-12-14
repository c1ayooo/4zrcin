import type { Intent, OperatorRequest, Run } from '../lib/types'

// The console session model (docs/04 M2): runs + intents → the left column's
// session list. The ledger endpoints stay the only truth; nothing here copies
// fields the server did not send.

export type GroupKey = 'running' | 'operator' | 'waiting' | 'pending' | 'stopped' | 'done' | 'parked'

export const GROUP_ORDER: GroupKey[] = ['running', 'operator', 'waiting', 'pending', 'stopped', 'done', 'parked']

export const GROUP_LABEL: Record<GroupKey, string> = {
  running: '运行中',
  operator: '等你操作',
  waiting: '等待结果',
  pending: '待派发',
  stopped: '已停止',
  done: '完成',
  parked: '已停放',
}

export interface IntentGroup {
  intent: Intent
  runs: Run[]
}

const isExecRun = (r: Run) => !r.purpose || r.purpose === ''
const isIntentStopped = (i: Intent) =>
  i.status === 'pending' && !!(i.stopped_by || i.stopped_reason)

/** The operator wait a direction is still held on, if any: an answered wait
 *  (completed_at set) is no longer a question, and a wait on children or a
 *  deadline waits on the ledger, not on a person. */
export function operatorWaitOf(intent: Intent): OperatorRequest['request'] | undefined {
  if (intent.status !== 'waiting' || !intent.wait?.operator || intent.wait.operator.completed_at) return undefined
  return intent.wait.operator
}

/** ProjectState's groupOf, reduced to the console's left column (docs/04 §4). */
export function groupOfIntent(intent: Intent): GroupKey {
  switch (intent.status) {
    case 'running':
      return 'running'
    case 'waiting':
      return operatorWaitOf(intent) ? 'operator' : 'waiting'
    case 'done':
      return 'done'
    case 'parked':
      return 'parked'
    default:
      return isIntentStopped(intent) ? 'stopped' : 'pending'
  }
}

export function buildIntentGroups(intents: Intent[], runs: Run[]): IntentGroup[] {
  const byIntent = new Map<string, Run[]>()
  for (const r of runs) {
    if (!isExecRun(r) || !r.intent_id) continue
    const list = byIntent.get(r.intent_id)
    if (list) list.push(r)
    else byIntent.set(r.intent_id, [r])
  }
  return intents.map((intent) => ({
    intent,
    runs: [...(byIntent.get(intent.id) ?? [])].sort((a, b) =>
      String(b.started_at ?? '').localeCompare(String(a.started_at ?? '')),
    ),
  }))
}

export function groupGroups(groups: IntentGroup[]): Record<GroupKey, IntentGroup[]> {
  const out = Object.fromEntries(GROUP_ORDER.map((k) => [k, [] as IntentGroup[]])) as Record<GroupKey, IntentGroup[]>
  for (const g of groups) out[groupOfIntent(g.intent)].push(g)
  return out
}

export function findRun(runs: Run[], id: string): Run | undefined {
  return runs.find((r) => r.id === id)
}

export function findIntent(intents: Intent[], id: string): Intent | undefined {
  return intents.find((i) => i.id === id)
}

/** Run for a ?session= deep link: harness session ids are opaque, so match
 *  what the ledger recorded on the run row. */
export function runForSession(runs: Run[], sessionID: string): Run | undefined {
  return runs.find((r) => r.session_id === sessionID)
}

export function runDuration(run: Run): string {
  const start = run.started_at ? Date.parse(run.started_at) : NaN
  const end = run.ended_at ? Date.parse(run.ended_at) : Date.now()
  if (Number.isNaN(start)) return '—'
  const ms = Math.max(0, end - start)
  if (ms < 60_000) return `${Math.round(ms / 1000)}s`
  return `${Math.floor(ms / 60_000)}m`
}

export function hhmm(at?: string): string {
  if (!at) return ''
  const d = new Date(at)
  if (Number.isNaN(d.getTime())) return ''
  return d.toTimeString().slice(0, 5)
}

export const TOOL_KINDS = new Set(['tool_call', 'tool_result'])

const ARG_KEYS = ['command', 'cmd', 'query', 'url', 'path', 'prompt', 'input', 'code', 'sql']

export function pickArg(parsed: Record<string, unknown>): string | undefined {
  for (const key of ARG_KEYS) {
    const value = parsed[key]
    if (typeof value === 'string' && value.trim()) return value
  }
  const first = Object.values(parsed).find((v) => typeof v === 'string' && (v as string).trim())
  return typeof first === 'string' ? first : undefined
}
