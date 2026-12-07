import type { Event, Intent, Run } from '../lib/types'
import { parsePeerDelivery } from '../lib/ioa.ts'
import type { IntentFactRow } from '../lib/intent-detail.ts'

// The console session model (docs/04 M2): runs + intents → the left column's
// session list. The ledger endpoints stay the only truth; nothing here copies
// fields the server did not send.

export type GroupKey = 'running' | 'waiting' | 'pending' | 'draft' | 'dropped' | 'stopped' | 'done' | 'parked'

export const GROUP_ORDER: GroupKey[] = ['running', 'waiting', 'pending', 'draft', 'dropped', 'stopped', 'done', 'parked']

export const GROUP_LABEL: Record<GroupKey, string> = {
  running: '运行中',
  waiting: '等待结果',
  pending: '待派发',
  draft: '意图建议（待确认）',
  dropped: '已放弃',
  stopped: '已停止',
  done: '完成',
  parked: '已停放',
}

/** One executable attempt session of an intent. */
export interface ExecSession {
  kind: 'exec'
  id: string
  run: Run
  intent?: Intent
}

/** The commander's assistant-mode conversation (one surface over its rounds). */
export interface CommanderSession {
  kind: 'commander'
  id: 'commander'
}

export type ConsoleSession = ExecSession | CommanderSession

export interface IntentGroup {
  intent: Intent
  runs: Run[]
}

const isExecRun = (r: Run) => !r.purpose || r.purpose === ''
const isIntentStopped = (i: Intent) =>
  i.status === 'pending' && !!(i.stopped_by || i.stopped_reason)

/** ProjectState's groupOf, reduced to the console's left column (docs/04 §4). */
export function groupOfIntent(intent: Intent): GroupKey {
  switch (intent.status) {
    case 'running':
      return 'running'
    case 'waiting':
      return 'waiting'
    case 'draft':
      return 'draft'
    case 'dropped':
      return 'dropped'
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

/** Assistant-mode rounds: the newest first, oldest last. */
export function consoleRounds(runs: Run[]): Run[] {
  return runs
    .filter((r) => r.purpose === 'console')
    .sort((a, b) => String(b.started_at ?? '').localeCompare(String(a.started_at ?? '')))
}

export function findRun(runs: Run[], id: string): Run | undefined {
  return runs.find((r) => r.id === id)
}

export function findIntent(intents: Intent[], id: string): Intent | undefined {
  return intents.find((i) => i.id === id)
}

/** One-line provenance for the intent drawer: who rejected (or adopted) a
 *  console suggestion and when. Empty on intents that never were drafts. */
export function intentProvenanceLine(intent: Intent): string {
  const at = (t?: string | null) => {
    if (!t) return ''
    const d = new Date(t)
    return Number.isNaN(d.getTime()) ? '' : ` · ${d.toLocaleString()}`
  }
  if (intent.status === 'dropped' && intent.dropped_by)
    return `放弃：${intent.dropped_by}${at(intent.dropped_at)}`
  if (intent.status === 'pending' && intent.adopted_by)
    return `采用：${intent.adopted_by}${at(intent.adopted_at)}`
  return ''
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

// ---------------------------------------------------------------------------
// The exec-session timeline (docs/04 §7): one chronological pass over the run
// journal, so the operator reads 意图 → 事件（命令+输出）→ 结论 → 交接 as a
// loop instead of three static cards plus an opaque tail block.
// ---------------------------------------------------------------------------

export type FlowItem =
  | { type: 'user'; text: string; at?: string }
  | { type: 'assistant'; text: string; streaming: boolean; at?: string }
  | { type: 'peer'; body: string; sender: string; time: string; messageId: string; at?: string }
  | { type: 'tool'; call: Event; result?: Event }
  | { type: 'handoff'; channel: 'peer' | 'injected'; text: string; at?: string }
  | { type: 'fact'; row: IntentFactRow }
  | { type: 'system'; text: string; tone: 'ok' | 'warn' | 'error'; at?: string }

const systemTone = (ev: Event): 'ok' | 'warn' | 'error' => {
  if (ev.kind === 'error') return 'error'
  if (ev.kind === 'warning' || ev.kind === 'guardrail_decision' || ev.kind === 'guardrail_review') return 'warn'
  return 'ok'
}

const systemText = (ev: Event): string => {
  if (ev.kind === 'guardrail_decision') return `守卫${ev.guardrail_action === 'block' ? '拦截' : '判定'}：${ev.guardrail_reason ?? ev.text ?? ''}`
  if (ev.kind === 'guardrail_review') return `守卫审批（${ev.guardrail_state ?? ''}）：${ev.guardrail_reason ?? ev.text ?? ''}`
  return ev.text ?? ev.kind
}

export const TOOL_KINDS = new Set(['tool_call', 'tool_result'])

/** One pass over the journal → the flow the operator reads. Kinds with no
 *  conversational meaning (usage, proc_peak, session_*, http, artifact,
 *  function) stay in the event bar only; handoffs render inline at their
 *  chronological position instead of in a detached card. */
export function buildFlow(events: Event[]): FlowItem[] {
  const items: FlowItem[] = []
  const toolByCall = new Map<string, Extract<FlowItem, { type: 'tool' }>>()
  let assistant: Extract<FlowItem, { type: 'assistant' }> | null = null
  const flushAssistant = () => {
    assistant = null
  }
  for (const ev of events) {
    switch (ev.kind) {
      case 'input': {
        flushAssistant()
        items.push({ type: 'user', text: ev.text ?? '', at: ev.at })
        break
      }
      case 'message_delta': {
        if (!assistant || !assistant.streaming) {
          assistant = { type: 'assistant', text: '', streaming: true, at: ev.at }
          items.push(assistant)
        }
        assistant.text += ev.text ?? ''
        break
      }
      case 'message': {
        if (ev.role && ev.role !== 'assistant') {
          // The harness's own record of a delivered message reads as a reply
          // from the executor side; a transport-wrapped peer delivery shows
          // its envelope instead of speaking in the executor's voice.
          flushAssistant()
          const delivery = parsePeerDelivery(ev.text ?? '')
          if (delivery) {
            items.push({ type: 'peer', body: delivery.body, sender: delivery.sender, time: delivery.time, messageId: delivery.messageId, at: ev.at })
          } else if ((ev.text ?? '').trim()) {
            items.push({ type: 'assistant', text: ev.text ?? '', streaming: false, at: ev.at })
          }
          break
        }
        if (assistant && assistant.streaming) {
          assistant.text = ev.text ?? assistant.text
          assistant.streaming = false
        } else {
          // 工具-only 轮的收尾是一条空的 assistant message；渲染成「…」
          // 气泡只会制造一串噪声，跳过它。
          const text = ev.text ?? ''
          if (!text.trim()) break
          flushAssistant()
          items.push({ type: 'assistant', text, streaming: false, at: ev.at })
        }
        break
      }
      case 'tool_call': {
        flushAssistant()
        const item: FlowItem = { type: 'tool', call: ev }
        if (ev.call_id) toolByCall.set(ev.call_id, item)
        items.push(item)
        break
      }
      case 'tool_result': {
        flushAssistant()
        const item = ev.call_id ? toolByCall.get(ev.call_id) : undefined
        if (item && item.type === 'tool') item.result = ev
        else items.push({ type: 'tool', call: ev, result: ev })
        break
      }
      case 'collab_message':
      case 'injected': {
        // 交接发生在某一步之后、下一步之前：内联进时间线，而不是沉在一张
        // 静态卡里让操作员对不上先后。
        flushAssistant()
        items.push({ type: 'handoff', channel: ev.kind === 'collab_message' ? 'peer' : 'injected', text: ev.text ?? '', at: ev.at })
        break
      }
      case 'error':
      case 'warning':
      case 'guardrail_decision':
      case 'guardrail_review':
      case 'console_drafts': {
        flushAssistant()
        if (ev.kind === 'console_drafts') {
          items.push({ type: 'system', text: '已生成意图建议（待确认）', tone: 'ok', at: ev.at })
        } else {
          items.push({ type: 'system', text: systemText(ev), tone: systemTone(ev), at: ev.at })
        }
        break
      }
      default:
        break
    }
  }
  return items
}

const flowTime = (at?: string): number | null => {
  if (!at) return null
  const t = Date.parse(at)
  return Number.isNaN(t) ? null : t
}

/** Anchor time of a flow item: tool blocks carry theirs on the call row; fact
 *  rows are the inserted side, never an anchor. */
const itemTime = (item: FlowItem): number | null => {
  if (item.type === 'tool') return flowTime(item.call.at)
  if (item.type === 'fact') return null
  return flowTime(item.at)
}

/** Interleave the intent's declared facts into the timeline at their recorded
 *  time, so 结论 sits between the events that produced it and the next step.
 *  A fact with no parseable time lands at the end of the visible flow; one
 *  older than every timestamped item (a premise or an earlier run's record)
 *  opens the timeline, reading as "在执行开始前已成立". Withdrawn rows keep
 *  their flag; the view dims them. */
export function mergeFactsIntoFlow(items: FlowItem[], rows: IntentFactRow[]): FlowItem[] {
  if (!rows.length) return items
  const result = [...items]
  const ordered = [...rows].sort((a, b) => String(a.createdAt).localeCompare(String(b.createdAt)))
  for (const row of ordered) {
    const ft = flowTime(row.createdAt)
    let idx = result.length
    if (ft !== null) {
      let anchored = false
      for (let i = result.length - 1; i >= 0; i--) {
        const it = itemTime(result[i])
        if (it !== null && it <= ft) {
          idx = i + 1
          anchored = true
          break
        }
      }
      if (!anchored) idx = 0
    }
    result.splice(idx, 0, { type: 'fact', row })
  }
  return result
}

/** One-line human summary of a tool call. The harness writes a useless
 *  `"<tool> function"` placeholder on tool_call rows while the real arguments
 *  live in `raw.tool_call.arguments` (JSON): prefer the arguments' most
 *  readable field, fall back to the text row only when it says something. */
export function toolCallSummary(call: Event): string {
  const raw = call.raw as { tool_call?: { arguments?: string } } | undefined
  const args = raw?.tool_call?.arguments
  if (args) {
    try {
      const parsed = JSON.parse(args) as Record<string, unknown>
      const value = pickArg(parsed)
      if (value) return String(value).split('\n')[0].slice(0, 80)
    } catch {
      /* arguments is free text; fall through to the row text */
    }
  }
  const text = (call.text ?? '').trim()
  if (!text || /^[A-Za-z0-9_-]+ function$/.test(text)) return ''
  return text.split('\n')[0].slice(0, 80)
}

const ARG_KEYS = ['command', 'cmd', 'query', 'url', 'path', 'prompt', 'input', 'code', 'sql']

export function pickArg(parsed: Record<string, unknown>): string | undefined {
  for (const key of ARG_KEYS) {
    const value = parsed[key]
    if (typeof value === 'string' && value.trim()) return value
  }
  const first = Object.values(parsed).find((v) => typeof v === 'string' && (v as string).trim())
  return typeof first === 'string' ? first : undefined
}

// ---------------------------------------------------------------------------
// The exec-session observation panel (docs/04 §7): a read-only projection that
// answers 为什么做 / 做了什么 / 得出什么 / 状态怎么变 without re-reading the
// bubble flow. Derived only from the journal, one pass; no new state, and
// nothing here decides whether work succeeded — the ledger stays the truth.
// ---------------------------------------------------------------------------

export interface ObsTool {
  call: Event
  result?: Event
}

export interface ObsTurn {
  /** The journal's turn id; events before the first turn (run_started, the
   *  injected brief) share the empty prelude turn. */
  id: string
  at?: string
  endedAt?: string
  stopReason?: string
  /** First non-empty assistant message of the turn: why this step ran. */
  narrative: string
  /** Last non-empty assistant message: what this step concluded. */
  conclusion: string
  tools: ObsTool[]
  /** Harness status payloads with consecutive repeats collapsed. */
  states: { state: string; at?: string }[]
  handoffs: { channel: 'peer' | 'injected'; text: string; at?: string }[]
  artifacts: { tool?: string; text: string; at?: string }[]
  problems: { tone: 'error' | 'warn'; text: string; at?: string }[]
}

export interface Observation {
  turns: ObsTurn[]
  totals: { turns: number; tools: number; toolFailures: number; handoffs: number; problems: number }
}

/** One pass over the journal → turns + totals. Events carrying `turn_id`
 *  open/attach to their turn even when `turn_started` is missing; a journal
 *  with no turn markers at all still lands in one catch-all turn instead of
 *  being dropped. `message_delta` is ignored: the settled `message` row is the
 *  one worth reading. */
export function buildObservation(events: Event[]): Observation {
  const turns: ObsTurn[] = []
  // `turn` is written inside openTurn; TS cannot track closure writes on a let,
  // so the live turn lives in a holder object instead.
  const state: { turn: ObsTurn | null } = { turn: null }
  const toolByCall = new Map<string, ObsTool>()
  const openTurn = (id: string, at?: string): ObsTurn => {
    const t: ObsTurn = { id, at, narrative: '', conclusion: '', tools: [], states: [], handoffs: [], artifacts: [], problems: [] }
    turns.push(t)
    state.turn = t
    return t
  }
  for (const ev of events) {
    if (ev.kind === 'turn_started') {
      openTurn(ev.turn_id || `t${turns.length}`, ev.at)
      continue
    }
    if (ev.kind === 'turn_ended') {
      const t = state.turn
      if (t) {
        t.endedAt = ev.at
        if (ev.stop_reason) t.stopReason = ev.stop_reason
      }
      state.turn = null
      continue
    }
    const cur = state.turn
    const turn = ev.turn_id && (!cur || cur.id !== ev.turn_id) ? openTurn(ev.turn_id, ev.at) : (cur ?? openTurn('', ev.at))
    switch (ev.kind) {
      case 'tool_call': {
        const t: ObsTool = { call: ev }
        turn.tools.push(t)
        if (ev.call_id) toolByCall.set(ev.call_id, t)
        break
      }
      case 'tool_result': {
        const t = ev.call_id ? toolByCall.get(ev.call_id) : undefined
        if (t) t.result = ev
        else turn.tools.push({ call: ev, result: ev })
        break
      }
      case 'message': {
        if (ev.role && ev.role !== 'assistant') break
        const text = (ev.text ?? '').trim()
        if (!text) break
        if (!turn.narrative) turn.narrative = text
        turn.conclusion = text
        break
      }
      case 'status': {
        if (!ev.state) break
        const last = turn.states[turn.states.length - 1]
        if (!last || last.state !== ev.state) turn.states.push({ state: ev.state, at: ev.at })
        break
      }
      case 'collab_message':
      case 'injected':
        turn.handoffs.push({ channel: ev.kind === 'collab_message' ? 'peer' : 'injected', text: ev.text ?? '', at: ev.at })
        break
      case 'artifact':
        turn.artifacts.push({ tool: ev.tool, text: ev.text ?? '', at: ev.at })
        break
      case 'error':
      case 'warning':
        turn.problems.push({ tone: ev.kind === 'error' ? 'error' : 'warn', text: ev.text ?? ev.kind, at: ev.at })
        break
      default:
        break
    }
  }
  return {
    turns,
    totals: {
      turns: turns.length,
      tools: turns.reduce((n, t) => n + t.tools.length, 0),
      toolFailures: turns.reduce((n, t) => n + t.tools.filter((x) => x.result?.ok === false).length, 0),
      handoffs: turns.reduce((n, t) => n + t.handoffs.length, 0),
      problems: turns.reduce((n, t) => n + t.problems.length, 0),
    },
  }
}

// ---------------------------------------------------------------------------
// The process view (docs/04 §7): the human-readable projection — 结论先行,
// 一轮 = 一步. Reuses the observation turn grouping; the only extra rule is
// where each ledger fact reads: anchored to the step it was declared in, or
// lifted into the summary (premises predate the run; rows without a usable
// time never pretend to belong to a step).
// ---------------------------------------------------------------------------

/** The step's 想法 line: the narrative's first plain-text line, markdown
 *  markers stripped, clamped to one line. Empty narrative → empty idea. */
export function stepIdea(narrative: string): string {
  const line = narrative
    .split('\n')
    .map((l) => l.replace(/^[#>*\-\s]+/, '').trim())
    .find(Boolean)
  if (!line) return ''
  return line.length > 80 ? `${line.slice(0, 80)}…` : line
}

export interface ProcessStep extends ObsTurn {
  /** Ledger facts declared inside this step's time span. */
  facts: IntentFactRow[]
}

export interface Process {
  steps: ProcessStep[]
  /** Facts no step can claim: premises recorded before the run, rows without
   *  a parseable time, rows older than every step. */
  summaryFacts: IntentFactRow[]
}

/** Turns + facts → steps. A fact belongs to the latest step whose start time
 *  is not after the fact's declared time (declared after turn_ended but
 *  before the next turn still reads as that turn's output). Everything older
 *  or undated goes to the summary. */
export function buildProcess(events: Event[], rows: IntentFactRow[]): Process {
  const obs = buildObservation(events)
  const steps: ProcessStep[] = obs.turns.map((t) => ({ ...t, facts: [] }))
  const summaryFacts: IntentFactRow[] = []
  for (const row of rows) {
    const ft = flowTime(row.createdAt)
    let target = -1
    if (ft !== null) {
      for (let i = steps.length - 1; i >= 0; i--) {
        const st = flowTime(steps[i].at)
        if (st !== null && st <= ft) {
          target = i
          break
        }
      }
    }
    if (target >= 0) steps[target].facts.push(row)
    else summaryFacts.push(row)
  }
  return { steps, summaryFacts }
}
