// The exec-session process model (one page, one model round-trip per step):
// a pure pass over the run journal plus the intent's fact rows. Nothing here
// decides whether work succeeded — the ledger stays the truth — and nothing
// here invents content: every string is journal text or a deterministic
// rewrite of it. The view module renders what buildProcess returns.

import type { Event } from '../lib/types.ts'
import type { IntentFactRow } from '../lib/intent-detail.ts'
import { parsePeerDelivery } from '../lib/ioa.ts'
import { pickArg } from './model.ts'

/** One-line summary of a task: what it was, without the noise. */
export interface TaskSummary {
  /** First word: the shell program (python3, curl…) or the tool name. */
  program: string
  /** What the task did, one line. */
  label: string
  /** Line count of a multi-line shell script; absent on one-liners and
   *  non-shell tools. */
  lines?: number
  /** Directory the command cd'd into, relative to the run's base directory;
   *  absent when there was no cd or the cd landed on the base itself. */
  dir?: string
  /** What a script task reached: the first request of its execution window
   *  (method + path), else the first address, else the first quoted path
   *  literal in the body. Script tasks only. */
  target?: string
}

export interface ProcessTask {
  call: Event
  /** The paired tool_result; absent while the task is still running. */
  result?: Event
  /** Requests recorded while this task executed. */
  http: Event[]
  summary: TaskSummary
}

/** One status change the step recorded (never the model request itself). */
export interface StepState {
  state: string
  at?: string
}

export interface StepHandoff {
  channel: 'peer' | 'injected'
  text: string
  at?: string
}

export interface StepArtifact {
  tool?: string
  text: string
  at?: string
}

export interface StepProblem {
  tone: 'error' | 'warn'
  text: string
  at?: string
}

export interface ProcessStep {
  /** Stable key: the opening event's 1-based line in the journal. */
  id: string
  /** When this step began. */
  at?: string
  /** Model-wait time: step start to its first model message; absent when it
   *  cannot be measured. */
  waitMs?: number
  /** First plain line of the narrative. */
  idea: string
  /** What the model wrote to the user, else what it thought; empty when it
   *  left neither — no placeholder is ever generated. */
  narrative: string
  /** True when the narrative is the model's reasoning, not its written text. */
  fromReasoning: boolean
  tasks: ProcessTask[]
  /** Status changes other than the model request, consecutive repeats collapsed. */
  states: StepState[]
  handoffs: StepHandoff[]
  artifacts: StepArtifact[]
  problems: StepProblem[]
  /** Ledger facts declared inside this step's time span. */
  facts: IntentFactRow[]
}

export interface Process {
  /** Last non-empty model text of the whole journal; absent when there is none. */
  conclusion?: { text: string; at?: string; reasoning?: string }
  /** Readable events before the first step; absent when there were none. */
  prelude?: ProcessStep
  steps: ProcessStep[]
  /** Facts no step can claim: premises, rows without a usable time, rows older
   *  than every step. */
  summaryFacts: IntentFactRow[]
  totals: {
    steps: number
    tasks: number
    failedTasks: number
    problems: number
    /** Sum of the steps' model-wait time. */
    llmMs: number
    /** Sum of the durations the harness reported per task. */
    toolMs: number
  }
}

const flatten = (s: string): string => s.replace(/\s+/g, ' ').trim()

/** Flatten whitespace, then clamp by characters (not bytes), marking the cut. */
const clamp = (s: string, max: number): string => {
  const flat = flatten(s)
  return flat.length > max ? `${flat.slice(0, max)}…` : flat
}

const parseTime = (at?: string): number | null => {
  if (!at) return null
  const ms = Date.parse(at)
  return Number.isNaN(ms) ? null : ms
}

/**
 * The reasoning text of one message event: the parts of raw.message.content
 * that carry reasoning, joined. The raw payload may be missing or shaped
 * differently (one-off event endpoints, older journals): read as none, never
 * throw.
 */
export function messageReasoning(ev: Event): string {
  const raw = ev.raw as { message?: { content?: unknown } } | undefined
  const content = raw?.message?.content
  if (!Array.isArray(content)) return ''
  const parts: string[] = []
  for (const part of content) {
    if (!part || typeof part !== 'object') continue
    const reasoning = (part as { reasoning?: unknown }).reasoning
    if (typeof reasoning === 'string') {
      if (reasoning.trim()) parts.push(reasoning)
    } else if (reasoning && typeof reasoning === 'object') {
      const text = (reasoning as { text?: unknown }).text
      if (typeof text === 'string' && text.trim()) parts.push(text)
    }
  }
  return parts.join('\n')
}

/** Result line for one task: 失败, or the output's first meaningful line
 *  flattened and clamped; empty when there is no result yet. Separator rows
 *  and lone symbols read as nothing; when every row does, the first non-empty
 *  row is shown rather than an empty cell. */
export function taskResultSummary(result?: Event): string {
  if (!result) return ''
  if (result.ok === false) return '失败'
  const lines = (result.text ?? '').split('\n')
  // Letters means any script (汉字 included): Unicode letter/number categories,
  // not just ASCII — otherwise a Chinese first line loses to a later JSON row.
  const alnum = (line: string): number => (line.match(/[\p{L}\p{N}]/gu) ?? []).length
  const line = lines.find((l) => alnum(l) >= 2) ?? lines.find((l) => l.trim())
  return line ? clamp(line, 60) : ''
}

/** Human duration of a task as the harness measured it; absent below one
 *  second (not worth a row) and when not reported. */
export function taskDuration(durationMs?: number): string | undefined {
  if (typeof durationMs !== 'number' || !Number.isFinite(durationMs) || durationMs < 1000) return undefined
  if (durationMs < 60_000) return `${(durationMs / 1000).toFixed(1)}s`
  const m = Math.floor(durationMs / 60_000)
  const s = Math.floor((durationMs % 60_000) / 1000)
  return `${m}m${String(s).padStart(2, '0')}s`
}

/** Human span for a whole wait: 0s / 59s / 1m / 12m / 1h2m. */
export function formatMs(ms: number): string {
  if (ms < 60_000) return `${Math.round(ms / 1000)}s`
  if (ms < 3_600_000) return `${Math.floor(ms / 60_000)}m`
  return `${Math.floor(ms / 3_600_000)}h${Math.floor((ms % 3_600_000) / 60_000)}m`
}

// --- task summaries ---------------------------------------------------------

/** Programs whose script bodies read as 「<program> 脚本」 instead of their
 *  first line. */
const INTERPRETERS = new Set(['python3', 'python', 'bash', 'sh', 'zsh', 'dash', 'node', 'perl', 'ruby', 'php'])

/** One leading `cd <dir> &&` / `cd <dir>;` segment. */
const CD_SEGMENT = /^[ \t]*cd[ \t]+([^;&\n]+?)[ \t]*(?:&&|;)[ \t]*/

/** A heredoc marker: `<<`, an optional `-` and quote, then a letter or
 *  underscore — a shift like `1<<2` is not one. */
const HEREDOC_MARKER = /<<-?["']?[A-Za-z_]/

/** `GET http://host/path?x=1` reads as method + path; method or address
 *  missing → undefined (the row text is used verbatim instead). */
const HTTP_ROW = /^([A-Za-z]+)[ \t]+(\S+)$/
const PROTOCOL_PREFIX = /^[a-zA-Z][a-zA-Z0-9+.-]*:\/\//
const URL_LITERAL = /https?:\/\/[^\s'"`<>]+/
const QUOTED_PATH = /['"`](\/[^'"`\n]{2,})['"`]/

const parseHttpTarget = (text: string): string | undefined => {
  const m = HTTP_ROW.exec(text)
  if (!m) return undefined
  const address = m[2].replace(PROTOCOL_PREFIX, '')
  const slash = address.indexOf('/')
  if (slash < 0) return undefined
  return `${m[1]} ${address.slice(slash)}`
}

/** What a script reached, for the row's target: the first http event of its
 *  execution window, else the first URL in the body (protocol stripped), else
 *  the first quoted path literal. Absent when none of the three exist. */
const scriptTarget = (body: string, http: Event[]): string | undefined => {
  let raw: string | undefined
  const first = http[0]
  if (first) {
    const text = (first.text ?? '').trim()
    raw = parseHttpTarget(text) ?? text
  } else {
    const url = URL_LITERAL.exec(body)
    if (url) raw = url[0].replace(PROTOCOL_PREFIX, '')
    else raw = QUOTED_PATH.exec(body)?.[1]
  }
  return raw ? clamp(raw, 80) : undefined
}

/** The harness's own tool_call text row is a placeholder, not content. */
const TOOL_TEXT_PLACEHOLDER = /^[A-Za-z0-9_-]+ function$/

const stripCd = (command: string): { targets: string[]; body: string } => {
  const targets: string[] = []
  let rest = command
  for (;;) {
    const m = CD_SEGMENT.exec(rest)
    if (!m) break
    targets.push(m[1])
    rest = rest.slice(m[0].length)
  }
  return { targets, body: rest }
}

const joinDir = (base: string, rel: string): string => `${base.replace(/\/+$/, '')}/${rel}`

/** Resolve one cd target: absolute / `-` / `..` verbatim, else against the
 *  previous target of the same command, else against the run's base. */
const resolveCdTarget = (target: string, prev: string | undefined, base: string | undefined): string => {
  if (target.startsWith('/') || target === '-' || target === '..') return target
  if (prev) return joinDir(prev, target)
  if (base) return joinDir(base, target)
  return target
}

/** `dir` of a resolved target: relative to the base when the cd landed inside
 *  it, absent when the cd landed on the base itself, verbatim otherwise. */
const dirOf = (resolved: string, base: string | undefined): string | undefined => {
  if (!base) return resolved
  if (resolved === base) return undefined
  if (resolved.startsWith(`${base}/`)) return resolved.slice(base.length + 1)
  return resolved
}

const firstWord = (s: string): string => s.trim().split(/\s+/)[0] ?? ''

const scriptSummary = (body: string, dir: string | undefined, http: Event[]): TaskSummary => {
  const program = firstWord(body.split('\n')[0])
  const label = INTERPRETERS.has(program) ? `${program} 脚本` : clamp(body.split('\n')[0], 100)
  return withOptional({ program, label }, { lines: body.split('\n').length, dir, target: scriptTarget(body, http) })
}

const oneLineSummary = (body: string, dir: string | undefined): TaskSummary =>
  withOptional({ program: firstWord(body), label: clamp(body, 100) }, { dir })

const withOptional = (
  base: { program: string; label: string },
  opt: { lines?: number; dir?: string; target?: string },
): TaskSummary => {
  const summary: TaskSummary = { ...base }
  if (opt.lines !== undefined) summary.lines = opt.lines
  if (opt.dir !== undefined) summary.dir = opt.dir
  if (opt.target !== undefined) summary.target = opt.target
  return summary
}

/** Shell command summary: strip the leading cd segments, then read what is
 *  left. The full command stays on the call row; this is only the label. */
const shellSummary = (command: string, base: string | undefined, http: Event[]): TaskSummary => {
  const { targets, body } = stripCd(command)
  let dir: string | undefined
  if (targets.length) {
    let resolved: string | undefined
    for (const target of targets) resolved = resolveCdTarget(target, resolved, base)
    dir = dirOf(resolved ?? '', base)
  }
  const isScript = body.includes('\n') || HEREDOC_MARKER.test(body)
  return isScript ? scriptSummary(body, dir, http) : oneLineSummary(body, dir)
}

/** A tool_call's arguments row: the raw text, plus its parsed object when it
 *  is a JSON object. Free text keeps `argsText` without `parsed`. */
interface ToolArgs {
  argsText?: string
  parsed?: Record<string, unknown>
}

const toolArgs = (call: Event): ToolArgs => {
  const raw = call.raw as { tool_call?: { arguments?: string } } | undefined
  const argsText = raw?.tool_call?.arguments
  if (!argsText) return {}
  try {
    const value = JSON.parse(argsText) as unknown
    if (value && typeof value === 'object' && !Array.isArray(value)) {
      return { argsText, parsed: value as Record<string, unknown> }
    }
  } catch {
    /* free text */
  }
  return { argsText }
}

/** `command`/`cmd` make a call a shell command (summary strips its cd; the
 *  full command stays on the row). */
const shellCommand = (parsed: Record<string, unknown>): string | undefined => {
  for (const key of ['command', 'cmd']) {
    const value = parsed[key]
    if (typeof value === 'string' && value.trim()) return value
  }
  return undefined
}

/** Tool-call summary. A call whose arguments carry `command`/`cmd` is a shell
 *  command; anything else reads its most readable argument, then the row text
 *  (skipping the `<tool> function` placeholder the harness writes). The
 *  arguments may be missing or free text: fall back instead of throwing. */
export function taskSummary(call: Event, base?: string, http: Event[] = []): TaskSummary {
  const { argsText, parsed } = toolArgs(call)
  const command = parsed ? shellCommand(parsed) : undefined
  if (command) return shellSummary(command, base, http)
  let label: string | undefined
  if (parsed) {
    const value = pickArg(parsed)
    if (value) label = String(value)
  }
  if (label === undefined && argsText && !parsed) label = argsText.split('\n')[0]
  if (label === undefined) {
    const text = (call.text ?? '').trim()
    if (text && !TOOL_TEXT_PLACEHOLDER.test(text)) label = text.split('\n')[0]
  }
  const final = label === undefined ? '' : clamp(stripBase(label, base), 100)
  return { program: call.tool ?? 'tool', label: final }
}

const stripBase = (label: string, base: string | undefined): string =>
  base && label.startsWith(`${base}/`) ? label.slice(base.length + 1) : label

/**
 * What a task executed, read from the call's raw arguments: the verbatim shell
 * command (`command`/`cmd`), else the parsed arguments as JSON with a 2-space
 * indent, else the arguments text as written. Missing raw payload (one-off
 * event endpoints, older journals) reads as nothing — the journal has no
 * command to show. The view displays this verbatim; all parsing lives here,
 * next to the summary rules that read the same payload.
 */
export function taskCommand(call: Event): { command?: string; args?: string } {
  const { argsText, parsed } = toolArgs(call)
  if (!argsText) return {}
  if (parsed) {
    const command = shellCommand(parsed)
    if (command) return { command }
    return { args: JSON.stringify(parsed, null, 2) }
  }
  return { args: argsText }
}

// --- the step's 想法 line ---------------------------------------------------

/** A lead-in line: short (≤24 characters) and ending in a colon. Journals
 *  often open a round's reasoning with a `Key facts:` header before the
 *  sentence that says why. */
const isLeadIn = (line: string): boolean => {
  const t = line.trim()
  return t.length > 0 && t.length <= 24 && (t.endsWith(':') || t.endsWith('：'))
}

/** The step's 想法 line: leading lead-in lines are skipped first, then the
 *  rest goes through stepIdea. A narrative that is only lead-ins reads as the
 *  plain stepIdea of the whole — no content is invented either way. */
export function stepIdeaOf(narrative: string): string {
  const lines = narrative.split('\n')
  let lead = 0
  while (lead < lines.length && isLeadIn(lines[lead])) lead++
  if (lead === 0 || lead >= lines.length) return stepIdea(narrative)
  return stepIdea(lines.slice(lead).join('\n'))
}

// --- the step's 想法 line ---------------------------------------------------

/** The narrative's first plain-text line: markdown markers stripped, clamped
 *  to one line (80 characters, marked with …). Empty narrative → empty idea. */
export function stepIdea(narrative: string): string {
  const line = narrative
    .split('\n')
    .map((l) => l.replace(/^[#>*\-\s]+/, '').trim())
    .find(Boolean)
  if (!line) return ''
  return line.length > 80 ? `${line.slice(0, 80)}…` : line
}

// --- buildProcess -----------------------------------------------------------

/** A task while the traversal is still running: the summary is derived in a
 *  second pass over the whole run (it needs the run-wide base directory). */
interface TaskDraft {
  call: Event
  result?: Event
  http: Event[]
}

/** One step's (or the prelude's) collection bucket during the traversal. */
interface Bucket {
  id: string
  at?: string
  tasks: TaskDraft[]
  states: StepState[]
  handoffs: StepHandoff[]
  artifacts: StepArtifact[]
  problems: StepProblem[]
  texts: string[]
  reasonings: string[]
  firstMessageAt?: string
}

const emptyBucket = (id: string): Bucket => ({
  id,
  tasks: [],
  states: [],
  handoffs: [],
  artifacts: [],
  problems: [],
  texts: [],
  reasonings: [],
})

const toStep = (b: Bucket, toTask: (draft: TaskDraft) => ProcessTask): ProcessStep => {
  const narrative = b.texts.length ? b.texts.join('\n') : b.reasonings.length ? b.reasonings.join('\n') : ''
  const start = parseTime(b.at)
  const message = parseTime(b.firstMessageAt)
  const step: ProcessStep = {
    id: b.id,
    idea: stepIdeaOf(narrative),
    narrative,
    fromReasoning: !b.texts.length && b.reasonings.length > 0,
    tasks: b.tasks.map(toTask),
    states: b.states,
    handoffs: b.handoffs,
    artifacts: b.artifacts,
    problems: b.problems,
    facts: [],
  }
  if (b.at) step.at = b.at
  if (start !== null && message !== null && message - start > 0) step.waitMs = message - start
  return step
}

/** The run's base directory: the FIRST absolute cd target — the run starts
 *  where it starts, and a subdirectory that merely turns up more often later
 *  must not move it mid-run (partial journals used to flip the base to that
 *  subdirectory, hanging absolute-path chips on every earlier task). Only when
 *  the first target covers less than a fifth of all cd segments (targets equal
 *  to it or under it count as covered) does the run read as just passing
 *  through somewhere else, and the most frequent target (ties: the earlier
 *  one) becomes the base. No absolute targets at all → no base. */
const baseDirectory = (tasks: { call: Event }[]): string | undefined => {
  const counts = new Map<string, number>()
  let first: string | undefined
  let total = 0
  for (const task of tasks) {
    const { parsed } = toolArgs(task.call)
    const command = parsed ? shellCommand(parsed) : undefined
    if (!command) continue
    for (const target of stripCd(command).targets) {
      if (!target.startsWith('/')) continue
      if (!first) first = target
      counts.set(target, (counts.get(target) ?? 0) + 1)
      total++
    }
  }
  if (!first) return undefined
  let covered = 0
  for (const [target, n] of counts) {
    if (target === first || target.startsWith(`${first}/`)) covered += n
  }
  if (covered / total >= 0.2) return first
  let base: string | undefined
  let best = 0
  // Map iteration follows first insertion, so ties keep the earlier target.
  for (const [target, n] of counts) {
    if (n > best) {
      best = n
      base = target
    }
  }
  return base
}

/**
 * One pass over the journal → the page's process. A step is one model
 * round-trip: opened by a model-request status (or, on journals without that
 * status, by a model message), closed by the next one. Callers keep ownership
 * of their arrays; nothing here mutates them.
 */
export function buildProcess(events: Event[], rows: IntentFactRow[]): Process {
  const opensOnRequest = events.some((e) => e.kind === 'status' && e.state === 'llm_request')
  const prelude = emptyBucket('')
  const buckets: Bucket[] = []
  let current = prelude
  const taskById = new Map<string, TaskDraft>()
  let conclusion: Process['conclusion']

  const openStep = (id: string, at?: string): void => {
    const b = emptyBucket(id)
    if (at) b.at = at
    buckets.push(b)
    current = b
  }
  const latestUnfinished = (): TaskDraft | undefined => {
    for (let i = current.tasks.length - 1; i >= 0; i--) {
      if (!current.tasks[i].result) return current.tasks[i]
    }
    return undefined
  }

  events.forEach((ev, index) => {
    const line = String(index + 1)
    switch (ev.kind) {
      case 'status': {
        if (ev.state === 'llm_request') {
          if (opensOnRequest) openStep(line, ev.at)
          break
        }
        if (!ev.state) break
        const last = current.states[current.states.length - 1]
        if (!last || last.state !== ev.state) current.states.push({ state: ev.state, at: ev.at })
        break
      }
      case 'message': {
        if (ev.role === 'user') {
          // Before the first step this is the run's task brief, not a handoff.
          if (current === prelude) break
          const text = ev.text ?? ''
          const delivery = parsePeerDelivery(text)
          if (delivery) current.handoffs.push({ channel: 'peer', text: delivery.body, at: ev.at })
          else if (text.trim()) current.handoffs.push({ channel: 'injected', text, at: ev.at })
          break
        }
        if (ev.role && ev.role !== 'assistant') break
        if (!opensOnRequest) openStep(line, ev.at)
        const text = ev.text ?? ''
        const reasoning = messageReasoning(ev)
        if (text.trim()) {
          current.texts.push(text)
          conclusion = { text, at: ev.at }
          if (reasoning) conclusion.reasoning = reasoning
        }
        if (reasoning) current.reasonings.push(reasoning)
        if (!current.firstMessageAt) current.firstMessageAt = ev.at
        break
      }
      case 'tool_call': {
        const task: TaskDraft = { call: ev, http: [] }
        current.tasks.push(task)
        if (ev.call_id) taskById.set(ev.call_id, task)
        break
      }
      case 'tool_result': {
        let task: TaskDraft | undefined = ev.call_id ? taskById.get(ev.call_id) : undefined
        if (!task) task = latestUnfinished()
        if (task) task.result = ev
        else current.tasks.push({ call: ev, result: ev, http: [] })
        break
      }
      case 'http': {
        const task = latestUnfinished()
        if (task) task.http.push(ev)
        break
      }
      case 'collab_message': {
        current.handoffs.push({ channel: 'peer', text: ev.text ?? '', at: ev.at })
        break
      }
      case 'injected': {
        const text = ev.text ?? ''
        if (text.trim()) current.handoffs.push({ channel: 'injected', text, at: ev.at })
        break
      }
      case 'artifact': {
        const artifact: { tool?: string; text: string; at?: string } = { text: ev.text ?? '', at: ev.at }
        if (ev.tool) artifact.tool = ev.tool
        current.artifacts.push(artifact)
        break
      }
      case 'error':
      case 'warning': {
        current.problems.push({ tone: ev.kind === 'error' ? 'error' : 'warn', text: ev.text ?? ev.kind, at: ev.at })
        break
      }
      default:
        break
    }
  })

  // The summary needs the run-wide base directory, so tasks are converted in
  // one pass after the traversal has seen every cd.
  const base = baseDirectory([...prelude.tasks, ...buckets.flatMap((b) => b.tasks)])
  const toTask = (draft: TaskDraft): ProcessTask => {
    const task: ProcessTask = { call: draft.call, http: draft.http, summary: taskSummary(draft.call, base, draft.http) }
    if (draft.result) task.result = draft.result
    return task
  }

  const steps = buckets.map((b) => toStep(b, toTask))
  // A last step that only carries the conclusion's own text becomes the
  // conclusion instead of a row.
  if (conclusion && steps.length) {
    const last = steps[steps.length - 1]
    if (
      !last.tasks.length &&
      !last.problems.length &&
      !last.handoffs.length &&
      !last.artifacts.length &&
      !last.states.length &&
      last.narrative === conclusion.text
    ) {
      steps.pop()
    }
  }

  // Facts: the latest step that had begun when the row was declared claims it;
  // everything older or undated stays unanchored.
  const summaryFacts: IntentFactRow[] = []
  for (const row of rows) {
    const at = parseTime(row.createdAt)
    let target = -1
    if (at !== null) {
      for (let i = steps.length - 1; i >= 0; i--) {
        const start = parseTime(steps[i].at)
        if (start !== null && start <= at) {
          target = i
          break
        }
      }
    }
    if (target >= 0) steps[target].facts.push(row)
    else summaryFacts.push(row)
  }

  const hasPrelude =
    prelude.tasks.length > 0 || prelude.handoffs.length > 0 || prelude.artifacts.length > 0 || prelude.problems.length > 0
  const preludeStep = hasPrelude ? toStep(prelude, toTask) : undefined
  const allTasks = [...(preludeStep?.tasks ?? []), ...steps.flatMap((s) => s.tasks)]

  const totals: Process['totals'] = {
    steps: steps.length,
    tasks: allTasks.length,
    failedTasks: allTasks.filter((task) => task.result?.ok === false).length,
    problems: steps.reduce((n, s) => n + s.problems.length, 0) + (preludeStep?.problems.length ?? 0),
    llmMs: steps.reduce((n, s) => n + (s.waitMs ?? 0), 0),
    toolMs: allTasks.reduce((n, task) => {
      const duration = task.result?.duration_ms
      return typeof duration === 'number' ? n + duration : n
    }, 0),
  }

  const process: Process = { steps, summaryFacts, totals }
  if (conclusion) process.conclusion = conclusion
  if (preludeStep) process.prelude = preludeStep
  return process
}

// --- 摘要事件流的过程模型（4z，2026-12-16） ---------------------------------
//
// 过程视图改读 ?mode=summary 的折叠流：每个工具调用一行（工具名 + 参数首行 +
// 成败 + 时长），连续推理并成一块；逐字原文在展开时才经
// GET /api/runs/{id}/events?from=&to= 取（buildProcess 读那段原文，复用上面
// 的解析与渲染）。这里只折帧，不解释成败——账本仍是真值。

/** One thinking block: consecutive folded turns of one role. */
export interface SummaryThought {
  kind: 'thought'
  /** Stable key: the block's last journal line. */
  id: string
  /** Journal range this block covers (inclusive), for the raw expansion. */
  from: number
  to: number
  role: string
  text: string
}

/** One tool call with its paired result, as the server folded them. */
export interface SummaryTool {
  kind: 'tool'
  id: string
  from: number
  to: number
  tool: string
  callID: string
  /** First line of the arguments; absent when the raw payload was missing. */
  argsLine: string
  durationMs?: number
  ok?: boolean
  resultMissing?: boolean
  callLine: number
}

/** One error / warning the journal recorded. */
export interface SummaryProblem {
  kind: 'problem'
  id: string
  from: number
  to: number
  tone: 'error' | 'warn'
  text: string
}

export type SummaryItem = SummaryThought | SummaryTool | SummaryProblem

export interface SummaryProcess {
  /** Last non-empty assistant text of the folded stream, with the last
   *  reasoning block as the closing thought. */
  conclusion?: { text: string; reasoning?: string }
  /** The flat list, in journal order. */
  items: SummaryItem[]
  totals: {
    tools: number
    failedTools: number
    toolMs: number
  }
}

const SUMMARY_ITEM_KINDS = new Set(['message_delta', 'tool_summary', 'error', 'warning'])

/**
 * Fold the summary stream's frames into the flat process. Consecutive turns of
 * one role merge into a single block (a frame with no journal line — the
 * 「未返回」summary keeps its call's line — cannot anchor a range and is
 * dropped rather than guessed at). Callers keep ownership of their arrays.
 */
export function buildSummaryProcess(frames: readonly Event[]): SummaryProcess {
  const items: SummaryItem[] = []
  let lastItemTo = 0
  let conclusion: SummaryProcess['conclusion']
  let closingReasoning = ''
  for (const ev of frames) {
    if (!SUMMARY_ITEM_KINDS.has(ev.kind)) continue
    const line = ev.line ?? 0
    switch (ev.kind) {
      case 'message_delta': {
        const role = ev.role === 'reasoning' ? 'reasoning' : 'assistant'
        const text = ev.text ?? ''
        if (!text) break
        if (role === 'assistant') {
          conclusion = { text }
          if (closingReasoning) conclusion.reasoning = closingReasoning
        } else {
          closingReasoning = text
          if (conclusion) conclusion.reasoning = text
        }
        if (!line) break
        const last = items[items.length - 1]
        // 连续推理并成一块：同角色的相邻块延长，而不是各占一行。
        if (last && last.kind === 'thought' && last.role === role && line > last.to) {
          last.text = `${last.text}\n\n${text}`
          last.to = line
          lastItemTo = line
          break
        }
        items.push({ kind: 'thought', id: `t${line}`, from: lastItemTo + 1, to: line, role, text })
        lastItemTo = line
        break
      }
      case 'tool_summary': {
        const item: SummaryTool = {
          kind: 'tool',
          id: `c${line}`,
          from: ev.call_line ? ev.call_line : lastItemTo + 1,
          to: line,
          tool: ev.tool ?? 'tool',
          callID: ev.call_id ?? '',
          argsLine: ev.arguments ?? '',
          callLine: ev.call_line ?? line,
        }
        if (typeof ev.duration_ms === 'number') item.durationMs = ev.duration_ms
        if (ev.ok !== undefined) item.ok = ev.ok
        if (ev.result_missing) item.resultMissing = true
        if (!line) break
        // 同一 call 的后帧替换前帧：执行中先出 pending 帧，结果（或结算的
        // 「未返回」、重连重发的同一帧）到达后按 call_id 换掉它——不叠层，
        // 工具计数不翻倍。替换保留前帧的位置，行序仍是日志序。
        const at = item.callID ? items.findIndex((it) => it.kind === 'tool' && it.callID === item.callID) : -1
        if (at >= 0) items[at] = item
        else items.push(item)
        lastItemTo = Math.max(lastItemTo, line)
        break
      }
      case 'error':
      case 'warning': {
        const text = (ev.text ?? '').trim()
        if (!text || !line) break
        items.push({ kind: 'problem', id: `p${line}`, from: lastItemTo + 1, to: line, tone: ev.kind === 'error' ? 'error' : 'warn', text })
        lastItemTo = line
        break
      }
    }
  }
  if (conclusion && closingReasoning) conclusion.reasoning = closingReasoning
  const tools = items.filter((item): item is SummaryTool => item.kind === 'tool')
  return {
    conclusion,
    items,
    totals: {
      tools: tools.length,
      failedTools: tools.filter((tool) => tool.ok === false).length,
      toolMs: tools.reduce((n, tool) => n + (tool.durationMs ?? 0), 0),
    },
  }
}
