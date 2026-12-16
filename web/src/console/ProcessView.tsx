// The exec-session process view, wired in ConsoleView as the right column's
// only view: the conclusion panel on top, the intent's declared facts, then a
// flat list — one row per tool call, consecutive thinking merged into blocks,
// errors and warnings as their own rows — and the collapsed event stream at
// the bottom (4z，2026-12-16). The list reads the folded summary stream; a
// row's verbatim trail is fetched through the raw range endpoint only when the
// row expands, and the fetch is cached. Everything on the page comes from the
// process model's output — no content is invented here: an absent thought,
// output or handoff renders as nothing, never as placeholder text.

import { useEffect, useState } from 'react'
import { Check, ChevronDown, ChevronRight, Terminal, TriangleAlert, Wrench, X } from 'lucide-react'
import type { Event, Run } from '../lib/types.ts'
import { outcomeClass, outcomeLabel, outcomeCategory, settleLine } from '../lib/kalman.ts'
import { api } from '../lib/api.ts'
import type { IntentFactsSummary, IntentFactRow } from '../lib/intent-detail.ts'
import { MiniMarkdown } from '../components/MiniMarkdown.tsx'
import { hhmm } from './model.ts'
import { buildProcess, formatMs, taskDuration } from './process.ts'
import type { ProcessStep, SummaryItem, SummaryProcess, SummaryTool } from './process.ts'

export interface ProcessViewProps {
  /** The run whose journal the stream tails; the expansion fetches its ranges. */
  runID: string
  process: SummaryProcess
  run?: Run
  /** The intent's fact rows: the facts list under the conclusion. */
  facts: IntentFactsSummary | null
  /** The folded stream frames, for the event stream at the bottom. */
  events: Event[]
  /** run.status === 'running'. */
  running: boolean
}

/** The row's task text: the args first line when present, else the tool name. */
const toolRowText = (item: SummaryTool): string => item.argsLine || item.tool

// --- the expanded row --------------------------------------------------------

/** A small line mark: durations, +N. Below @md (28rem) the cap tightens to
 *  6rem — at row widths under 448px a full-width chip squeezed the row text
 *  away (UI DESIGN §6 会话页三档宽度规则). */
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

/** The recessed well a task's command, arguments and output sit in: mono,
 *  wrapping, internally scrollable when tall. */
const WELL =
  'zrcin-mono zrcin-break zrcin-scroll overflow-y-auto whitespace-pre-wrap rounded-md px-2.5 py-1.5 text-caption leading-relaxed'

/** One task inside the expansion: summary line, the full command or arguments,
 *  the requests it made, the full output. Failed output gets the destructive
 *  frame — the row above still carries the readable 失败 word. */
function TaskBlock({ step }: { step: ProcessStep }) {
  return (
    <div className="flex flex-col gap-2.5">
      {step.tasks.map((task, i) => {
        const failed = task.result?.ok === false
        const duration = taskDuration(task.result?.duration_ms)
        const call = task.call
        return (
          <div key={i} className="flex min-w-0 flex-col gap-1.5">
            <div className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5">
              <span className="flex items-baseline gap-1.5">
                {call.kind === 'tool_call' ? (
                  <Terminal className="size-3.5 flex-none translate-y-px text-ink-3" aria-hidden="true" />
                ) : (
                  <Wrench className="size-3.5 flex-none translate-y-px text-ink-3" aria-hidden="true" />
                )}
                <span className="zrcin-mono flex-none text-caption font-semibold text-ink-1">{call.tool}</span>
              </span>
              {duration && <Mark mono>{duration}</Mark>}
            </div>
            {Boolean(call.raw) && (
              <pre className={`${WELL} max-h-[320px] bg-surface-2 text-ink-2`}>
                {String((call.raw as { tool_call?: { arguments?: string } }).tool_call?.arguments ?? '') || ''}
              </pre>
            )}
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
      })}
    </div>
  )
}

/** The expanded body of one row: the verbatim journal slice, parsed by the
 *  same raw-pass the whole journal used to go through, so the narrative and
 *  the full tool output read exactly as they were written. */
function StepDetail({ steps }: { steps: ProcessStep[] }) {
  return (
    <div className="flex flex-col gap-3 bg-surface-2/50 px-3.5 pb-3.5 pt-1">
      {steps.map((step) => (
        <FragmentDetail key={step.id} step={step} />
      ))}
    </div>
  )
}

function FragmentDetail({ step }: { step: ProcessStep }) {
  return (
    <>
      {step.narrative && (
        <Section label={step.fromReasoning ? '想法（模型思考原文）' : '想法'}>
          <div className="zrcin-break zrcin-scroll max-h-[320px] overflow-y-auto whitespace-pre-wrap text-ui leading-relaxed text-ink-2">
            {step.narrative}
          </div>
        </Section>
      )}
      {step.tasks.length > 0 && (
        <Section label="任务">
          <TaskBlock step={step} />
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
      {step.facts.length > 0 && (
        <Section label="登记的事实">
          <div className="flex flex-col gap-1">
            {step.facts.map((row) => (
              <FactRow key={row.id} row={row} />
            ))}
          </div>
        </Section>
      )}
    </>
  )
}

/** One ledger fact: title, evidence count, the withdrawal mark. Withdrawn rows
 *  dim but stay readable — they are audit material. */
function FactRow({ row }: { row: IntentFactRow }) {
  return (
    <div className={`flex min-w-0 items-baseline gap-2 ${row.withdrawn ? 'opacity-55' : ''}`}>
      <span className="zrcin-break min-w-0 flex-1 text-ui text-ink-1">{row.title}</span>
      {row.withdrawn && <span className="flex-none text-eyebrow italic text-ink-3">已撤回</span>}
      <span className="flex-none text-eyebrow text-ink-3">{row.evidence} 条证据</span>
    </div>
  )
}

/** The verbatim slice behind one row, fetched on first expand and cached.
 *  state 'error' carries the server's own reason; nothing is invented. */
type RawSlice =
  | { state: 'loading' }
  | { state: 'error'; message: string }
  | { state: 'ready'; steps: ProcessStep[] }

function useRawSlice(runID: string, item: SummaryItem | null): RawSlice | undefined {
  const [slices, setSlices] = useState<Map<string, RawSlice>>(new Map())
  const key = item ? `${item.from}:${item.to}` : ''
  useEffect(() => {
    if (!item || !key || slices.has(key)) return
    setSlices((prev) => new Map(prev).set(key, { state: 'loading' }))
    let alive = true
    void api
      .runEventRange(runID, item.from, item.to)
      .then(({ events }) => {
        if (!alive) return
        // The same raw pass the whole journal used to take: narrative, task
        // arguments, output and handoffs all read from the verbatim events.
        const process = buildProcess(events.map(({ event }) => event), [])
        const steps = [...(process.prelude ? [process.prelude] : []), ...process.steps]
        setSlices((prev) => new Map(prev).set(key, { state: 'ready', steps }))
      })
      .catch((e: unknown) => {
        if (!alive) return
        setSlices((prev) =>
          new Map(prev).set(key, { state: 'error', message: e instanceof Error ? e.message : String(e) }),
        )
      })
    return () => {
      alive = false
    }
    // slices 在依赖里会让成功的写入触发重取；key 唯一确定这一条。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [runID, key])
  return key ? slices.get(key) : undefined
}

// --- the flat rows -----------------------------------------------------------

/**
 * One tool call as a row: a disclosure button whose layout is three-tier by
 * container width (UI DESIGN §6 会话页). At @4xl everything shares one line —
 * tool, arguments first line, duration, then the success/fail mark at the
 * end; from @2xl the arguments take a second indented line; below that they
 * stack. Every line fills the row width and text truncates inside its own
 * slot, priority to the arguments text over the marks; the mark chips cap at
 * 6rem below @md. 失败 reads as a word, not only a color; the running pulse
 * carries motion-safe.
 */
function ToolRow({
  item,
  open,
  detailId,
  onToggle,
}: {
  item: SummaryTool
  open: boolean
  detailId: string
  onToggle: () => void
}) {
  const pending = item.ok === undefined && !item.resultMissing
  const failed = item.ok === false || Boolean(item.resultMissing)
  const duration = taskDuration(item.durationMs)
  return (
    <>
      <button
        type="button"
        id={`process-row-${item.id}`}
        onClick={onToggle}
        aria-expanded={open}
        aria-controls={detailId}
        className={`grid w-full grid-cols-[auto_1fr] items-baseline gap-x-2.5 gap-y-1 px-3.5 py-2.5 text-left transition-colors @4xl:flex @4xl:items-center @4xl:gap-3 ${
          open ? 'bg-surface-2/50' : 'hover:bg-surface-2/50'
        }`}
      >
        <span className="flex items-center gap-1.5 @4xl:contents">
          {open ? (
            <ChevronDown className="size-3.5 flex-none text-ink-3" aria-hidden="true" />
          ) : (
            <ChevronRight className="size-3.5 flex-none text-ink-3" aria-hidden="true" />
          )}
          <Terminal className="size-3.5 flex-none text-ink-3" aria-hidden="true" />
        </span>
        <span className="flex min-w-0 flex-col items-stretch gap-y-1 @2xl:flex-row @2xl:items-center @2xl:gap-x-3 @4xl:contents">
          <span className="flex min-w-0 items-baseline gap-1.5 @2xl:flex-[0_1_auto] @2xl:max-w-[75%] @4xl:contents">
            <span className="zrcin-mono flex-none text-caption font-semibold text-ink-1">{item.tool}</span>
            {item.argsLine && (
              <span className="zrcin-mono zrcin-break min-w-0 flex-1 truncate text-caption text-ink-2">{item.argsLine}</span>
            )}
          </span>
          <span className="flex min-w-0 items-center gap-2 @2xl:flex-[1_1_0%] @2xl:justify-end @4xl:contents">
            {pending && (
              <span className="flex-none text-caption text-info">
                <LiveDot /> 进行中
              </span>
            )}
            {item.resultMissing && <span className="flex-none text-caption text-warning">未返回</span>}
            {duration && <Mark mono>{duration}</Mark>}
            {item.ok !== undefined && (
              <span className="flex-none">
                {failed ? (
                  <span className="flex items-center gap-1 text-destructive">
                    <X className="size-3.5" aria-hidden="true" />
                    <span className="text-caption font-semibold">失败</span>
                  </span>
                ) : (
                  <Check className="size-3.5 text-success" aria-hidden="true" />
                )}
              </span>
            )}
          </span>
        </span>
      </button>
    </>
  )
}

/** One thinking block: the model's reasoning (or mid-run writing) as it
 *  streamed, folded to its first line; the verbatim text is one expand away. */
function ThoughtRow({
  item,
  open,
  detailId,
  onToggle,
}: {
  item: Extract<SummaryItem, { kind: 'thought' }>
  open: boolean
  detailId: string
  onToggle: () => void
}) {
  const firstLine = item.text.split('\n').find((line) => line.trim()) ?? ''
  return (
    <>
      <button
        type="button"
        id={`process-row-${item.id}`}
        onClick={onToggle}
        aria-expanded={open}
        aria-controls={detailId}
        className={`flex w-full items-center gap-2.5 px-3.5 py-2 text-left transition-colors ${
          open ? 'bg-surface-2/50' : 'hover:bg-surface-2/50'
        }`}
      >
        {open ? (
          <ChevronDown className="size-3.5 flex-none text-ink-3" aria-hidden="true" />
        ) : (
          <ChevronRight className="size-3.5 flex-none text-ink-3" aria-hidden="true" />
        )}
        <span className="flex-none text-eyebrow text-ink-3">{item.role === 'reasoning' ? '想法' : '模型文本'}</span>
        <span className="zrcin-break min-w-0 flex-1 truncate text-caption text-ink-3">{firstLine}</span>
      </button>
    </>
  )
}

function ProblemRow({ item }: { item: Extract<SummaryItem, { kind: 'problem' }> }) {
  return (
    <div className="flex items-baseline gap-2 px-3.5 py-2 text-caption">
      {item.tone === 'error' ? (
        <X className="size-3.5 flex-none translate-y-px text-destructive" aria-hidden="true" />
      ) : (
        <TriangleAlert className="size-3.5 flex-none translate-y-px text-warning" aria-hidden="true" />
      )}
      <span className={`zrcin-break min-w-0 flex-1 ${item.tone === 'error' ? 'text-destructive' : 'text-warning'}`}>
        {item.text}
      </span>
    </div>
  )
}

// --- the conclusion ---------------------------------------------------------

/** The run's status word. A running session always reads 进行中 — its failed
 *  tasks live in the number line; 「N 次失败」 is a word for ended runs that
 *  did not fail outright. With no run at all the panel makes no claim it
 *  cannot back. The `failed` flag marks the word that already IS the failure
 *  count — the number line must not repeat it. */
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
 *  row list only, never the conclusion or the facts. */
function ConclusionPanel({ process, run, facts, running, failedOnly, onFailedOnly }: {
  process: SummaryProcess
  run?: Run
  facts: IntentFactsSummary | null
  running: boolean
  failedOnly: boolean
  onFailedOnly: () => void
}) {
  const [reasoningOpen, setReasoningOpen] = useState(false)
  const totals = process.totals
  const conclusion = process.conclusion
  const lastProblem = [...process.items].reverse().find((item) => item.kind === 'problem')
  // 已结束且有结束类别的运行：类别就是状态词（状态 + 产出各半），不再把裸状态
  // 重复一遍；任务失败数不丢——numbers 行的「（失败 N）」接住它。没有类别
  // （在跑，或没有结算记录的旧行）沿用原状态词，不冒充产出判断。
  const category = run && run.status !== 'running' ? outcomeCategory(run) : ''
  const status =
    category
      ? { label: outcomeLabel(category), cls: outcomeClass(category), failed: false }
      : runStatusWord(run?.status, totals.failedTools, running)
  const numbers = [
    `工具 ${totals.tools}${totals.failedTools && !status?.failed ? `（失败 ${totals.failedTools}）` : ''}`,
    `事实 ${facts ? facts.active : '—'}/${facts ? facts.total : '—'}`,
    `证据 ${facts?.evidence ?? 0} 条`,
    `执行 ${formatMs(totals.toolMs)}`,
  ].join(' · ')
  return (
    <div className="overflow-hidden rounded-lg border border-hairline bg-card">
      <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1 px-3.5 py-2 text-caption">
        {status && <b className={`flex-none font-semibold ${status.cls}`}>{status.label}</b>}
        <span className="min-w-0 text-ink-2">{numbers}</span>
        {/* 只看失败 renders only when it could keep at least one row: on a
            session with nothing to filter it would just empty the list. */}
        {process.items.some(itemWorthFailing) && (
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
      ) : lastProblem && lastProblem.kind === 'problem' ? (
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
 *  only place a fact appears: premises, withdrawn rows and rows nothing in
 *  this view can anchor all live here with their marks (前提 / 已撤回). */
function FactsList({ rows }: { rows: IntentFactRow[] }) {
  // A long list would push the process off the first screen: show the first
  // six rows, keep the rest behind the footer toggle.
  const [showAll, setShowAll] = useState(false)
  const rest = rows.slice(6)
  const line = (row: IntentFactRow) => (
    <>
      <span className="zrcin-break min-w-0 flex-1 truncate text-ui text-ink-1">{row.title}</span>
      {row.role === 'premise' && <Mark>前提</Mark>}
      {row.withdrawn && <span className="flex-none text-eyebrow italic text-ink-3">已撤回</span>}
      <span className="flex-none text-eyebrow text-ink-3">{row.evidence} 条证据</span>
    </>
  )
  const rowEl = (row: IntentFactRow) => (
    <div key={row.id} className={`flex min-w-0 items-baseline gap-2 px-1 py-0.5${row.withdrawn ? ' opacity-55' : ''}`}>
      {line(row)}
    </div>
  )
  return (
    <div className="overflow-hidden rounded-lg border border-hairline bg-card">
      <div className="zrcin-eyebrow border-b border-hairline px-3.5 pb-1.5 pt-2">登记的事实</div>
      <div className="flex flex-col gap-0.5 px-3.5 py-2">{rows.slice(0, 6).map(rowEl)}</div>
      {rest.length > 0 && (
        <>
          <div id="process-facts-rest" hidden={!showAll}>
            {showAll && (
              <div className="flex flex-col gap-0.5 border-t border-hairline px-3.5 py-2">{rest.map(rowEl)}</div>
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

/** The journal's folded frames, collapsed by default. Every frame one row —
 *  a folded turn shows its role and merged text, a tool_summary its tool and
 *  duration. 原文区间在上方各行的展开里取，这里只做帧的清单。 */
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
  const tools = events.filter((e) => e.kind === 'tool_summary').length
  const failed = events.filter((e) => e.kind === 'tool_summary' && e.ok === false).length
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
          {events.length} 条 · 工具 {tools} 次
        </span>
        <span className={`text-caption font-semibold ${summary.cls}`}>{summary.label}</span>
      </button>
      <div id="process-events" hidden={!open}>
        {open && (
          <div className="border-t border-hairline px-3.5 py-2">
            {events.map((e, i) => {
              const label =
                e.kind === 'tool_summary'
                  ? `${e.tool} ${e.arguments ?? ''}${e.result_missing ? ' ·未返回' : ''}`
                  : e.role
                    ? `${e.role}: ${(e.text ?? '').slice(0, 120)}`
                    : (e.text ?? e.tool ?? '').slice(0, 120)
              return (
                <div
                  key={e.line ?? e.event_id ?? i}
                  className={`zrcin-mono flex items-center gap-2 rounded-md px-2 py-0.5 text-caption text-ink-2 hover:bg-surface-2 ${e.folded ? 'opacity-60' : ''}`}
                >
                  <span className="w-28 flex-none text-ink-3">
                    {e.kind}
                    {e.folded ? ' ·折叠' : ''}
                  </span>
                  <span className="zrcin-break min-w-0 flex-1 truncate">{label}</span>
                  <span className="flex-none text-ink-3">{e.line ?? ''}</span>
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

/** A row the 只看失败 filter keeps: a failed tool or a problem. */
const itemWorthFailing = (item: SummaryItem): boolean =>
  item.kind === 'problem' || (item.kind === 'tool' && (item.ok === false || Boolean(item.resultMissing)))

/** The live word of a running run: executing a tool that has no result yet is
 *  进行中, anything else is waiting for the model. */
const liveState = (items: readonly SummaryItem[]): 'wait' | 'progress' => {
  const last = items[items.length - 1]
  return last && last.kind === 'tool' && last.ok === undefined && !last.resultMissing ? 'progress' : 'wait'
}

/** The pulsing dot of a live state (进行中 feedback, motion-safe by house rule). */
const LiveDot = () => <span className="size-2 flex-none rounded-full bg-info motion-safe:animate-pulse" aria-hidden="true" />

/** One flat row plus its expansion region: the shared open/cache machinery. */
function SummaryRow({
  item,
  open,
  runID,
  onToggle,
}: {
  item: SummaryItem
  open: boolean
  runID: string
  onToggle: () => void
}) {
  const detailId = `process-row-detail-${item.id}`
  const slice = useRawSlice(runID, open ? item : null)
  return (
    <div>
      {item.kind === 'tool' ? (
        <ToolRow item={item} open={open} detailId={detailId} onToggle={onToggle} />
      ) : item.kind === 'thought' ? (
        <ThoughtRow item={item} open={open} detailId={detailId} onToggle={onToggle} />
      ) : (
        <ProblemRow item={item} />
      )}
      {item.kind !== 'problem' && (
        <div id={detailId} role="region" aria-label="这一行的原文" hidden={!open}>
          {open &&
            (slice === undefined || slice.state === 'loading' ? (
              <div className="bg-surface-2/50 px-3.5 py-3 text-caption text-ink-3" aria-busy="true">
                取原文…
              </div>
            ) : slice.state === 'error' ? (
              <div className="bg-surface-2/50 px-3.5 py-3 text-caption text-destructive">{slice.message}</div>
            ) : slice.steps.length ? (
              <StepDetail steps={slice.steps} />
            ) : (
              <div className="bg-surface-2/50 px-3.5 py-3 text-caption text-ink-3">这一段没有可读的原文</div>
            ))}
        </div>
      )}
    </div>
  )
}

export function ProcessView({ runID, process, run, facts, events, running }: ProcessViewProps) {
  const [openId, setOpenId] = useState<string | null>(null)
  const [failedOnly, setFailedOnly] = useState(false)
  const visibleItems = failedOnly ? process.items.filter(itemWorthFailing) : process.items
  // The live word rides at the bottom of the scroll area while the run is
  // going (等模型… / 进行中), on the same state the rows read.
  const live = running ? liveState(process.items) : undefined
  const liveWord = live === 'wait' ? '等模型…' : '进行中'
  const liveItem = process.items[process.items.length - 1]
  const liveText = liveItem?.kind === 'tool' ? toolRowText(liveItem) : liveItem?.kind === 'thought' ? (liveItem.text.split('\n').find((l) => l.trim()) ?? '') : ''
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
      {facts && facts.rows.length > 0 && <FactsList rows={facts.rows} />}
      {!process.items.length && (
        <div className="px-5 py-10 text-center text-caption text-ink-3">该会话还没有执行记录</div>
      )}
      {visibleItems.length > 0 && (
        <div className="divide-y divide-hairline overflow-hidden rounded-lg border border-hairline bg-card">
          {visibleItems.map((item) => (
            <SummaryRow
              key={item.id}
              item={item}
              open={openId === item.id}
              runID={runID}
              onToggle={() => setOpenId((cur) => (cur === item.id ? null : item.id))}
            />
          ))}
        </div>
      )}
      <EventStream events={events} running={running} runStatus={run?.status} />
      {running && (
        <div
          role="status"
          className="sticky bottom-0 -mx-5 -mb-4 flex items-center gap-2.5 border-t border-hairline bg-card px-5 py-2 text-caption"
        >
          <LiveDot />
          <b className="flex-none font-semibold text-ink-2">{liveWord}</b>
          {liveText && <span className="zrcin-mono zrcin-break min-w-0 truncate text-ink-2">{liveText}</span>}
        </div>
      )}
    </div>
  )
}
