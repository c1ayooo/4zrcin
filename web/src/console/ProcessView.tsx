// The exec-session process view: one row per step, expandable to the full
// trail. Everything on the page comes from buildProcess output (ticket 01) —
// no content is invented here: an absent thought, output or handoff renders
// as nothing, never as placeholder text. ConsoleView wires this in a later
// ticket; until then the component is proven by its own tests.

import { useState } from 'react'
import { Check, ChevronDown, ChevronRight, Terminal, TriangleAlert, Wrench, X } from 'lucide-react'
import type { Event, Run } from '../lib/types.ts'
import type { IntentFactRow, IntentFactsSummary } from '../lib/intent-detail.ts'
import { TOOL_KINDS, hhmm } from './model.ts'
import { taskDuration, taskResultSummary } from './process.ts'
import type { Process, ProcessStep, ProcessTask, TaskSummary } from './process.ts'

export interface ProcessViewProps {
  process: Process
  run?: Run
  /** The intent's fact rows; the top facts list lands in a later ticket. */
  facts: IntentFactsSummary | null
  /** The full journal, for the event stream at the bottom. */
  events: Event[]
  /** run.status === 'running'. */
  running: boolean
}

/** The row's task text: the label alone when it already opens with the program
 *  (`ls -la`, `python3 脚本`), else program + space + label (`read raw/…`) —
 *  never the adjacent repeat of `python3 python3 脚本`. */
const taskRowText = (summary: TaskSummary): string => {
  if (!summary.label) return summary.program
  if (summary.label.startsWith(summary.program)) return summary.label
  return `${summary.program} ${summary.label}`
}

// --- the expanded step ------------------------------------------------------

/** What a task executed, read from the call's raw arguments: the verbatim
 *  shell command, else the parsed arguments as JSON, else the arguments text
 *  as written. Missing raw payload (one-off endpoints, old journals) reads as
 *  nothing — the journal has no command to show. */
interface TaskCommand {
  command?: string
  args?: string
}

const taskCommand = (call: Event): TaskCommand => {
  const raw = call.raw as { tool_call?: { arguments?: string } } | undefined
  const argsText = raw?.tool_call?.arguments
  if (!argsText) return {}
  try {
    const value = JSON.parse(argsText) as unknown
    if (value && typeof value === 'object' && !Array.isArray(value)) {
      const parsed = value as Record<string, unknown>
      for (const key of ['command', 'cmd']) {
        const v = parsed[key]
        if (typeof v === 'string' && v.trim()) return { command: v }
      }
      return { args: JSON.stringify(parsed, null, 2) }
    }
  } catch {
    /* free text */
  }
  return { args: argsText }
}

/** A small line mark: line counts, directory labels, durations, +N. */
function Mark({ children, mono = false }: { children: React.ReactNode; mono?: boolean }) {
  return (
    <span className={`${mono ? 'zrcin-mono ' : ''}flex-none rounded bg-surface-3 px-1.5 py-px text-eyebrow text-ink-3`}>
      {children}
    </span>
  )
}

function Section({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-1.5">
      <div className="zrcin-eyebrow">{label}</div>
      {children}
    </div>
  )
}

/** One task inside the expansion: summary line, the full command or arguments,
 *  the requests it made, the full output. Failed output gets the destructive
 *  frame — the row above still carries the readable 失败 word. */
/** The recessed well a task's command, arguments and output sit in: mono,
 *  wrapping, internally scrollable when tall. */
const WELL =
  'zrcin-mono zrcin-break zrcin-scroll overflow-y-auto whitespace-pre-wrap rounded-md px-2.5 py-1.5 text-caption leading-relaxed'

function TaskBlock({ task }: { task: ProcessTask }) {
  const failed = task.result?.ok === false
  const duration = taskDuration(task.result?.duration_ms)
  const executed = taskCommand(task.call)
  return (
    <div className="flex min-w-0 flex-col gap-1.5">
      <div className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5">
        <span className="flex items-baseline gap-1.5">
          {executed.command ? (
            <Terminal className="size-3.5 flex-none translate-y-px text-ink-3" aria-hidden="true" />
          ) : (
            <Wrench className="size-3.5 flex-none translate-y-px text-ink-3" aria-hidden="true" />
          )}
          <span className="zrcin-mono flex-none text-caption font-semibold text-ink-1">{task.call.tool}</span>
        </span>
        <span className="zrcin-break min-w-0 flex-1 text-caption text-ink-2">{taskRowText(task.summary)}</span>
        {task.summary.lines !== undefined && <Mark>{task.summary.lines} 行</Mark>}
        {task.summary.dir && <Mark mono>{task.summary.dir}</Mark>}
        {duration && <Mark mono>{duration}</Mark>}
      </div>
      {executed.command && <pre className={`${WELL} max-h-[320px] bg-surface-2 text-ink-2`}>{executed.command}</pre>}
      {executed.args && <pre className={`${WELL} max-h-[320px] bg-surface-2 text-ink-2`}>{executed.args}</pre>}
      {task.http.map((h, i) => (
        <div key={i} className="zrcin-mono zrcin-break text-caption text-ink-3">
          {h.text}
        </div>
      ))}
      {task.result?.text && (
        <pre className={`${WELL} max-h-[256px] border ${failed ? 'border-destructive/40 bg-destructive/10 text-destructive' : 'border-hairline bg-surface-2 text-ink-2'}`}>
          {task.result.text}
        </pre>
      )}
    </div>
  )
}

/** One ledger fact inside the expansion: title, evidence count, the withdrawal
 *  mark. Withdrawn rows dim but stay readable — they are audit material. */
function FactRow({ row }: { row: IntentFactRow }) {
  return (
    <div className={`flex min-w-0 items-baseline gap-2 ${row.withdrawn ? 'opacity-55' : ''}`}>
      <span className="zrcin-break min-w-0 flex-1 text-ui text-ink-1">{row.title}</span>
      {row.withdrawn && <span className="flex-none text-eyebrow italic text-ink-3">已撤回</span>}
      <span className="flex-none text-eyebrow text-ink-3">{row.evidence} 条证据</span>
    </div>
  )
}

/** The expanded row body: the step's whole trail in reading order. A section
 *  with nothing to show does not render — no placeholder replaces it. */
function StepDetail({ step }: { step: ProcessStep }) {
  return (
    <div className="flex flex-col gap-3 bg-surface-2/50 px-3.5 pb-3.5 pt-1">
      {step.narrative && (
        <Section label={step.fromReasoning ? '想法（模型思考原文）' : '想法'}>
          <div className="zrcin-break zrcin-scroll max-h-[320px] overflow-y-auto whitespace-pre-wrap text-ui leading-relaxed text-ink-2">
            {step.narrative}
          </div>
        </Section>
      )}
      {step.tasks.length > 0 && (
        <Section label="任务">
          <div className="flex flex-col gap-2.5">
            {step.tasks.map((task, i) => (
              <TaskBlock key={i} task={task} />
            ))}
          </div>
        </Section>
      )}
      {step.handoffs.length > 0 && (
        <Section label="交接">
          <div className="flex flex-col gap-1.5">
            {step.handoffs.map((h, i) => (
              <div key={i} className="text-ui leading-relaxed text-ink-2">
                <span className="mr-1.5 text-eyebrow text-ink-3">{h.channel === 'peer' ? '同伴' : '注入'}</span>
                <span className="zrcin-break whitespace-pre-wrap">{h.text}</span>
              </div>
            ))}
          </div>
        </Section>
      )}
      {step.artifacts.length > 0 && (
        <Section label="产出">
          <div className="flex flex-col gap-1">
            {step.artifacts.map((a, i) => (
              <div key={i} className="zrcin-break text-caption text-ink-2">
                {a.tool && <span className="zrcin-mono mr-1.5">{a.tool}</span>}
                {a.text}
                {a.at && <span className="zrcin-mono ml-1.5 text-ink-3">{hhmm(a.at)}</span>}
              </div>
            ))}
          </div>
        </Section>
      )}
      {step.problems.length > 0 && (
        <Section label="问题">
          <div className="flex flex-col gap-1">
            {step.problems.map((p, i) => (
              <div key={i} className={`flex items-baseline gap-1.5 text-caption ${p.tone === 'error' ? 'text-destructive' : 'text-warning'}`}>
                {p.tone === 'error' ? (
                  <X className="size-3.5 flex-none translate-y-px" aria-hidden="true" />
                ) : (
                  <TriangleAlert className="size-3.5 flex-none translate-y-px" aria-hidden="true" />
                )}
                <span className="zrcin-break min-w-0">{p.text}</span>
                {p.at && <span className="zrcin-mono flex-none text-ink-3">{hhmm(p.at)}</span>}
              </div>
            ))}
          </div>
        </Section>
      )}
      {step.states.length > 0 && (
        <Section label="状态变化">
          <div className="flex flex-col gap-1">
            {step.states.map((s, i) => (
              <div key={i} className="zrcin-mono text-caption text-ink-2">
                {s.state}
                {s.at && <span className="ml-1.5 text-ink-3">{hhmm(s.at)}</span>}
              </div>
            ))}
          </div>
        </Section>
      )}
      {step.facts.length > 0 && (
        <Section label="登记的事实">
          <div className="flex flex-col gap-1">
            {step.facts.map((row) => (
              <FactRow key={row.id} row={row} />
            ))}
          </div>
        </Section>
      )}
    </div>
  )
}

// --- the collapsed step -----------------------------------------------------

/** One step as a row: time, idea, first task, first result, the success/fail
 *  mark. A row is a disclosure button; the expansion it controls renders next
 *  to it and stays in the DOM while collapsed (its content does not). */
function StepRow({
  step,
  open,
  detailId,
  onToggle,
}: {
  step: ProcessStep
  open: boolean
  detailId: string
  onToggle: () => void
}) {
  const task: ProcessTask | undefined = step.tasks[0]
  const resultSummary = taskResultSummary(task?.result)
  const failed = step.tasks.some((t) => t.result?.ok === false)
  const settled = step.tasks.some((t) => t.result)
  const duration = taskDuration(task?.result?.duration_ms)
  return (
    <button
      type="button"
      onClick={onToggle}
      aria-expanded={open}
      aria-controls={detailId}
      className="flex w-full flex-col items-start gap-1.5 px-3.5 py-2.5 text-left @4xl:flex-row @4xl:items-center @4xl:gap-3"
    >
      <span className="flex min-w-0 items-baseline gap-2.5 @4xl:contents">
        <span className="zrcin-mono flex-none text-caption text-ink-3">{hhmm(step.at)}</span>
        {step.idea && <span className="zrcin-break min-w-0 flex-1 truncate text-ui text-ink-1">{step.idea}</span>}
      </span>
      <span className="flex min-w-0 items-center gap-2 @4xl:contents">
        {task && (
          <span className="flex min-w-0 flex-1 items-baseline gap-1.5">
            <span className="zrcin-mono min-w-0 truncate text-caption text-ink-2">{taskRowText(task.summary)}</span>
            {task.summary.target && (
              <span className="zrcin-mono min-w-0 truncate text-caption text-ink-3">→ {task.summary.target}</span>
            )}
            {task.summary.lines !== undefined && <Mark>{task.summary.lines} 行</Mark>}
            {task.summary.dir && <Mark mono>{task.summary.dir}</Mark>}
            {step.tasks.length > 1 && (
              <span className="flex-none text-eyebrow text-ink-3">+{step.tasks.length - 1}</span>
            )}
          </span>
        )}
        {resultSummary && (
          <span className={`min-w-0 flex-1 truncate text-caption ${failed ? 'font-semibold text-destructive' : 'text-ink-2'}`}>
            {resultSummary}
          </span>
        )}
        {duration && <Mark mono>{duration}</Mark>}
        {step.waitMs !== undefined && step.waitMs >= 30000 && (
          <Mark>等 {Math.floor(step.waitMs / 1000)}s</Mark>
        )}
        <span className="flex-none">
          {failed ? (
            <X className="size-3.5 text-destructive" aria-hidden="true" />
          ) : settled ? (
            <Check className="size-3.5 text-success" aria-hidden="true" />
          ) : null}
        </span>
      </span>
    </button>
  )
}

// --- the event stream -------------------------------------------------------

/** The journal, collapsed by default. Behavior and look follow the run page's
 *  existing EvtBar: header with counts and the run's status, every event one
 *  row, inlined tool events dimmed. (The old bar's ▾/▸ glyphs become lucide
 *  chevrons; Unicode glyphs must not act as icons.) */
function EventStream({
  events,
  running,
  runStatus,
}: {
  events: Event[]
  running: boolean
  runStatus?: string
}) {
  const [open, setOpen] = useState(false)
  const tools = events.filter((e) => TOOL_KINDS.has(e.kind)).length
  const failed = events.filter((e) => e.kind === 'tool_result' && e.ok === false).length
  // The run row's own status wins: a replaying settled run must not read as
  // 运行中 just because its stream is still open.
  const summary = runStatus
    ? ({
        failed: { label: '失败', cls: 'text-destructive' },
        canceled: { label: '已取消', cls: 'text-destructive' },
        done: { label: failed > 0 ? `${failed} 次失败` : '成功', cls: failed > 0 ? 'text-destructive' : 'text-success' },
        running: { label: failed > 0 ? `${failed} 次失败` : '运行中', cls: failed > 0 ? 'text-destructive' : 'text-success' },
      }[runStatus] ?? { label: runStatus, cls: 'text-ink-2' })
    : { label: failed > 0 ? `${failed} 次失败` : running ? '运行中' : '成功', cls: failed > 0 ? 'text-destructive' : 'text-success' }
  return (
    <div className="overflow-hidden rounded-lg border border-hairline bg-card">
      <button
        type="button"
        aria-expanded={open}
        aria-controls="process-events"
        className="flex w-full flex-wrap items-center gap-2.5 px-3.5 py-2 text-left text-ui text-ink-2"
        onClick={() => setOpen((v) => !v)}
      >
        {open ? (
          <ChevronDown className="size-3.5 flex-none text-ink-3" aria-hidden="true" />
        ) : (
          <ChevronRight className="size-3.5 flex-none text-ink-3" aria-hidden="true" />
        )}
        <b className="font-semibold text-ink-1">事件流</b>
        <span className="text-caption">
          {events.length} 条事件 · 工具 {tools} 次
        </span>
        <span className={`text-caption font-semibold ${summary.cls}`}>{summary.label}</span>
      </button>
      <div id="process-events" hidden={!open}>
        {open && (
          <div className="border-t border-hairline px-3.5 py-2">
            {events.map((e, i) => {
              const inline = TOOL_KINDS.has(e.kind)
              return (
                <div
                  key={e.event_id ?? i}
                  className={`zrcin-mono flex items-center gap-2 rounded-md px-2 py-0.5 text-caption text-ink-2 hover:bg-surface-2 ${inline ? 'opacity-45' : ''}`}
                >
                  <span className="w-36 flex-none text-ink-3">
                    {e.kind}
                    {inline ? ' ·已内联' : ''}
                  </span>
                  <span className="zrcin-break min-w-0 flex-1 truncate">{(e.text ?? e.tool ?? '').slice(0, 120)}</span>
                  <span className="flex-none text-ink-3">{hhmm(e.at)}</span>
                </div>
              )
            })}
            {!events.length && <div className="py-1 text-caption text-ink-3">暂无事件</div>}
          </div>
        )}
      </div>
    </div>
  )
}

export function ProcessView({ process, run, events, running }: ProcessViewProps) {
  const [openId, setOpenId] = useState<string | null>(null)
  return (
    <div className="@container flex flex-col gap-2.5">
      {!process.steps.length && !process.prelude && (
        <div className="px-5 py-10 text-center text-caption text-ink-3">该会话还没有执行记录</div>
      )}
      {process.steps.length > 0 && (
        <div className="divide-y divide-hairline overflow-hidden rounded-lg border border-hairline bg-card">
          {process.steps.map((step) => {
            const open = openId === step.id
            const detailId = `process-step-${step.id}`
            return (
              <div key={step.id}>
                <StepRow
                  step={step}
                  open={open}
                  detailId={detailId}
                  onToggle={() => setOpenId((cur) => (cur === step.id ? null : step.id))}
                />
                <div id={detailId} hidden={!open}>
                  {open && <StepDetail step={step} />}
                </div>
              </div>
            )
          })}
        </div>
      )}
      <EventStream events={events} running={running} runStatus={run?.status} />
    </div>
  )
}
