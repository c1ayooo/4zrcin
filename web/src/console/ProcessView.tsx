// The exec-session process view, wired in ConsoleView as the right column's
// only view: the conclusion panel on top, the intent's declared facts, one
// row per step expandable to the full trail, the collapsed event stream at
// the bottom. Everything on the page comes from the process model's output —
// no content is invented here: an absent thought, output or handoff renders
// as nothing, never as placeholder text.

import { useEffect, useState } from 'react'
import { Check, ChevronDown, ChevronRight, Terminal, TriangleAlert, Wrench, X } from 'lucide-react'
import type { Event, Run } from '../lib/types.ts'
import { outcomeClass, outcomeLabel, outcomeCategory, settleLine } from '../lib/kalman.ts'
import type { IntentFactRow, IntentFactsSummary } from '../lib/intent-detail.ts'
import { MiniMarkdown } from '../components/MiniMarkdown.tsx'
import { TOOL_KINDS, hhmm } from './model.ts'
import { formatMs, taskCommand, taskDuration, taskResultSummary } from './process.ts'
import type { Process, ProcessStep, ProcessTask, TaskSummary } from './process.ts'

export interface ProcessViewProps {
  process: Process
  run?: Run
  /** The intent's fact rows: the facts list under the conclusion. */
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

/** A small line mark: line counts, directory labels, durations, +N. Below
 *  @md (28rem) the cap tightens to 6rem — at row widths under 448px a
 *  full-width chip squeezed the task text away (measured 25–39px on three
 *  real journals; the chip must not be made to shrink instead: it collapses
 *  to a 12–28px sliver). */
function Mark({ children, mono = false }: { children: React.ReactNode; mono?: boolean }) {
  return (
    <span className={`${mono ? 'zrcin-mono ' : ''}flex-none min-w-0 max-w-[min(6rem,100%)] @md:max-w-[min(10rem,100%)] truncate rounded bg-surface-3 px-1.5 py-px text-eyebrow text-ink-3`}>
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

/**
 * One step as a row: a disclosure button whose layout is three-tier by
 * container width. At @4xl everything shares one line; from
 * @2xl the task and the result share a second line indented under the idea
 * (the success/fail mark rides the line's end); below @2xl they split again.
 * A step with no idea puts the time on the task's line instead of leaving the
 * first line empty — while the one-line form keeps an empty idea slot so the
 * task and result columns align with the other rows. Every line fills the row
 * width and text truncates inside its own slot — nothing may overflow the
 * panel. The task text is content-based so a long target or directory chip
 * can't squeeze it away (a fixed share at @4xl, keeping the columns
 * aligned); the idea and the result give way after it; the 「→ 目标」 cell
 * and the mark chips are width-capped and give their width back first —
 * below @md (28rem) the target cell hides and the chips cap at 6rem, since
 * at row widths under 448px they squeezed the task text away (the full
 * target stays readable in the expansion). In the one-line form the
 * remaining space splits 3:2 between idea and task text (the result takes
 * 1 share): the idea is the line people read while task commands rarely
 * fill their own share, and the unused share flows back — at a 1440px
 * window (1060px row) 2:3 left 15 of 80 ideas fully visible, 3:2 shows 23,
 * with fully visible task texts 41 → 38. In the two-line form the second
 * line splits by content — the task side takes what it needs (at most 75%),
 * the result side takes the rest. The first line carries the step's count
 * marks (failure,
 * facts, handoffs, artifacts) at the idea cell's end: the idea text truncates
 * before the counts shrink, and a step with no idea but with counts keeps the
 * line (time + counts); the one-line form keeps the empty idea slot so the
 * columns stay aligned.
 */
function StepRow({
  step,
  open,
  detailId,
  live,
  onToggle,
}: {
  step: ProcessStep
  open: boolean
  detailId: string
  /** The run's live state, passed for the last step while running. */
  live?: 'wait' | 'progress'
  onToggle: () => void
}) {
  const task: ProcessTask | undefined = step.tasks[0]
  const resultSummary = taskResultSummary(task?.result)
  const failed = step.tasks.some((t) => t.result?.ok === false)
  const settled = step.tasks.some((t) => t.result)
  const duration = taskDuration(task?.result?.duration_ms)
  // The row's count marks: failed tasks, facts, handoffs, artifacts —
  // zero reads as nothing. They sit at the end of the FIRST line (the idea
  // cell), never in the task's line: that line already carries enough chips
  // that counts squeezed the task text away (measured: 316px of a 465px row).
  const counts: string[] = []
  const failedCount = step.tasks.filter((t) => t.result?.ok === false).length
  if (failedCount) counts.push(`失败 ${failedCount}`)
  if (step.facts.length) counts.push(`事实 ${step.facts.length}`)
  if (step.handoffs.length) counts.push(`交接 ${step.handoffs.length}`)
  if (step.artifacts.length) counts.push(`产出 ${step.artifacts.length}`)
  return (
    <button
      type="button"
      id={`process-step-row-${step.id}`}
      onClick={onToggle}
      aria-expanded={open}
      aria-controls={detailId}
      className={`grid w-full grid-cols-[auto_1fr] items-baseline gap-x-2.5 gap-y-1.5 px-3.5 py-2.5 text-left transition-colors @4xl:flex @4xl:items-center @4xl:gap-3 ${
        open ? 'bg-surface-2/50' : 'hover:bg-surface-2/50'
      }`}
    >
      <span className="flex items-center gap-1.5 @4xl:contents">
        {open ? (
          <ChevronDown className="size-3.5 flex-none text-ink-3" aria-hidden="true" />
        ) : (
          <ChevronRight className="size-3.5 flex-none text-ink-3" aria-hidden="true" />
        )}
        <span className="zrcin-mono flex-none text-caption text-ink-3">{hhmm(step.at)}</span>
      </span>
      <span
        className={`flex min-w-0 flex-[3_1_0%] items-baseline gap-1.5 ${step.idea || counts.length ? '' : 'hidden @4xl:flex'}`}
      >
        <span className="zrcin-break min-w-0 flex-1 truncate text-ui text-ink-1">{step.idea}</span>
        {counts.map((mark) => (
          <Mark key={mark}>{mark}</Mark>
        ))}
      </span>
      {(task || settled || live) && (
        <span className="col-start-2 flex min-w-0 flex-col items-stretch gap-y-1 @2xl:flex-row @2xl:items-center @2xl:gap-x-3 @4xl:contents">
          {live === 'wait' && (
            <span className="flex min-w-0 items-center gap-2 @2xl:flex-[1_1_0%] @4xl:contents">
              <LiveDot />
              <span className="min-w-0 truncate text-caption text-ink-3">等模型…</span>
            </span>
          )}
          {task && (
            <span className="flex min-w-0 items-baseline gap-1.5 @2xl:flex-[0_1_auto] @2xl:max-w-[75%] @4xl:contents">
              <span className="zrcin-mono min-w-0 flex-[1_1_auto] @4xl:flex-[2_1_0%] truncate text-caption text-ink-2">
                {taskRowText(task.summary)}
              </span>
              {task.summary.target && (
                <span className="hidden @md:block zrcin-mono min-w-0 max-w-[10rem] @4xl:max-w-[15rem] truncate text-caption text-ink-3">→ {task.summary.target}</span>
              )}
              {task.summary.lines !== undefined && <Mark>{task.summary.lines} 行</Mark>}
              {task.summary.dir && <Mark mono>{task.summary.dir}</Mark>}
              {step.tasks.length > 1 && (
                <span className="flex-none text-eyebrow text-ink-3">+{step.tasks.length - 1}</span>
              )}
            </span>
          )}
          {live === 'progress' ? (
            <span className="flex min-w-0 items-center gap-2 @2xl:flex-[1_1_0%] @4xl:contents">
              <LiveDot />
              <span className="min-w-0 truncate text-caption text-ink-2">进行中</span>
            </span>
          ) : (
            settled && (
              <span className="flex min-w-0 items-center gap-2 @2xl:flex-[1_1_0%] @4xl:contents">
                {resultSummary && (
                  <span
                    className={`min-w-0 flex-1 truncate text-caption ${failed ? 'font-semibold text-destructive' : 'text-ink-2'}`}
                  >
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
                  ) : (
                    <Check className="size-3.5 text-success" aria-hidden="true" />
                  )}
                </span>
              </span>
            )
          )}
        </span>
      )}
    </button>
  )
}

// --- the conclusion ---------------------------------------------------------

/** The run's status word. A running session always reads 进行中 — its failed
 *  tasks live in the number line; 「N 次失败」 is a word for ended runs that
 *  did not fail outright. With no run at all the panel makes no claim it
 *  cannot back (an exec session always has one in practice). The `failed`
 *  flag marks the word that already IS the failure count — the number line
 *  must not repeat it. */
const runStatusWord = (
  status: string | undefined,
  failedTasks: number,
  running: boolean,
): { label: string; cls: string; failed?: boolean } | undefined => {
  if (status === 'failed') return { label: '失败', cls: 'text-destructive' }
  if (status === 'canceled') return { label: '已取消', cls: 'text-destructive' }
  const inFlight = status === 'running' || (status === undefined && running)
  if (failedTasks > 0 && !inFlight) return { label: `${failedTasks} 次失败`, cls: 'text-destructive', failed: true }
  if (inFlight) return { label: '进行中', cls: 'text-success' }
  if (status === 'done') return { label: '已完成', cls: 'text-success' }
  if (status === undefined) return undefined
  return { label: status, cls: 'text-ink-2' }
}

/** The top panel: status word, the run's key numbers, the settlement line, then
 *  the conclusion — the last model text, or the last problem when the run left
 *  no text, or the plain statement that there is none. The closing reasoning is
 *  behind its own disclosure. 只看失败 is a pressed-state toggle: it filters the
 *  step list only, never the conclusion or the facts. */
function ConclusionPanel({ process, run, facts, running, failedOnly, onFailedOnly }: {
  process: Process
  run?: Run
  facts: IntentFactsSummary | null
  running: boolean
  failedOnly: boolean
  onFailedOnly: () => void
}) {
  const [reasoningOpen, setReasoningOpen] = useState(false)
  const totals = process.totals
  const conclusion = process.conclusion
  // The journal's problems in order, prelude first; the last one stands in for
  // the missing conclusion text.
  const problems = [...(process.prelude?.problems ?? []), ...process.steps.flatMap((s) => s.problems)]
  const lastProblem = problems[problems.length - 1]
  // 已结束且有结束类别的运行：类别就是状态词（状态 + 产出各半），不再把裸状态
  // 重复一遍；任务失败数不丢——numbers 行的「（失败 N）」接住它。没有类别
  // （在跑，或没有结算记录的旧行）沿用原状态词，不冒充产出判断。
  const category = run && run.status !== 'running' ? outcomeCategory(run) : ''
  const status =
    category
      ? { label: outcomeLabel(category), cls: outcomeClass(category), failed: false }
      : runStatusWord(run?.status, totals.failedTasks, running)
  const numbers = [
    `${totals.steps} 步`,
    `任务 ${totals.tasks}${totals.failedTasks && !status?.failed ? `（失败 ${totals.failedTasks}）` : ''}`,
    `事实 ${facts ? facts.active : '—'}/${facts ? facts.total : '—'}`,
    `证据 ${facts?.evidence ?? 0} 条`,
    `等模型 ${formatMs(totals.llmMs)} / 执行 ${formatMs(totals.toolMs)}`,
  ].join(' · ')
  return (
    <div className="overflow-hidden rounded-lg border border-hairline bg-card">
      <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1 px-3.5 py-2 text-caption">
        {status && <b className={`flex-none font-semibold ${status.cls}`}>{status.label}</b>}
        <span className="min-w-0 text-ink-2">{numbers}</span>
        {/* 只看失败 renders only when it could keep at least one step: on a
            session with nothing to filter it would just empty the list. */}
        {process.steps.some(stepWorthFailing) && (
          <button
            type="button"
            aria-pressed={failedOnly}
            className={`ml-auto flex-none rounded border px-2 py-px transition-colors ${
              failedOnly ? 'border-primary/35 bg-primary/12 text-primary' : 'border-hairline text-ink-3 hover:bg-surface-2/50'
            }`}
            onClick={onFailedOnly}
          >
            只看失败
          </button>
        )}
      </div>
      {/* 结算记录是运行怎么结束和它留下了什么的会合点：一行计数，只在运行结束
          后出现；没有记录的旧行写「没有记录」，不写全零。 */}
      {run && run.status !== 'running' && (
        <div className="flex flex-wrap items-baseline gap-x-2.5 gap-y-1 border-t border-hairline px-3.5 py-1.5 text-caption">
          <span className="zrcin-eyebrow flex-none">结算</span>
          <span className="zrcin-mono zrcin-break min-w-0 text-ink-2">{settleLine(run.settle)}</span>
        </div>
      )}
      {conclusion?.text ? (
        <div className="px-3.5 pb-3.5">
          {/* While the run is going this text is just the model's most recent
              words, not the conclusion — the label says which it is. */}
          <div className="zrcin-eyebrow mb-1.5">{running ? '最近的模型文本' : '结论'}</div>
          <div className="zrcin-break text-ui text-ink-1">
            <MiniMarkdown text={conclusion.text} />
          </div>
          {conclusion.reasoning && (
            <>
              <button
                type="button"
                aria-expanded={reasoningOpen}
                aria-controls="process-conclusion-reasoning"
                className="mt-1 flex items-center gap-1 text-caption text-ink-3"
                onClick={() => setReasoningOpen((v) => !v)}
              >
                {reasoningOpen ? (
                  <ChevronDown className="size-3.5 flex-none" aria-hidden="true" />
                ) : (
                  <ChevronRight className="size-3.5 flex-none" aria-hidden="true" />
                )}
                收尾想法
              </button>
              <div id="process-conclusion-reasoning" hidden={!reasoningOpen}>
                {reasoningOpen && (
                  <div className="zrcin-break zrcin-scroll mt-1 max-h-[320px] overflow-y-auto whitespace-pre-wrap text-caption leading-relaxed text-ink-2">
                    {conclusion.reasoning}
                  </div>
                )}
              </div>
            </>
          )}
        </div>
      ) : lastProblem ? (
        <div className="px-3.5 pb-3.5">
          <div className="zrcin-eyebrow mb-1.5">最后一条问题</div>
          <div className={`flex items-baseline gap-1.5 text-caption ${lastProblem.tone === 'error' ? 'text-destructive' : 'text-warning'}`}>
            {lastProblem.tone === 'error' ? (
              <X className="size-3.5 flex-none translate-y-px" aria-hidden="true" />
            ) : (
              <TriangleAlert className="size-3.5 flex-none translate-y-px" aria-hidden="true" />
            )}
            <span className="zrcin-break min-w-0">{lastProblem.text}</span>
          </div>
        </div>
      ) : (
        <div className="px-3.5 pb-3.5 text-caption text-ink-3">没有结论文本</div>
      )}
    </div>
  )
}

// --- the facts --------------------------------------------------------------

/** The intent's declared facts, one row each — 结论下面的产出清单, and the
 *  only place a fact appears: premises, withdrawn rows and rows no step can
 *  claim all live here with their marks (前提 / 已撤回 / 未归属步骤, the last
 *  read from process.summaryFacts, not re-derived). A row a step can claim
 *  (its id is in that step's facts) is a button that opens and centers that
 *  step (结论 → 过程取证); the other rows are not clickable. */
function FactsList({ rows, steps, summaryIds, onJump }: {
  rows: IntentFactRow[]
  steps: ProcessStep[]
  summaryIds: ReadonlySet<string>
  onJump: (stepId: string) => void
}) {
  const anchorOf = new Map<string, string>()
  for (const step of steps) for (const row of step.facts) anchorOf.set(row.id, step.id)
  // A long list would push the process off the first screen: show the first
  // six rows, keep the rest behind the footer toggle.
  const [showAll, setShowAll] = useState(false)
  const rest = rows.slice(6)
  const line = (row: IntentFactRow) => (
    <>
      <span className="zrcin-break min-w-0 flex-1 truncate text-ui text-ink-1">{row.title}</span>
      {row.role === 'premise' && <Mark>前提</Mark>}
      {row.withdrawn && <span className="flex-none text-eyebrow italic text-ink-3">已撤回</span>}
      {row.role !== 'premise' && summaryIds.has(row.id) && <Mark>未归属步骤</Mark>}
      <span className="flex-none text-eyebrow text-ink-3">{row.evidence} 条证据</span>
    </>
  )
  return (
    <div className="overflow-hidden rounded-lg border border-hairline bg-card">
      <div className="zrcin-eyebrow border-b border-hairline px-3.5 pb-1.5 pt-2">登记的事实</div>
      <div className="flex flex-col gap-0.5 px-3.5 py-2">
        {rows.slice(0, 6).map((row) => {
          const stepId = anchorOf.get(row.id)
          const dim = row.withdrawn ? ' opacity-55' : ''
          return stepId ? (
            <button
              key={row.id}
              type="button"
              aria-label={`跳到登记「${row.title}」的那一步`}
              className={`flex min-w-0 items-baseline gap-2 rounded px-1 py-0.5 text-left transition-colors hover:bg-surface-2/50${dim}`}
              onClick={() => onJump(stepId)}
            >
              {line(row)}
            </button>
          ) : (
            <div key={row.id} className={`flex min-w-0 items-baseline gap-2 px-1 py-0.5${dim}`}>
              {line(row)}
            </div>
          )
        })}
      </div>
      {rest.length > 0 && (
        <>
          <div id="process-facts-rest" hidden={!showAll}>
            {showAll && (
              <div className="flex flex-col gap-0.5 border-t border-hairline px-3.5 py-2">
                {rest.map((row) => {
                  const stepId = anchorOf.get(row.id)
                  const dim = row.withdrawn ? ' opacity-55' : ''
                  return stepId ? (
                    <button
                      key={row.id}
                      type="button"
                      aria-label={`跳到登记「${row.title}」的那一步`}
                      className={`flex min-w-0 items-baseline gap-2 rounded px-1 py-0.5 text-left transition-colors hover:bg-surface-2/50${dim}`}
                      onClick={() => onJump(stepId)}
                    >
                      {line(row)}
                    </button>
                  ) : (
                    <div key={row.id} className={`flex min-w-0 items-baseline gap-2 px-1 py-0.5${dim}`}>
                      {line(row)}
                    </div>
                  )
                })}
              </div>
            )}
          </div>
          <button
            type="button"
            aria-expanded={showAll}
            aria-controls="process-facts-rest"
            className="flex w-full items-center gap-1.5 border-t border-hairline px-3.5 py-1.5 text-left text-caption text-ink-3 transition-colors hover:bg-surface-2/50"
            onClick={() => setShowAll((v) => !v)}
          >
            {showAll ? (
              <ChevronDown className="size-3.5 flex-none" aria-hidden="true" />
            ) : (
              <ChevronRight className="size-3.5 flex-none" aria-hidden="true" />
            )}
            {showAll ? '收起' : `展开其余 ${rest.length} 条`}
          </button>
        </>
      )}
    </div>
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

/** A step the 只看失败 filter keeps: it has a failed task or a problem. */
const stepWorthFailing = (step: ProcessStep): boolean =>
  step.tasks.some((t) => t.result?.ok === false) || step.problems.length > 0

/** The live state of the run's last step: waiting for its first model message,
 *  or executing a task that has no result yet. Undefined when nothing is in
 *  flight (the step settled; the next model request has not arrived). */
const liveState = (step: ProcessStep | undefined): 'wait' | 'progress' | undefined => {
  if (!step) return undefined
  if (!step.narrative && !step.tasks.length) return 'wait'
  if (step.tasks.length && step.tasks.some((t) => !t.result)) return 'progress'
  return undefined
}

/** The pulsing dot of a live state (进行中 feedback, motion-safe by house rule). */
const LiveDot = () => <span className="size-2 flex-none rounded-full bg-info motion-safe:animate-pulse" aria-hidden="true" />

/** The earliest event time inside a step's content — the 开场 row's time, since
 *  the prelude bucket carries none of its own. */
const earliestAt = (step: ProcessStep): string | undefined => {
  const times = [
    ...step.tasks.map((t) => t.call.at),
    ...step.handoffs.map((h) => h.at),
    ...step.artifacts.map((a) => a.at),
    ...step.problems.map((p) => p.at),
    ...step.states.map((s) => s.at),
  ].filter((at): at is string => typeof at === 'string' && !Number.isNaN(Date.parse(at)))
  if (!times.length) return undefined
  return times.reduce((min, at) => (Date.parse(at) < Date.parse(min) ? at : min))
}

export function ProcessView({ process, run, facts, events, running }: ProcessViewProps) {
  const [openId, setOpenId] = useState<string | null>(null)
  const [failedOnly, setFailedOnly] = useState(false)
  // 开场 is the list's first row, the exact same row and expansion as a step —
  // not a block of its own (152 real journals have none; its use is a session
  // that went wrong before step one). The idea slot reads 开场; the time comes
  // from the row itself (absent on the prelude bucket → an empty cell).
  const preludeRow = process.prelude
    ? { ...process.prelude, id: 'prelude', idea: '开场', at: earliestAt(process.prelude) }
    : null
  const allRows = preludeRow ? [preludeRow, ...process.steps] : process.steps
  const visibleRows = failedOnly ? allRows.filter(stepWorthFailing) : allRows
  // Fact-row jump: remember the target step, then scroll AFTER React has
  // rendered that step expanded — scrolling inside the click handler is a
  // no-op (the expansion is still hidden when the handler runs). The target
  // is the step's ROW button, not the hidden region. Without a document
  // (react-test-renderer) there is nothing to scroll.
  const [jumpTarget, setJumpTarget] = useState<string | null>(null)
  useEffect(() => {
    if (!jumpTarget || typeof document === 'undefined') return
    document.getElementById(`process-step-row-${jumpTarget}`)?.scrollIntoView({ block: 'center' })
    setJumpTarget(null)
  }, [jumpTarget])
  const jumpToStep = (stepId: string): void => {
    setJumpTarget(stepId)
    setOpenId(stepId)
    // 只看失败 would keep hiding the target step: turn the filter off first.
    const step = process.steps.find((s) => s.id === stepId)
    if (step && !stepWorthFailing(step)) setFailedOnly(false)
  }
  // The live state rides on the last step; the status bar repeats it at the
  // bottom of the scroll area while the run is going (等模型… / 进行中).
  const lastStep = process.steps[process.steps.length - 1]
  const live = running ? liveState(lastStep) : undefined
  const liveWord = live === 'wait' ? '等模型…' : '进行中'
  const liveTask = lastStep?.tasks.find((t) => !t.result)
  const liveText = liveTask ? taskRowText(liveTask.summary) : (lastStep?.idea ?? '')
  return (
    <div className="@container flex flex-col gap-2.5 px-5 pb-4 pt-3">
      <ConclusionPanel
        process={process}
        run={run}
        facts={facts}
        running={running}
        failedOnly={failedOnly}
        onFailedOnly={() => setFailedOnly((v) => !v)}
      />
      {facts && facts.rows.length > 0 && (
        <FactsList
          rows={facts.rows}
          steps={process.steps}
          summaryIds={new Set(process.summaryFacts.map((row) => row.id))}
          onJump={jumpToStep}
        />
      )}
      {!process.steps.length && !process.prelude && (
        <div className="px-5 py-10 text-center text-caption text-ink-3">该会话还没有执行记录</div>
      )}
      {visibleRows.length > 0 && (
        <div className="divide-y divide-hairline overflow-hidden rounded-lg border border-hairline bg-card">
          {visibleRows.map((step) => {
            const open = openId === step.id
            const detailId = `process-step-${step.id}`
            return (
              <div key={step.id}>
                <StepRow
                  step={step}
                  open={open}
                  detailId={detailId}
                  live={running && lastStep && step.id === lastStep.id ? live : undefined}
                  onToggle={() => setOpenId((cur) => (cur === step.id ? null : step.id))}
                />
                <div id={detailId} role="region" aria-label={`${hhmm(step.at)} 这一步的展开区`} hidden={!open}>
                  {open && <StepDetail step={step} />}
                </div>
              </div>
            )
          })}
        </div>
      )}
      <EventStream events={events} running={running} runStatus={run?.status} />
      {running && lastStep && (
        <div
          role="status"
          className="sticky bottom-0 -mx-5 -mb-4 flex items-center gap-2.5 border-t border-hairline bg-card px-5 py-2 text-caption"
        >
          <LiveDot />
          <b className="flex-none font-semibold text-ink-2">{liveWord}</b>
          <span className="zrcin-mono flex-none text-ink-3">{hhmm(lastStep.at)}</span>
          {liveText && <span className="zrcin-break min-w-0 truncate text-ink-2">{liveText}</span>}
        </div>
      )}
    </div>
  )
}
