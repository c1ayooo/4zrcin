import { GoalEditorDialog } from '@/components/GoalEditorDialog'
import { useSessionState } from '@/lib/session-state'
import { SealGoalDialog } from '@/components/SealGoalDialog'
import { useEffect, useMemo, useRef, useState } from 'react'
import {
  Activity,
  Bot,
  ChevronDown,
  ChevronUp,
  CircleAlert,
  CircleCheck,
  CircleDashed,
  Flag,
  Network,
  Plus,
  ScrollText,
  Send,
  Server,
  ShieldCheck,
  Target,
  Terminal,
} from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  Checkbox,
  EmptyState,
  ListRow,
  Meter,
  SkeletonCard,
  StatTile,
  StatusIndicator,
} from '@cyber/ui'
import { cn } from '@cyber/theme'
import { Page, Panel } from '@/components/Page'
import { ChatComposer } from '@/components/ChatComposer'
import { CreateGoalDialog } from '@/components/CreateGoalDialog'
import { RetryIntentDialog } from '@/components/RetryIntentDialog'
import { StopIntentButton } from '@/components/StopIntentButton'
import { StopIntentDialog, type StopTarget } from '@/components/StopIntentDialog'
import { api } from '@/lib/api'
import { overviewAssetComposition } from '@/lib/asset-graph'
import { dispatchIntentBatch } from '@/lib/intent-dispatch'
import { DashboardToolbar, InsightFocusBoard } from '@/components/OverviewInsights'
import { CoordinationPanel } from '@/components/CoordinationPanel'
import { TREND_DAYS } from '@/lib/overview-insights'
import { PHASE_LABEL, deadlineLabel, isPhaseActive, phaseDetail, phaseOf } from '@/lib/decider'
import {
  fmtInt,
  fmtPercent,
  fmtSpan,
  fmtSpanCoarse,
  fmtTime,
  fmtUptime,
  frontierMarkers,
  frontierPremiseChangedText,
  kindVariant,
  originVariant,
  runStatusLabel,
  secondsSince,
  statusKind,
  statusLabel,
  stopActorLabel,
} from '@/lib/format'
import { usePoll } from '@/lib/hooks'
import { useNow } from '@/lib/hooks'
import { VulnCalendar } from '@/components/VulnCalendar'
import { projectStatusSummary } from '@/lib/project-status'
import { fleetProjectState } from '@/lib/fleet-status'
import { watchdogEvents } from '@/lib/watchdog-events'
import type { BoardItem, BoardResponse, Goal, OperatorFrontierItem, ProjectInfo, Run } from '@/lib/types'

// A run quiet this long is worth surfacing on the dashboard. It is not the
// guard's reap threshold (that is --idle-timeout, shown in the panel): this is
// the "looks stuck" line, far earlier than the destructive one.
const QUIET_SECONDS = 300

/**
 * 概览 = 这个项目的作战台。
 *
 * Reading order, strongest → weakest (docs/UI · 视觉规范 v2):
 *   1. the page title and the single primary CTA (新建目标);
 *   2. the metrics that need action now (failed runs / directions to dispatch /
 *      blocked premises / running workers), then the quieter ledger totals;
 *   3. the foreground panels (goals, commander, dispatch, frontier, facts);
 *   4. reference material (knowledge, delivery/host diagnostics) collapsed.
 * The header carries only a quiet 11px meta line (project id, snapshot, live
 * phase, decision tokens) so the counters never compete with the actions.
 */
export function Overview({
  current,
  projects,
  board,
  onRefresh,
  onNavigate,
  onOpenNode,
  onOpenRun,
  refreshGoalsSeq,
}: {
  current: string
  projects: ProjectInfo[]
  board?: BoardResponse
  onRefresh: () => void
  onNavigate?: (view: string) => void
  /** Cross-page link (docs/34 §4): select a graph node (`f:`/`s:`) on the graph
   *  page. Optional — without it the same rows stay plain text. */
  onOpenNode?: (graphNodeID: string) => void
  /** Cross-page link: open one run's event stream (`?view=runs&run=`). */
  onOpenRun?: (runID: string) => void
  /** Bumped by the shell after "追加目标并继续" succeeds: the goals poll reloads
   *  immediately instead of waiting for its next period. */
  refreshGoalsSeq?: number
}) {
  const goals = usePoll(api.goals, 15000)
  const runs = usePoll(api.runs, 10000)
  const nodes = usePoll(api.nodes, 30000)
  // 漏洞日历是参考读取，低频刷新即可；只取本项目、按更新时间倒序的条目。
  // 库单页上限 500 条，整项目读取由 vulnsAll 翻页取齐。
  const vulns = usePoll(() => api.vulnsAll({ project: current }), 60000)
  // 资产构成同样只读项目面资产库（pbase 已带项目 id），60s 低频刷新。
  const assets = usePoll(api.assetMembers, 60000)
  const assetComposition = useMemo(
    () => overviewAssetComposition(assets.data?.groups ?? []),
    [assets.data?.groups],
  )
  const assetMax = Math.max(1, ...assetComposition.map((slice) => slice.count))
  const assetTotal = assetComposition.reduce((sum, slice) => sum + slice.count, 0)

  // The append-goal dialog lives in the project shell; when it succeeds the
  // overview's own goals poll must pick the new goal up right away.
  const goalsSeqRef = useRef(refreshGoalsSeq)
  useEffect(() => {
    if (refreshGoalsSeq === undefined || goalsSeqRef.current === refreshGoalsSeq) return
    goalsSeqRef.current = refreshGoalsSeq
    goals.reload()
    // goals.reload is stable for this poll; only a new shell signal retriggers.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [refreshGoalsSeq])

  const [newGoal, setNewGoal] = useState(false)
  const [editingGoal,setEditingGoal]=useState<Goal|null>(null)
  // 运行与投递诊断直接回答「这一轮会不会照我说的跑」，默认展开；操作员收起
  // 后按路径记在会话里，刷新或切页回来仍是收起。
  const [diagnosticsOpen,setDiagnosticsOpen]=useSessionState('overview.diagnostics',true)
  const [metGoal, setMetGoal] = useState<Goal | null>(null)
  const [starting, setStarting] = useState(false)
  const [startNote, setStartNote] = useState('')
  // Sticky stop from a frontier row, and the retry entry it leaves behind.
  const [stopTarget, setStopTarget] = useState<StopTarget | null>(null)
  const [stopped, setStopped] = useState<StopTarget | null>(null)
  const [retryTarget, setRetryTarget] = useState<StopTarget | null>(null)

  const project = projects.find((p) => p.id === current)
  const decider = board?.decider
  const paused = Boolean(board?.project_paused || board?.decider.paused)
  const bound = (nodes.data?.nodes ?? []).filter((n) => n.bound)
  const defaultNode = nodes.data?.project_default ?? ''
  const runList = runs.data ?? []
  const openGoals = useMemo(
    () => (goals.data ?? []).toSorted((a, b) => Number(a.met) - Number(b.met)),
    [goals.data],
  )
  const fresh = Boolean(board) && board!.intents.total === 0 && board!.facts.total === 0 && openGoals.length === 0
  // Starting no longer needs a goal: the commander divides the brief into goals
  // itself (POST /api/goals). A bound local execution host is the only gate.
  const canStart = bound.length > 0

  async function startRound() {
    setStarting(true)
    setStartNote('')
    try {
      await api.decide('operator')
      setStartNote('已排队：commander会读 board 派发，去「图谱」或「会话」看进展。')
    } catch (e) {
      setStartNote(e instanceof Error ? e.message : String(e))
    } finally {
      setStarting(false)
    }
  }

  /** Explicit batch dispatch: each selected row goes through the same
   *  single-intent admission as its own click. A refusal (capacity, paused,
   *  stopped) is reported per row and never swallowed, so the operator can see
   *  which direction actually started. */
  async function dispatchIntents(ids: string[]) {
    const result = await dispatchIntentBatch(ids, (id) => api.runIntent(id))
    refreshAll()
    return result
  }

  function refreshAll() {
    goals.reload()
    runs.reload()
    nodes.reload()
    assets.reload()
    // The inbox is the shell's read: onRefresh reloads the shared board and
    // inbox, so the page does not send its own copy.
    onRefresh()
  }

  const dataError = goals.error || runs.error || nodes.error || assets.error
  const scope = project?.scope?.trim() || '未指定——按操作员当前有效指令与项目授权口径执行，executor不自行扩大目标'

  return (
    <Page
      title="概览"
      // Tier 1: the one thing that changes every few seconds. It owns the slot
      // after the title, so the eye finds it before any counter.
      status={<LiveMeta board={board} />}
      // Tier 2: reference. One muted line beside the actions; the separators
      // are dots, not three hairlines, so it reads as one quiet group.
      meta={
        <>
          <span className="text-meta text-ink-3">
            快照 <span className="font-mono zrcin-nums">{board ? fmtTime(board.generated_at) : '—'}</span>
          </span>
        </>
      }
      actions={
        // The one daily action on this page. Refreshing is the board's own job
        // (5s poll), and creating a project belongs to the instance page.
        <Button size="sm" className="gap-1.5" onClick={() => setNewGoal(true)}>
          <Flag className="h-3.5 w-3.5" /> 新建目标
        </Button>
      }
      scroll={false}
    >
      <div className="mx-auto flex h-full min-h-0 w-full max-w-[1680px] flex-col gap-5 overflow-y-auto overscroll-contain pt-3">
        {(startNote || stopped || dataError) && (
          <div className="flex shrink-0 flex-col gap-3">
            {startNote && (
              <Callout tone="info">
                <span className="text-ui leading-relaxed">{startNote}</span>
              </Callout>
            )}
            {stopped && (
              <Callout tone="warning">
                <div className="flex flex-wrap items-center gap-2 text-caption leading-relaxed">
                  <span className="min-w-0">
                    已停放：{stopped.title}，已移出工作视图；需要时可重开或重试。
                  </span>
                  <Button
                    size="xs"
                    variant="outline"
                    onClick={() => {
                      void api.reopenIntent(stopped.id).then(() => {
                        setStopped(null)
                        refreshAll()
                      })
                    }}
                  >
                    重开
                  </Button>
                  <Button size="xs" variant="outline" onClick={() => setRetryTarget(stopped)}>
                    重试
                  </Button>
                  <Button size="xs" variant="ghost" onClick={() => setStopped(null)}>
                    关闭
                  </Button>
                </div>
              </Callout>
            )}
            {dataError && (
              <Callout tone="warning" icon={<CircleAlert className="h-4 w-4" />}>
                部分数据读取失败，当前保留上次成功结果：<span className="zrcin-break">{dataError}</span>
              </Callout>
            )}
          </div>
        )}

        {!board ? (
          // Shape the loading state like the page that replaces it: the metrics
          // strip, then the foreground split, then the collapsed diagnostics.
          <div className="space-y-5" aria-busy="true">
            <SkeletonCard />
            <div className="grid grid-cols-1 gap-4 xl:grid-cols-12">
              <SkeletonCard className="xl:col-span-4" />
              <SkeletonCard className="xl:col-span-4" />
              <SkeletonCard className="xl:col-span-4" />
              <SkeletonCard className="xl:col-span-7" />
              <SkeletonCard className="xl:col-span-5" />
            </div>
          </div>
        ) : fresh ? (
          <div className="min-h-0 flex-1">
            <Onboarding
              scope={project?.scope ?? ''}
              bound={bound}
              defaultNode={defaultNode}
              deciderPaused={Boolean(decider?.paused)}
              canStart={canStart}
              starting={starting}
              onStart={startRound}
              onNewGoal={() => setNewGoal(true)}
              onNavigate={onNavigate}
            />
          </div>
        ) : (
          <>
            {/* The page's own control bar: every control reads the 40px token
                override, and the strip shares the content column's edges. */}
            <DashboardToolbar onRefresh={refreshAll} refreshing={runs.refreshing} />

            {/* The content column opens with the vulnerability calendar: it is
                the operator's at-a-glance read. The trend / token / composition
                board sits directly under it, before the status and work panels. */}
            <VulnCalendar vulns={vulns.data?.vulns ?? []} loading={vulns.loading} />

            {/* Reference reads, immediately under the calendar. The focus board
                expands one chart in place; the other two stay reachable as a
                bottom strip without a route change. */}
            <InsightFocusBoard runs={runList} windowDays={TREND_DAYS} board={board} />

            {/* 项目资产构成只挂概览：IP / 域名 / 接口地址三类，service 并入接口地址。 */}
            <Panel
              data-testid="overview-assets"
              title={<PanelTitle icon={Network}>资产构成</PanelTitle>}
              extra={<span className="text-meta text-ink-3">IP · 域名 · 接口地址</span>}
              bodyClassName="p-4"
            >
              {assets.loading && !assets.data ? (
                <div className="space-y-2" aria-busy="true" data-testid="overview-assets-loading">
                  {assetComposition.map((slice) => (
                    <div key={slice.label} className="flex items-center gap-2">
                      <span className="h-3 w-[72px] motion-safe:animate-pulse rounded bg-surface-2" />
                      <span className="h-1.5 flex-1 rounded-full bg-surface-2" />
                      <span className="h-3 w-10 motion-safe:animate-pulse rounded bg-surface-2" />
                    </div>
                  ))}
                </div>
              ) : assetTotal === 0 ? (
                <div className="flex flex-wrap items-center gap-2 text-caption text-ink-3">
                  <span>还没有资产，导入扫描结果后这里会显示构成。</span>
                  <Button size="xs" variant="ghost" onClick={() => onNavigate?.('assets')}>资产库</Button>
                </div>
              ) : (
                <div className="flex flex-wrap gap-x-6 gap-y-2">
                  {assetComposition.map((slice) => (
                    <div key={slice.label} className="flex min-w-[150px] items-center gap-2">
                      <span className="w-[72px] shrink-0 text-caption text-ink-2">{slice.label}</span>
                      <span className="h-1.5 flex-1 overflow-hidden rounded-full bg-surface-2">
                        <span
                          className={cn('block h-full rounded-full', slice.count === assetMax ? 'bg-primary' : 'bg-ink-3/45')}
                          style={{ width: `${(slice.count / assetMax) * 100}%` }}
                        />
                      </span>
                      <span className="zrcin-nums w-10 shrink-0 text-right font-mono text-meta text-ink-3">{slice.count}</span>
                    </div>
                  ))}
                </div>
              )}
            </Panel>

            {/* The rest answers, in this order: what the engagement is doing
                (项目状态), how far the goals are (目标进度), and why work is not
                moving (阻塞原因). Ledger totals that no action depends on live
                behind the panels and the 诊断 expander instead of competing
                here. The operator inbox moved to 决策 → 待你处理. */}
            <ProjectStatusSection board={board} project={project} onNavigate={onNavigate} />

            <div className="grid shrink-0 gap-4 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
              {/* 目标/阻塞与下发同处第一行，轨道拉伸让三张卡的底边对齐；最近事实
                  是参考材料，整行铺在这行下方，不参与首屏的决策读。 */}
              <div className="grid min-w-0 gap-4 lg:grid-cols-2">
                <GoalsPanel
                  goals={openGoals}
                  paused={paused}
                  onEdit={setEditingGoal}
                  onNew={() => setNewGoal(true)}
                  onPick={setMetGoal}
                  onOpenNode={onOpenNode}
                  className="max-h-[28rem]"
                />
                <FrontierPanel
                  items={board.operator_frontier ?? board.frontier ?? []}
                  waiting={board.waiting_intents ?? []}
                  onOpen={() => onNavigate?.('graph')}
                  onOpenNode={onOpenNode}
                  onStop={setStopTarget}
                  onDispatch={dispatchIntents}
                  className="max-h-[28rem]"
                />
              </div>
              <Panel
                title={
                  <span className="flex items-center gap-1.5">
                    <Send className="h-3.5 w-3.5 text-ink-3" /> 下发
                  </span>
                }
                bodyClassName="p-0"
              >
                <ChatComposer paused={paused} runningExecutors={board.runs.running} onSent={refreshAll} />
              </Panel>
              <FactsDisclosure
                items={board.recent_facts ?? []}
                onOpen={() => onNavigate?.('graph')}
                onOpenNode={onOpenNode}
              />
              {/* 同实体协调与运行健康建议：只读提示，不拦派发。 */}
              <CoordinationPanel board={board} onOpenIntent={onOpenNode} className="xl:col-span-2" />
              <RunAttentionPanel board={board} className="xl:col-span-2" />
            </div>

            {/* Reference material, not the console's foreground: what the next
                round will be told, delivery/handoff warnings, per-run/model/host
                details and the guard's sweep. Collapsed unless the operator asks. */}
            <details open={diagnosticsOpen} onToggle={e=>setDiagnosticsOpen(e.currentTarget.open)} className="zrcin-panel shrink-0 rounded-xl [&[open]>summary>svg]:rotate-180">
              <summary className="flex cursor-pointer list-none items-center gap-2 px-4 py-3 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 [&::-webkit-details-marker]:hidden">
                <ScrollText className="h-4 w-4 shrink-0 text-ink-3" />
                <span className="zrcin-section-title">运行与投递诊断</span>
                <ChevronDown className="ml-auto h-4 w-4 shrink-0 text-ink-3 transition-transform" />
              </summary>
              <div className="space-y-4 border-t border-hairline p-4">
                <details className="zrcin-inset rounded-lg" data-testid="overview-brief">
                  <summary className="flex cursor-pointer list-none items-center gap-2 px-3 py-2 text-caption font-medium text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 [&::-webkit-details-marker]:hidden [&[open]>svg]:rotate-180">
                    <ScrollText className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" /> 项目简报
                  </summary>
                  <p className="zrcin-break max-h-48 overflow-y-auto whitespace-pre-wrap px-3 pb-3 text-ui leading-relaxed text-ink-2">
                    {scope}
                  </p>
                </details>
                <BriefingBar board={board} />
                <div className="flex flex-wrap gap-3 text-caption text-ink-3">
                  <span>commander上下文 {fmtPercent(decider?.context_percent)}</span>
                  <span>交接未回执 {decider?.handoff_missing ?? 0} 轮{decider?.handoff_released ? '（已释放压力）' : ''}</span>
                  <span>非交接轮无动作 {decider?.no_action_rounds ?? 0} 轮</span>
                  <span>已撤回 {board.facts.withdrawn ?? 0} · 笔记 {board.facts.notes ?? 0}</span>
                </div>
                {(board.handoff_warnings?.length ?? 0) > 0 && (
                  <Callout tone="warning" icon={<CircleAlert className="h-4 w-4" />}>
                    <div className="space-y-1">
                      <div className="text-ui font-medium text-ink">
                        最近 <span className="font-mono zrcin-nums">{board.handoff_warnings!.length}</span> 个历史 run 有非致命告警（已带入下一轮提示词）
                      </div>
                      {board.handoff_warnings!.slice(0, 3).map((w) => (
                        <div key={w.run} className="zrcin-break text-meta leading-relaxed text-ink-2">
                          <span className="font-mono">{w.run}</span>
                          {w.intent_id ? ` · ${w.intent_id}` : ''}：{w.warnings[0] ?? ''}
                          {w.warnings.length > 1 ? `（共 ${w.warnings.length} 条）` : ''}
                        </div>
                      ))}
                    </div>
                  </Callout>
                )}
                {(board.ingest_pending?.length ?? 0) > 0 && (
                  <Callout tone="warning" icon={<CircleAlert className="h-4 w-4" />}>
                    <div className="space-y-1">
                      <div className="text-ui font-medium text-ink">
                        最近 <span className="font-mono zrcin-nums">{board.ingest_pending!.length}</span> 个 run 已结束但交接入账未完成（修复不重跑executor）
                      </div>
                      {board.ingest_pending!.slice(0, 3).map((w) => (
                        <div key={w.run} className="zrcin-break text-meta leading-relaxed text-ink-2">
                          <span className="font-mono">{w.run}</span>
                          {w.intent_id ? ` · ${w.intent_id}` : ''}：已入账 {w.persisted}/{w.declared} 条
                          {w.pending?.[0]
                            ? `；待补 ${w.pending[0].declaration_id || w.pending[0].title || '未命名声明'}${w.pending[0].location ? ` @ ${w.pending[0].location}` : ''}`
                            : w.reasons?.[0]
                              ? `；${w.reasons[0]}`
                              : ''}
                        </div>
                      ))}
                    </div>
                  </Callout>
                )}
                <ExecutorPanel
                  board={board}
                  runs={runList}
                  bound={bound}
                  defaultNode={defaultNode}
                  onNavigate={onNavigate}
                  className="h-auto"
                />
                <GuardPanel board={board} runs={runList} onNavigate={onNavigate} onOpenRun={onOpenRun} className="h-auto" active={diagnosticsOpen} />
              </div>
            </details>
          </>
        )}
      </div>

      <GoalEditorDialog goal={editingGoal} onClose={()=>setEditingGoal(null)} onSaved={refreshAll} />
      <CreateGoalDialog open={newGoal} onOpenChange={setNewGoal} onCreated={refreshAll} />

      <SealGoalDialog goal={metGoal} open={!!metGoal} paused={paused}
        onOpenChange={(next) => { if (!next) setMetGoal(null) }}
        onSealed={refreshAll} />

      <StopIntentDialog
        target={stopTarget}
        onOpenChange={(open) => { if (!open) setStopTarget(null) }}
        onStopped={(_result, target) => {
          setStopped(target)
          refreshAll()
        }}
      />
      <RetryIntentDialog
        open={!!retryTarget}
        intentId={retryTarget?.id ?? ''}
        onOpenChange={(open) => { if (!open) setRetryTarget(null) }}
        onRetried={() => {
          setRetryTarget(null)
          setStopped(null)
          refreshAll()
        }}
      />
    </Page>
  )
}

// ---- header + metric primitives -------------------------------------------

/**
 * The live stance, in the header's one fixed status slot.
 *
 * It must answer "is anything still running", not "what is the commander doing":
 * the commander idles between rounds by design while executors keep working, and
 * a phase-only read called that project 空闲. The same rule as the fleet card
 * (`fleetProjectState`) now decides this chip, including 在跑 N when no phase is active.
 */
function LiveMeta({ board }: { board?: BoardResponse }) {
  const state = fleetProjectState({
    decider: board?.decider,
    runs: board?.runs,
    running: board?.running_intents ?? [],
  })
  const active = state.status === 'running'
  return (
    <span className="inline-flex shrink-0 items-center gap-1.5 rounded-full border border-hairline bg-surface-1/70 px-2 py-0.5 text-caption leading-5 text-ink-2">
      <span
        className={cn(
          'h-1.5 w-1.5 shrink-0 rounded-full',
          active
            ? 'motion-safe:animate-pulse bg-info'
            : state.status === 'warning'
              ? 'bg-warning'
              : state.status === 'error'
                ? 'bg-caution'
                : state.status === 'pending'
                  ? 'bg-info'
                  : 'bg-ink-3/50',
        )}
      />
      {active ? '实时 · ' : ''}
      {state.label}
    </span>
  )
}

/**
 * Metrics in two weights: the first group is what the operator may need to act
 * on (failed runs, directions waiting to be dispatched, blocked premises,
 * running workers) at the 26px metric size; the second is the quiet ledger.
 */
/** A KeyMetrics count. Plain text: a metric that rolls to its new value is motion
 *  for decoration, and the polled number must be readable the moment it arrives. */
function MetricCount({ value }: { value: number }) {
  return <>{fmtInt(value)}</>
}

function KeyMetrics({
  board,
  project,
  onNavigate,
}: {
  board: BoardResponse
  project?: ProjectInfo
  onNavigate?: (view: string) => void
}) {
  const pending = Math.max(0, board.intents.pending - (board.intents.stopped ?? 0))
  // The server keeps parked directions out of the frontier, including the
  // operator view derived from it.
  const blocked = (board.operator_frontier ?? board.frontier ?? []).filter((f) => !f.ready).length
  const limit = project?.max_runs_effective
  return (
    <section className="zrcin-panel shrink-0 overflow-hidden rounded-xl" aria-label="关键指标">
      <div className="zrcin-metric-grid zrcin-dashboard-metrics grid-cols-3">
        <StatTile
          size="lg"
          label="待派意图"
          icon={<CircleDashed aria-hidden="true" className="size-3.5" />}
          value={<MetricCount value={pending} />}
          tone={pending > 0 ? 'default' : 'muted'}
        />
        <StatTile
          size="lg"
          label="被挡意图"
          icon={<Target aria-hidden="true" className="size-3.5" />}
          value={<MetricCount value={blocked} />}
          tone={blocked > 0 ? 'default' : 'muted'}
          hint={blocked > 0 ? '详见阻塞原因' : undefined}
        />
        <StatTile
          size="lg"
          label="在跑执行"
          icon={<Activity aria-hidden="true" className={cn('size-3.5', board.runs.running > 0 && 'text-primary')} />}
          value={
            <>
              <MetricCount value={board.runs.running} />/{limit ? <MetricCount value={limit} /> : '∞'}
            </>
          }
          tone={board.runs.running > 0 ? 'primary' : 'muted'}
        />
      </div>
      {/* The commander's full panel moved to 决策; this line is enough to
          answer "is it alive, and did the last round fail?" */}
      <CommanderStrip board={board} onNavigate={onNavigate} />
    </section>
  )
}

// ---- first screen: state → pending → goals → blockers --------------------

/**
 * The engagement's state in one block: what it is doing, the backend's reason
 * for a pause, how far the goals are, and one sentence on what happens next.
 *
 * It reads the board and never rules on 「已收口」: that verdict depends on
 * pending directions, unread messages and a running closeout, so it belongs to
 * the backend's action contract (available_actions), not to paused+goal counts
 * recomputed here. The counters below the line are the ones that name a next
 * action; ledger totals live on the pages that own them.
 */
function ProjectStatusSection({
  board,
  project,
  onNavigate,
}: {
  board: BoardResponse
  project?: ProjectInfo
  onNavigate?: (view: string) => void
}) {
  const status = projectStatusSummary(board)!
  const allMet = status.goalsTotal > 0 && status.goalsMet >= status.goalsTotal
  // The verdict is the backend's (project_actions): the project is running, the
  // goal is open, nothing is in flight and a request waits. This only names it.
  const waitingOperator = !status.paused && status.notes.some((note) => note.code === 'waiting_operator')
  return (
    <section aria-label="项目状态" data-testid="overview-status" className="flex shrink-0 flex-col gap-3">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <h2 className="zrcin-section-title flex items-center gap-1.5">
          <Activity className="h-4 w-4 shrink-0 text-ink-3" aria-hidden="true" /> 项目状态
        </h2>
        <Badge size="sm" variant={status.paused || waitingOperator ? 'warning' : 'success'}>
          {status.paused ? '暂停中' : waitingOperator ? '等待操作员' : '运行中'}
        </Badge>
        {status.reason && (
          <span className="min-w-0 max-w-full truncate text-meta text-ink-3" title={status.reason}>
            {status.reason}
          </span>
        )}
        {board.runs.failed > 0 && (
          <button
            type="button"
            onClick={() => onNavigate?.('runs')}
            className="inline-flex shrink-0 items-center gap-1 rounded-full border border-destructive/30 bg-destructive/10 px-2 py-0.5 text-meta font-medium text-destructive transition-colors hover:bg-destructive/15 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
            title="去会话页查看失败的 run"
            data-testid="overview-failed-runs"
          >
            <CircleAlert className="h-3 w-3" aria-hidden="true" />
            失败运行 <span className="font-mono zrcin-nums">{fmtInt(board.runs.failed)}</span>
          </button>
        )}
        <span className="ml-auto flex items-center gap-2 text-meta text-ink-3">
          目标进度
          <span className="font-mono zrcin-nums text-caption font-semibold text-ink-2">
            {status.goalsMet}/{status.goalsTotal}
          </span>
          <Meter
            value={status.goalsMet}
            max={Math.max(1, status.goalsTotal)}
            tone={allMet ? 'success' : 'primary'}
            className="h-1 w-16"
            aria-label={`目标进度 ${status.goalsMet}/${status.goalsTotal}`}
          />
        </span>
      </div>
      {status.notes.length > 0 ? (
        <ul className="space-y-1" data-testid="overview-status-notes">
          {status.notes.map((note) => (
            <li key={note.code} className="text-caption leading-relaxed text-ink-2">
              {note.text}
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-caption leading-relaxed text-ink-2" data-testid="overview-status-next">
          {status.nextStep}
        </p>
      )}
      <KeyMetrics board={board} project={project} onNavigate={onNavigate} />
    </section>
  )
}

// ---- role panels ---------------------------------------------------------

/** A panel-header title: 13px/600 (via .zrcin-section-title), quiet glyph. */
/** 会话健康建议：压缩次数、连续未通过、长时间没有验收结论。只提示，不自动停止。 */
function RunAttentionPanel({ board, className }: { board?: BoardResponse; className?: string }) {
  const rows = board?.run_attention ?? []
  if (rows.length === 0) return null
  return (
    <Panel
      data-testid="overview-run-attention"
      title={
        <span className="flex items-center gap-1.5">
          <CircleAlert className="h-3.5 w-3.5 text-ink-3" /> 会话健康建议
        </span>
      }
      extra={<span className="text-meta text-ink-3">只提示，不自动停止</span>}
      bodyClassName="p-3"
      className={className}
    >
      <ul className="space-y-1.5">
        {rows.map((row) => (
          <li key={row.run} className="flex flex-wrap items-start gap-2">
            <span className="zrcin-nums shrink-0 font-mono text-meta text-ink-3">{row.run}</span>
            <span className="zrcin-break min-w-0 flex-1 text-caption text-ink-2">{row.detail}</span>
          </li>
        ))}
      </ul>
    </Panel>
  )
}

function PanelTitle({ icon: Icon, children, glyphClass }: { icon: typeof Bot; children: React.ReactNode; glyphClass?: string }) {
  return (
    <span className="flex items-center gap-1.5">
      <Icon className={cn('h-3.5 w-3.5 text-ink-3', glyphClass)} />
      {children}
    </span>
  )
}

/**
 * commander in one line: phase, what it is doing now, rounds, last error. The full
 * detail (attention queue, last actions, notes, recent decisions, state.md) is
 * one click away on 决策/记忆 and is not what the overview is for.
 */
function CommanderStrip({ board, onNavigate }: { board: BoardResponse; onNavigate?: (view: string) => void }) {
  const dec = board.decider
  const phase = phaseOf(dec)
  const active = isPhaseActive(phase)
  const now = useNow(active)
  const since = dec?.activity?.since ? new Date(dec.activity.since).getTime() : 0
  const elapsed = since > 0 ? Math.max(0, Math.round((now - since) / 1000)) : 0
  const detail = phaseDetail(dec)
  const paused = phase === 'paused'
  const blocked = phase === 'blocked'
  const dot = active ? 'motion-safe:animate-pulse bg-info' : paused ? 'bg-warning' : blocked ? 'bg-caution' : 'bg-ink-3/50'
  const deadline = deadlineLabel(dec?.deadline)

  return (
    <div
      className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1.5 border-t border-hairline px-4 py-2.5"
      role="group"
      aria-label="commander状态"
    >
      <span className={cn('h-1.5 w-1.5 shrink-0 rounded-full', dot)} aria-hidden="true" />
      <span className="shrink-0 text-caption font-medium text-ink">commander</span>
      <span className="shrink-0 text-meta text-ink-3">{PHASE_LABEL[phase] ?? phase}</span>
      {!dec?.enabled ? (
        <span className="min-w-0 flex-1 truncate text-caption text-ink-2">
          未启用：没有配置模型端点 / Key，决策循环不会跑
        </span>
      ) : (
        <span className="min-w-0 flex-1 truncate text-caption text-ink-2" title={detail}>{detail}</span>
      )}
      {deadline && (
        <span
          className={cn('shrink-0 text-meta zrcin-nums', deadline.overdue ? 'text-warning' : 'text-ink-3')}
          title={dec?.deadline?.note ? `commander自设截止时间，备注：${dec.deadline.note}` : 'commander自设截止时间'}
          data-testid="overview-commander-deadline"
        >
          {deadline.text}
        </span>
      )}
      {active && since > 0 && <span className="shrink-0 font-mono text-meta zrcin-nums text-ink-3">{elapsed}s</span>}
      {dec?.enabled && (
        <span className="shrink-0 font-mono text-meta zrcin-nums text-ink-3">{fmtInt(dec.rounds)} 轮</span>
      )}
      {dec?.last_error && (
        <span className="w-full min-w-0 truncate text-meta text-destructive" title={dec.last_error}>
          上一轮出错：{dec.last_error}
        </span>
      )}
      <Button size="xs" variant="ghost" className="ml-auto shrink-0" onClick={() => onNavigate?.('decisions')}>
        决策
      </Button>
    </div>
  )
}

function ExecutorPanel({
  board,
  runs,
  bound,
  defaultNode,
  onNavigate,
  className,
}: {
  board: BoardResponse
  runs: Run[]
  bound: { id: string; transport?: string; endpoint?: string; bin?: string }[]
  defaultNode: string
  onNavigate?: (view: string) => void
  className?: string
}) {
  const running = board.running_intents ?? []
  const stoppedCount = board.intents.stopped ?? 0
  const queuedCount = Math.max(0, board.intents.pending - stoppedCount)
  const recent = useMemo(
    () => runs.toSorted((a, b) => Date.parse(b.started_at) - Date.parse(a.started_at)).slice(0, 5),
    [runs],
  )

  return (
    <Panel
      title={<PanelTitle icon={Terminal}>executor</PanelTitle>}
      extra={
        <div className="flex items-center gap-1.5">
          <Badge size="sm" variant={running.length > 0 ? 'primary' : 'muted'}>
            {running.length} 在跑
          </Badge>
          {queuedCount > 0 && (
            <Badge size="sm" variant="warning">
              {queuedCount} 排队
            </Badge>
          )}
          {stoppedCount > 0 && (
            <Badge size="sm" variant="secondary">
              {stoppedCount} 已停止
            </Badge>
          )}
        </div>
      }
      className={'flex min-h-0 flex-col ' + (className ?? '')}
      bodyClassName="min-h-0 flex-1 overflow-y-auto p-3"
    >
      {running.length === 0 ? (
        // When there is no run at all, the single empty state lives under
        // 最近运行 (below); this slot only explains an idle executor while the
        // recent-runs table still has history to show.
        recent.length === 0 ? null : (
          <EmptyState
            compact
            icon={Activity}
            title="没有在跑的 run"
            action={
              <Button size="xs" variant="outline" onClick={() => onNavigate?.('runs')}>
                查看运行
              </Button>
            }
          />
        )
      ) : (
        <div className="space-y-2">
          {running.map((it) => (
            <RunningRow key={it.id} item={it} />
          ))}
        </div>
      )}

      <SubSection
        label="最近运行"
        extra={
          <button
            type="button"
            className="rounded px-1 text-meta font-medium text-primary transition-colors hover:text-primary/80 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
            onClick={() => onNavigate?.('runs')}
          >
            全部
          </button>
        }
      >
        {recent.length === 0 ? (
          <EmptyState
            compact
            icon={Activity}
            title="还没有运行记录"
            action={
              <Button size="xs" variant="outline" onClick={() => onNavigate?.('runs')}>
                查看运行
              </Button>
            }
          />
        ) : (
          <div className="@container">
            <table className="w-full text-left text-meta">
              <caption className="sr-only">最近运行：run、状态、节点、token</caption>
              <thead className="text-ink-3">
                <tr>
                  <th scope="col" className="py-1 pr-2 font-medium">run</th>
                  <th scope="col" className="py-1 pr-2 font-medium">状态</th>
                  <th scope="col" className="hidden py-1 pr-2 font-medium @sm:table-cell">节点</th>
                  <th scope="col" className="py-1 text-right font-medium">tok</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-hairline/70">
                {recent.map((r) => (
                  <tr key={r.id} className="zrcin-hover-row">
                    <th scope="row" className="py-1.5 pr-2 text-left font-mono zrcin-nums font-normal text-ink-3" title={r.id}>
                      {r.id.slice(-6)}
                      <span className="ml-1 text-ink-3/70">
                        {r.purpose === 'verifier' ? '复' : r.purpose === 'report' ? '报' : ''}
                      </span>
                    </th>
                    <td className="py-1.5 pr-2">
                      <StatusIndicator compact status={statusKind(r.status)} label={runStatusLabel(r)} />
                    </td>
                    <td className="hidden py-1.5 pr-2 font-mono text-ink-3 @sm:table-cell">{r.node || '—'}</td>
                    <td className="py-1.5 text-right font-mono zrcin-nums text-ink-2">{r.tokens ? fmtInt(r.tokens) : '—'}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </SubSection>

      <div className="mt-3 flex flex-wrap items-center gap-1.5 border-t border-hairline pt-3">
        <Badge size="sm" variant="success" className="font-mono zrcin-nums">
          完成 {fmtInt(board.runs.done)}
        </Badge>
        <Badge size="sm" variant="danger" className="font-mono zrcin-nums">
          失败 {fmtInt(board.runs.failed)}
        </Badge>
        <Badge size="sm" variant="muted" className="font-mono zrcin-nums">
          取消 {fmtInt(board.runs.canceled)}
        </Badge>
      </div>

      <div className="mt-3 flex flex-wrap items-center gap-1.5 border-t border-hairline pt-3">
        <span className="text-meta text-ink-3">节点</span>
        {bound.length === 0 ? (
          <Badge size="sm" variant="warning">
            未绑定
          </Badge>
        ) : (
          bound.map((n) => (
            <Badge
              key={n.id}
              size="sm"
              variant={n.id === defaultNode ? 'primary' : 'secondary'}
              className="font-mono"
              title={n.transport === 'aop' ? n.endpoint : n.bin}
            >
              {n.id}
              {n.id === defaultNode ? ' · 首选' : ''}
            </Badge>
          ))
        )}
        <Button size="xs" variant="ghost" className="ml-auto" onClick={() => onNavigate?.('runtime')}>
          <Server className="h-3.5 w-3.5" /> 管理
        </Button>
      </div>
    </Panel>
  )
}

function RunningRow({ item }: { item: BoardItem }) {
  const idle = item.pulse?.idle_seconds ?? 0
  const events = item.pulse?.events ?? 0
  const ctx = item.pulse?.context_tokens ?? 0
  const win = item.pulse?.context_window ?? 0
  const hot = idle >= QUIET_SECONDS
  const pressure = win > 0 ? ctx / win : 0
  return (
    <div className="zrcin-inset rounded-lg px-2.5 py-2">
      <div className="flex items-center gap-2">
        <span className={cn('h-1.5 w-1.5 shrink-0 rounded-full', hot ? 'bg-warning' : 'bg-success')} />
        <span className="min-w-0 flex-1 truncate text-caption text-ink" title={item.title}>
          {item.title}
        </span>
        <span className={cn('shrink-0 font-mono text-meta zrcin-nums', hot ? 'text-warning' : 'text-ink-3')}>
          {fmtSpan(idle)} · {fmtInt(events)} ev
        </span>
        {(item.pulse?.tool_failures ?? 0) > 0 && (
          <Badge size="sm" variant="warning" className="font-mono zrcin-nums" title="本轮结构化失败工具结果的累计数；不代表运行失败">
            工具失败 {fmtInt(item.pulse?.tool_failures)}
          </Badge>
        )}
      </div>
      {win > 0 && (
        <div className="mt-1.5 flex items-center gap-2">
          <Meter
            value={ctx}
            max={win}
            tone={pressure > 0.9 ? 'destructive' : pressure > 0.75 ? 'warning' : 'info'}
            className="h-1"
            aria-label="这一轮的上下文压力"
          />
          <span className="shrink-0 font-mono text-meta zrcin-nums text-ink-3">{Math.round(pressure * 100)}%</span>
        </div>
      )}
    </div>
  )
}

function GuardPanel({
  board,
  runs,
  onNavigate,
  onOpenRun,
  className,
  active = true,
}: {
  board: BoardResponse
  runs: Run[]
  onNavigate?: (view: string) => void
  onOpenRun?: (runID: string) => void
  className?: string
  /** The diagnostics expander is collapsed: a 1 Hz clock under it only burns
   *  renders. The panel keeps its last numbers instead of ticking them. */
  active?: boolean
}) {
  const now = useNow(active)
  const dec = board.decider
  const guard = board.guard
  const interval = guard?.interval_seconds
  // completed_at is the last finished sweep; the guard projection no longer
  // carries last_tick_at. An absent or unparseable time stays unknown instead
  // of rendering as "0s ago".
  const completedAgo = secondsSince(guard?.completed_at, now)
  const lastCompleted = completedAgo === null ? '—'
    : interval && completedAgo <= interval * 3 ? `${completedAgo}s 前`
    : guard?.completed_at ? new Date(guard.completed_at).toLocaleString() : '—'
  const loopStatus = !dec?.enabled ? 'error' : dec?.paused ? 'warning' : 'success'
  const loopLabel = !dec?.enabled ? '未启用' : dec?.paused ? '已暂停' : '运行中'
  const lastRoundAt = secondsSince(dec?.last_round_at, now)
  // Three full passes over the run list per render; the clock made that happen
  // once a second. The list only changes when polling delivers a new one.
  const { quiet, canceled, redispatched, failed, stalled } = useMemo(() => {
    const events = watchdogEvents(runs)
    return {
      quiet: (board.running_intents ?? []).filter((it) => (it.pulse?.idle_seconds ?? 0) >= QUIET_SECONDS),
      canceled: events.canceled.slice(0, 3),
      redispatched: events.redispatched.slice(0, 3),
      failed: runs.filter((r) => r.status === 'failed').length,
      stalled: dec?.stalled ?? 0,
    }
  }, [board.running_intents, runs, dec?.stalled])

  const runLink = (id: string) => onOpenRun
    ? <button type="button" className="font-mono underline" onClick={() => onOpenRun(id)}>{id}</button>
    : <span className="font-mono">{id}</span>

  // The last few guard records carry the redispatch disposition. A record that
  // did start a successor is already in the ordered event lists below; the
  // skipped/failed attempts are the ones those lists cannot see.
  const dispositions = guard?.recent?.filter((r) => r.disposition) ?? []

  return (
    <Panel
      title={<PanelTitle icon={ShieldCheck}>看门狗</PanelTitle>}
      extra={
        <div className="flex items-center gap-1.5">
          <StatusIndicator compact status={loopStatus} label={loopLabel} />
          <StatusIndicator compact status={guard?.in_progress ? 'success' : 'idle'} label={guard?.in_progress ? '巡检中' : '待巡检'} />
        </div>
      }
      className={'flex min-h-0 flex-col ' + (className ?? '')}
      bodyClassName="min-h-0 flex-1 overflow-y-auto p-3"
    >
      <div className="zrcin-eyebrow">指挥循环</div>
      <div className="mt-2 grid grid-cols-2 gap-x-4 gap-y-2.5 sm:grid-cols-3">
        <Row label="循环" value={loopLabel} />
        <Row label="心跳" value={dec?.heartbeat_seconds ? fmtSpanCoarse(dec.heartbeat_seconds) : '—'} />
        <Row label="上次决策" value={lastRoundAt === null ? '—' : `${fmtSpan(lastRoundAt)} 前`} />
        <Row label="上次唤醒" value={dec?.last_wake || '—'} />
        <Row label="已运行" value={fmtUptime(dec?.uptime_seconds)} />
        <Row label="轮次 / 无进展" value={`${fmtInt(dec?.rounds ?? 0)} / ${fmtInt(stalled)}`} />
      </div>

      <div className="mt-3 border-t border-hairline pt-3">
        <div className="zrcin-eyebrow">巡检 · 重派</div>
        <div className="mt-2 grid grid-cols-2 gap-x-4 gap-y-2.5 sm:grid-cols-3">
          <Row label="巡检周期" value={interval ? `${interval}s` : '—'} />
          <Row label="静默阈值" value={guard?.idle_timeout_seconds ? fmtSpanCoarse(guard.idle_timeout_seconds) : '关闭'} />
          <Row label="上次完成" value={lastCompleted} />
          <Row label="守卫取消" value={guard ? fmtInt(guard.guard_canceled) : '—'} />
          <Row label="自动重派" value={guard ? fmtInt(guard.auto_redispatched) : '—'} />
          <Row label="失败运行" value={fmtInt(failed)} />
          <Row label="静默 >5m" value={fmtInt(quiet.length)} />
        </div>
      </div>

      {!!guard?.activity?.length && (
        <SubSection label="在途意图">
          {guard.activity.map((signal) => {
            const intent = board.running_intents.find((it) => it.id === signal.intent_id)
            const host = signal.host_online === undefined ? '宿主状态未知'
              : signal.host_online ? '宿主在线' : '宿主离线'
            const activity = signal.turn_ended ? '已收到回合结束回执'
              : signal.open_tools ? `${signal.open_tools} 个工具调用待回执` : 'harness 活动未知'
            return (
              <div key={signal.intent_id} className="py-1 text-meta">
                <div className="font-medium text-ink">{intent?.title ?? signal.intent_id}</div>
                <div className="text-ink-2">{host} · {activity} · {fmtInt(signal.facts)} 条账本事实
                  {intent?.pulse && <> · 静默 {fmtSpan(intent.pulse.idle_seconds)}</>}
                </div>
              </div>
            )
          })}
        </SubSection>
      )}

      {quiet.length > 0 && (
        <Callout tone="warning" className="mt-3" icon={<CircleAlert className="h-4 w-4" />}>
          <div className="text-caption font-semibold text-ink">有 run 长时间没有事件</div>
          <div className="mt-1 space-y-0.5">
            {quiet.slice(0, 2).map((it) => (
              <div key={it.id} className="truncate text-meta">
                {it.title} · 静默 {fmtSpan(it.pulse?.idle_seconds ?? 0)}
              </div>
            ))}
          </div>
        </Callout>
      )}

      {dispositions.length > 0 && (
        <SubSection label="重派未成功">
          <div className="divide-y divide-hairline/70">
            {dispositions.map((r) => (
              <div key={r.run_id} className="py-1.5 text-meta">
                <div>{r.disposition?.state === 'failed' ? '重派启动失败' : '跳过重派'} · {runLink(r.run_id)}</div>
                <div className="text-ink-2">{r.disposition?.reason ?? r.reason}</div>
              </div>
            ))}
          </div>
        </SubSection>
      )}

      {canceled.length > 0 && (
        <SubSection label="最近取消">
          <div className="divide-y divide-hairline/70">
            {canceled.map(({ run }) => (
              <div key={run.id} className="flex items-center gap-2 py-1.5 text-meta">
                <span className="shrink-0 font-mono zrcin-nums text-ink-3">{run.id.slice(-6)}</span>
                <span className="min-w-0 flex-1 truncate text-ink-2" title={run.exit_reason}>
                  {run.exit_reason || '运行守卫超时'}
                </span>
                <time className="shrink-0 font-mono text-ink-3" title={run.ended_at || '取消时间未记录'}>
                  {run.ended_at ? fmtTime(run.ended_at) : '取消时间未知'}
                </time>
              </div>
            ))}
          </div>
        </SubSection>
      )}

      {redispatched.length > 0 && (
        <SubSection label="最近重派">
          <div className="divide-y divide-hairline/70">
            {redispatched.map(({ run, successor }) => (
              <div key={`${run.id}:${successor.id}`} className="flex flex-wrap items-center gap-x-2 gap-y-0.5 py-1.5 text-meta">
                <span className="shrink-0 font-mono zrcin-nums text-ink-3">{run.id.slice(-6)}</span>
                <span className="shrink-0 text-ink-3">→</span>
                <span className="min-w-0 flex-1 truncate font-mono text-ink-2" title={successor.id}>{successor.id.slice(-6)}</span>
                <time className="shrink-0 font-mono text-ink-3" title={successor.started_at}>
                  {fmtTime(successor.started_at)}
                </time>
              </div>
            ))}
          </div>
        </SubSection>
      )}

      <p className="mt-3 text-meta leading-relaxed text-ink-3">
        心跳/唤醒让commander持续跑（只有唤醒才调模型）；运行守卫超时后自动重派该意图，最多 3 次；巡检本身不调模型。
      </p>
      <div className="mt-2">
        <Button size="xs" variant="ghost" onClick={() => onNavigate?.('runs')}>
          查看运行
        </Button>
      </div>
    </Panel>
  )
}

// ---- ledger panels -------------------------------------------------------

function GoalsPanel({
  goals,
  paused,
  onEdit,
  onNew,
  onPick,
  onOpenNode,
  className,
  style,
}: {
  goals: Goal[]
  /** 收口 runs one commander round and the server refuses it while running. */
  paused: boolean
  onEdit: (g: Goal) => void
  onNew: () => void
  onPick: (g: Goal) => void
  /** Cross-page link: a sealed goal's cited facts become graph nodes. */
  onOpenNode?: (graphNodeID: string) => void
  className?: string
  style?: React.CSSProperties
}) {
  return (
    <Panel
      title={<PanelTitle icon={Flag}>目标进度</PanelTitle>}
      extra={
        <Button size="xs" variant="ghost" onClick={onNew}>
          <Plus className="h-3.5 w-3.5" /> 新建
        </Button>
      }
      className={'flex min-h-0 flex-col ' + (className ?? '')}
      style={style}
      bodyClassName="min-h-0 flex-1 overflow-y-auto p-0"
    >
      {goals.length === 0 ? (
        <EmptyState
          compact
          icon={Flag}
          title="还没有目标"
          description="先写起点和终点；也可以先开跑，稍后补充终点。"
          action={
            <Button size="xs" variant="outline" onClick={onNew}>
              新建目标
            </Button>
          }
        />
      ) : (
        <ul className="divide-y divide-hairline/70">
          {goals.map((g) => (
            <li key={g.id} className="zrcin-hover-row px-3 py-3">
              <Button size="xs" variant="ghost" className="float-right" onClick={()=>onEdit(g)}>管理</Button>
              {g.closed && <p className="text-caption text-ink-3">关闭原因：{g.closed_reason}</p>}
              <div className="flex items-start gap-2.5">
                <span className="mt-0.5 shrink-0">
                  {g.met ? (
                    <CircleCheck className="h-4 w-4 text-success" />
                  ) : (
                    <CircleDashed className="h-4 w-4 text-ink-3" />
                  )}
                </span>
                <div className="min-w-0 flex-1">
                  <div className="line-clamp-2 text-ui leading-relaxed text-ink">{g.statement}</div>
                  {g.start && (
                    <div className="mt-1 line-clamp-2 text-meta leading-relaxed text-ink-3" title={g.start}>起点：{g.start}</div>
                  )}
                  <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                    <StatusIndicator compact status={!g.closed && g.met ? 'success' : 'idle'} label={g.closed ? '已关闭' : g.met ? '已达成' : '未达成'} />
                    <span className="zrcin-break font-mono text-meta text-ink-3">{g.id}</span>
                  </div>
                  {/* A sealed goal carries its own argument: why, on which facts,
                      and when. Old seals predate those fields, say so instead of
                      drawing a blank. */}
                  {g.met && (
                    <div className="mt-1.5 space-y-1">
                      {g.note ? (
                        <div className="line-clamp-2 text-caption leading-relaxed text-ink-2" title={g.note}>
                          为什么达成：{g.note}
                        </div>
                      ) : (
                        <div className="text-meta italic text-ink-3">盖章时未记录理由（旧数据）</div>
                      )}
                      <div className="flex flex-wrap items-center gap-1.5 text-meta text-ink-3">
                        <span>依据</span>
                        {g.from && g.from.length > 0 ? (
                          // 依据是事实 id：给了跨页回调就变成图谱入口（f:<id>），
                          // 没给时保持原来的纯文本（可选 prop 不改变既有页面）。
                          g.from.map((fid) =>
                            onOpenNode ? (
                              <button
                                key={fid}
                                type="button"
                                data-testid="overview-goal-fact"
                                onClick={() => onOpenNode(`f:${fid}`)}
                                className="rounded border border-hairline bg-surface-2 px-1.5 py-0.5 font-mono text-meta leading-4 text-ink-2 transition-colors hover:border-primary/40 hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                                title={`在图谱中打开事实 ${fid}`}
                              >
                                {fid}
                              </button>
                            ) : (
                              <Badge
                                key={fid}
                                variant="outline"
                                size="sm"
                                className="font-mono"
                              >
                                {fid}
                              </Badge>
                            ),
                          )
                        ) : g.evidence_id ? (
                          <span className="font-mono text-meta" title="旧数据：只记录了证据 id">
                            证据 {g.evidence_id}
                          </span>
                        ) : (
                          <span>未记录</span>
                        )}
                      </div>
                      {g.completed_at && (
                        <div className="text-meta text-ink-3">
                          达成于 <span className="font-mono zrcin-nums">{fmtTime(g.completed_at)}</span>
                        </div>
                      )}
                      {/* F9 follow-through: the seal is historical and is not
                          rewritten when a cited fact changes; the server computes
                          the staleness, the UI reports it and never un-sets met. */}
                      {g.receipt_stale && (
                        <div
                          data-testid="overview-goal-receipt-stale"
                          className="mt-1.5 rounded-lg border border-warning/25 bg-warning/[0.07] px-2.5 py-2 text-caption leading-relaxed text-ink-2"
                          title="目标仍记为已达成；历史完成证明保留，需要重新判断依据是否还成立"
                        >
                          <div className="font-medium text-warning">收据过时：所依据事实已更新，需重新判断（历史完成证明保留）</div>
                          {(g.receipt_changed ?? []).length > 0 && (
                            <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                              <span className="text-ink-3">变更事实</span>
                              {g.receipt_changed!.map((fid) =>
                                onOpenNode ? (
                                  <button
                                    key={fid}
                                    type="button"
                                    onClick={() => onOpenNode(`f:${fid}`)}
                                    className="rounded border border-warning/30 bg-card/60 px-1.5 py-0.5 font-mono text-meta leading-4 text-ink-2 transition-colors hover:border-warning/60 hover:text-warning focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                                    title={`在图谱中打开事实 ${fid}`}
                                  >
                                    {fid}
                                  </button>
                                ) : (
                                  <span key={fid} className="font-mono text-meta">
                                    {fid}
                                  </span>
                                ),
                              )}
                            </div>
                          )}
                        </div>
                      )}
                    </div>
                  )}
                </div>
                {!g.closed && !g.met && (
                  <Button
                    size="xs"
                    variant="soft"
                    className="shrink-0"
                    disabled={!paused}
                    title={paused ? '让commander核对已有事实与证据并整理收口；项目保持暂停' : '先暂停项目，再让commander收口'}
                    onClick={() => onPick(g)}
                  >
                    收口
                  </Button>
                )}
              </div>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  )
}

function FrontierPanel({
  items,
  waiting = [],
  onOpen,
  onOpenNode,
  onStop,
  onDispatch,
  className,
  style,
}: {
  items: OperatorFrontierItem[]
  /** Directions whose turn yielded (children/operator/external action): the
   *  board reports them separately from pending work, and the console must show
   *  them as "等待中" instead of letting them look like missing work. */
  waiting?: BoardItem[]
  onOpen: () => void
  /** Cross-page link: a frontier row selects its step node (`s:<intent id>`). */
  onOpenNode?: (graphNodeID: string) => void
  /** Unified stop/park with mandatory reason. */
  onStop?: (target: StopTarget) => void
  /** Explicit dispatch of selected ready directions. Each one goes through the
   *  same admission check as a single dispatch; the result names the refusals. */
  onDispatch?: (ids: string[]) => Promise<{ started: number; refused: string[] }>
  className?: string
  style?: React.CSSProperties
}) {
  // The server keeps parked directions out of the working frontier view and
  // returns it in heat order (docs/07 §3.2). Do not re-sort here: a second
  // ordering would hide the signal the heat exists to show.
  const activeItems = items
  const blocked = activeItems.filter((f) => !f.ready).length
  const ordered = activeItems
  // Selection is an operator choice, not board state: an id that stopped being
  // ready (a run started, someone stopped it) drops out instead of being
  // dispatched from a stale row.
  const [selected, setSelected] = useState<string[]>([])
  const [dispatching, setDispatching] = useState(false)
  const [dispatchNote, setDispatchNote] = useState('')
  const activeSelected = selected.filter((id) => ordered.some((f) => f.id === id && f.ready))
  const toggle = (id: string, on: boolean) =>
    setSelected((cur) => (on ? [...cur.filter((x) => x !== id), id] : cur.filter((x) => x !== id)))

  async function dispatchSelected() {
    if (!onDispatch || activeSelected.length === 0) return
    setDispatching(true)
    setDispatchNote('')
    try {
      const result = await onDispatch(activeSelected)
      setDispatchNote(
        result.refused.length === 0
          ? `已派发 ${result.started} 条；每条都走同一套并发与暂停检查。`
          : `已派发 ${result.started} 条，${result.refused.length} 条未起：${result.refused.join('；')}`,
      )
      setSelected([])
    } finally {
      setDispatching(false)
    }
  }
  return (
    <Panel
      title={
        <span className="flex items-center gap-1.5">
          <Target className="h-3.5 w-3.5 text-ink-3" /> 阻塞原因
          {blocked > 0 && (
            <Badge size="sm" variant="warning" title="当前列表中已停止（被叫停或上一轮运行失败）的意图">
              {blocked} 被挡
            </Badge>
          )}
          {waiting.length > 0 && (
            <Badge size="sm" variant="secondary" title="等待意图 / 操作员 / 外部动作的意图">
              {waiting.length} 等待中
            </Badge>
          )}
        </span>
      }
      extra={
        <div className="flex items-center gap-1">
          {onDispatch && activeSelected.length > 0 && (
            <Button
              size="xs"
              variant="soft"
              disabled={dispatching}
              title="按顺序显式派发勾选的意图；撞上限的原样退回并说明是哪条"
              onClick={dispatchSelected}
            >
              {dispatching ? '派发中…' : `派发所选 ${activeSelected.length}`}
            </Button>
          )}
          <Button size="xs" variant="ghost" onClick={onOpen}>
            图谱
          </Button>
        </div>
      }
      className={'flex min-h-0 flex-col ' + (className ?? '')}
      style={style}
      bodyClassName="min-h-0 flex-1 overflow-y-auto p-0"
    >
      {dispatchNote && (
        <div className="border-b border-hairline px-3 py-2 text-meta leading-relaxed text-ink-3" data-testid="overview-dispatch-note">
          {dispatchNote}
        </div>
      )}
      {waiting.length > 0 && (
        <div className="border-b border-hairline px-3 py-2.5" data-testid="overview-waiting-intents">
          <div className="zrcin-eyebrow">等待中（不是卡住：已让出槽位）</div>
          <ul className="mt-1.5 space-y-1">
            {waiting.map((item) => {
              const label = (
                // The status goes under the title, not beside it: sharing one row
                // with `shrink-0` left the title 83px in the 330px pane, so
                // 「整理本轮原始证据」 printed as 「整理本轮原…」 even at 1280.
                <div className="min-w-0">
                  <div className="truncate text-caption text-ink" title={item.title}>
                    {item.title}
                  </div>
                </div>
              )
              return (
                <li
                  key={item.id}
                  className="flex items-start gap-1 rounded-lg transition-colors hover:bg-surface-2 focus-within:bg-surface-2"
                >
                  <div className="min-w-0 flex-1">
                    {onOpenNode ? (
                      <ListRow
                        onClick={() => onOpenNode(`s:${item.id}`)}
                        title="在图谱中选中这条意图"
                        leading={<StatusIndicator compact status="warning" label="等待" className="shrink-0" />}
                        className="items-center rounded-lg px-2 py-1.5 hover:bg-transparent"
                      >
                        {label}
                      </ListRow>
                    ) : (
                      <div className="flex items-center gap-2 px-2 py-1.5">
                        <StatusIndicator compact status="warning" label="等待" className="shrink-0" />
                        {label}
                      </div>
                    )}
                  </div>
                  {onStop && (
                    <StopIntentButton
                      title={item.title}
                      onStop={() => onStop({ id: item.id, title: item.title })}
                      className="mt-1"
                    />
                  )}
                </li>
              )
            })}
          </ul>
        </div>
      )}
      {activeItems.length === 0 ? (
        waiting.length === 0 ? (
          <EmptyState
            compact
            icon={Target}
            title="没有待办意图"
            action={
              <Button size="xs" variant="outline" onClick={onOpen}>
                去图谱
              </Button>
            }
          />
        ) : null
      ) : (
        <ul className="divide-y divide-hairline/70">
          {activeItems.length > 0 && blocked === 0 && (
            <li className="px-3 py-2 text-meta text-ink-3" data-testid="overview-no-blockers">
              当前列表没有不可起跑的意图。
            </li>
          )}
          {ordered.map((f) => {
            // Markers are display-only: a row from an older board simply has no
            // new fields, so nothing is invented for it.
            const markers = frontierMarkers(f)
            const changedText = frontierPremiseChangedText(f)
            const body = (
              <div className="min-w-0">
                <div className="truncate text-ui text-ink">{f.title}</div>
                {markers.length > 0 && (
                  <div className="mt-1 flex flex-wrap items-center gap-1">
                    {markers.map((marker) => (
                      <Badge key={marker.key} size="sm" variant={marker.tone} title={marker.detail}>
                        {marker.label}
                      </Badge>
                    ))}
                  </div>
                )}
                <div className="mt-0.5 flex flex-wrap gap-x-2 gap-y-0.5 text-meta text-ink-3">
                  {f.last_stop && <span>上轮 {f.last_stop}</span>}
                  {f.last_declared !== undefined && <span>声明 {f.last_declared}</span>}
                  {changedText && <span className="text-warning">{changedText}</span>}
                  {!f.premise_issues?.length && f.blocked_on?.length
                    ? <span className="text-caution">挂载事实失效：{f.blocked_on.join('、')}</span> : null}
                </div>
                {!!f.no_evidence_facts?.length && (
                  <div className="mt-1 text-meta leading-relaxed text-ink-3">
                    无原始证据：{f.no_evidence_facts.join('、')}（仅标注，不拦派发）
                  </div>
                )}
                {!!f.premise_out_of_scope?.length && (
                  <div className="mt-1 text-meta leading-relaxed text-ink-3">
                    跨目标前提：{f.premise_out_of_scope.join('、')}（只作类比参考，不构成本目标证据；不拦派发）
                  </div>
                )}
                {!!f.premise_issues?.length && (
                  <div className="mt-1 space-y-0.5 text-meta leading-relaxed text-caution">
                    {f.premise_issues.map(({ fact_id, reason }) => (
                      <div key={fact_id} className="break-words">
                        <span className="font-mono">{fact_id}</span> · {reason}
                      </div>
                    ))}
                    {!!f.omitted_premise_issues && <div>另有 {f.omitted_premise_issues} 条挂载事实失效</div>}
                  </div>
                )}
              </div>
            )
            const gateLabel = f.ready
              ? '可起跑'
              : f.stopped_by
                ? `已停止（${stopActorLabel(f.stopped_by)}）`
                : '上一轮运行失败'
            const gate = (
              <StatusIndicator
                compact
                status={f.ready ? 'success' : 'warning'}
                label={gateLabel}
                className="mt-0.5 shrink-0"
              />
            )
            return (
              <li
                key={f.id}
                className="flex items-start gap-1 transition-colors hover:bg-surface-2 focus-within:bg-surface-2"
              >
                {onDispatch && f.ready && (
                  <div className="pl-2.5 pt-3">
                    <Checkbox
                      checked={activeSelected.includes(f.id)}
                      onCheckedChange={(on) => toggle(f.id, on)}
                      aria-label={`选择「${f.title}」以便批量派发`}
                    />
                  </div>
                )}
                <div className="min-w-0 flex-1">
                  {onOpenNode ? (
                    <ListRow
                      data-testid="overview-frontier-link"
                      onClick={() => onOpenNode(`s:${f.id}`)}
                      title="在图谱中选中这条意图"
                      leading={gate}
                      className="items-start rounded-none px-3 py-2.5 hover:bg-transparent [&>span]:block"
                    >
                      {body}
                    </ListRow>
                  ) : (
                    <div className="flex items-start gap-3 px-3 py-2.5">
                      {gate}
                      {body}
                    </div>
                  )}
                </div>
                {onStop && (
                  <StopIntentButton
                    title={f.title}
                    onStop={() => onStop({ id: f.id, title: f.title })}
                    className="mt-2.5 mr-1"
                  />
                )}
              </li>
            )
          })}
        </ul>
      )}
    </Panel>
  )
}

/**
 * Recent facts behind one disclosure: the rows are unchanged (kind, id,
 * evidence count, status, graph link), only their default visibility is. 默认
 * 展开——最近事实是核对现场的第一手证据；操作员收起后按路径记住，列表超过
 * 320px 由自身滚动，不把整页撑长。
 */
function FactsDisclosure({
  items,
  onOpen,
  onOpenNode,
}: {
  items: BoardItem[]
  onOpen: () => void
  /** Cross-page link: a recent fact opens as its graph node (`f:<id>`). */
  onOpenNode?: (graphNodeID: string) => void
}) {
  const [open, setOpen] = useSessionState('overview.facts', true)
  return (
    <details
      open={open}
      onToggle={(e) => setOpen(e.currentTarget.open)}
      className="zrcin-panel col-span-full shrink-0 rounded-xl [&[open]>summary>svg]:rotate-180"
      data-testid="overview-facts"
    >
      <summary className="flex cursor-pointer list-none items-center gap-2 px-4 py-3 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 [&::-webkit-details-marker]:hidden">
        <Network className="h-4 w-4 shrink-0 text-ink-3" aria-hidden="true" />
        <span className="zrcin-section-title">最近事实</span>
        <span className="zrcin-nums font-mono text-meta text-ink-3">{items.length}</span>
        <ChevronDown className="ml-auto h-4 w-4 shrink-0 text-ink-3 transition-transform" />
      </summary>
      <div className="max-h-[320px] overflow-y-auto border-t border-hairline">
        {items.length === 0 ? (
          <EmptyState
            compact
            icon={Network}
            title="还没有事实"
            action={
              <Button size="xs" variant="outline" onClick={onOpen}>
                去图谱
              </Button>
            }
          />
        ) : (
          <ul className="divide-y divide-hairline/70">
            {items.map((f) => {
              const body = (
                <div className="min-w-0">
                  <div className="truncate text-ui text-ink">{f.title}</div>
                  <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-meta text-ink-3">
                    <span className="zrcin-break font-mono">{f.id}</span>
                    <span>证据 {f.evidence ?? 0}</span>
                    {f.origin && (
                      <Badge variant={originVariant(f.origin)} size="sm">
                        {f.origin}
                      </Badge>
                    )}
                    {f.source_ref?.startsWith('ioa:') && (
                      <Badge
                        variant="outline"
                        size="sm"
                        title="来自 harness IOA 记录：子会话在账本外，没有 usage、工具事件与独立 run"
                      >
                        IOA · 账本外
                      </Badge>
                    )}
                    {f.withdrawn && <Badge variant="warning" size="sm">已撤回</Badge>}
                  </div>
                </div>
              )
              return (
                <li key={f.id}>
                  {onOpenNode ? (
                    <ListRow
                      data-testid="overview-fact-link"
                      onClick={() => onOpenNode(`f:${f.id}`)}
                      title="在图谱中打开这条事实"
                      leading={
                        <Badge variant={kindVariant(f.kind)} size="sm" className="mt-0.5 shrink-0">
                          {f.kind}
                        </Badge>
                      }
                      className="items-start rounded-none px-3 py-2.5 [&>span]:block"
                    >
                      {body}
                    </ListRow>
                  ) : (
                    <div className="flex items-start gap-3 px-3 py-2.5">
                      <Badge variant={kindVariant(f.kind)} size="sm" className="mt-0.5 shrink-0">
                        {f.kind}
                      </Badge>
                      {body}
                    </div>
                  )}
                </li>
              )
            })}
          </ul>
        )}
      </div>
    </details>
  )
}

// ---- briefing (inside the diagnostics expander) ---------------------------

/** The board as one sentence, plus the only number the decider actually reads:
 *  the digest. The panels below show the ledger; this strip shows the briefing —
 *  what the next round will be told, and whether there will be a next round at
 *  all. `digest` is the same value the heartbeat compares with `last_digest`, so
 *  "same" means the next wake is skipped, not that nothing is happening.
 *
 *  It reports, it does not judge: no same-family call, no coverage arithmetic
 *  beyond "a host has no direction that names it". Those stay with the commander
 *  (D54/D59). */
function BriefingBar({ board }: { board: BoardResponse }) {
  const [open, setOpen] = useState(false)
  const dec = board.decider
  const digest = board.digest ?? ''
  const last = dec?.last_digest ?? ''
  const same = Boolean(digest && last && digest === last)

  const stopped = board.intents.stopped ?? 0
  const pending = Math.max(0, board.intents.pending - stopped)
  const running = board.running_intents ?? []
  const quiet = running.filter((it) => (it.pulse?.idle_seconds ?? 0) >= QUIET_SECONDS)
  // The annotation, not `!ready`: stopped pending rows have their own brief
  // entries, and a mounted-fact annotation does not clear ready. The server keeps
  // parked directions out of the frontier.
  const blocked = (board.frontier ?? []).filter((f) => (f.blocked_on?.length ?? 0) > 0)
  const ports = board.ports ?? []
  const uncovered = (board.coverage ?? []).filter((c) => !c.open && !c.running)

  const parts = [
    pending > 0 ? `${fmtInt(pending)} 个意图待派` : '没有待派意图',
    board.intents.running > 0
      ? `${fmtInt(board.intents.running)} 个在跑${quiet.length ? `（${quiet.length} 个静默 >5m）` : ''}`
      : '没有在跑的 run',
    blocked.length ? `${blocked.length} 条挂载事实失效` : null,
    (board.intents.waiting ?? 0) > 0 ? `${board.intents.waiting} 个意图等待中` : null,
    stopped ? `${stopped} 个已停止` : null,
    ports.length ? `${ports.length} 组端口` : null,
    uncovered.length ? `${uncovered.length} 台主机没有意图覆盖` : null,
  ].filter(Boolean)

  const verdict = !dec?.enabled
    ? 'commander未启用：摘要只作观测'
    : !last
      ? '还没有决策轮'
      : same
        ? '与上次决策一致：唤醒会被跳过'
        : '有变化：下一次唤醒会跑一轮'

  return (
    <div className="zrcin-inset shrink-0 rounded-lg">
      <div className="flex flex-wrap items-center gap-2 px-3 py-2">
        <span className="flex items-center gap-1.5 text-caption font-medium text-ink">
          <ScrollText className="h-3.5 w-3.5 text-ink-3" /> 作战简报
        </span>
        <Badge
          size="sm"
          variant={!dec?.enabled ? 'muted' : same ? 'muted' : 'warning'}
          className="font-mono"
          title={`本轮 ${digest || '—'}${last ? ` · 上次决策 ${last}` : ''}`}
        >
          摘要 {digest ? digest.slice(0, 8) : '—'}
        </Badge>
        <span className="text-meta text-ink-3">{verdict}</span>
        <Button size="xs" variant="ghost" className="ml-auto" onClick={() => setOpen((v) => !v)}>
          {open ? <ChevronUp className="h-3.5 w-3.5" /> : <ChevronDown className="h-3.5 w-3.5" />}
          {open ? '收起' : '展开'}
        </Button>
      </div>

      <div className="zrcin-break px-3 pb-2.5 text-caption leading-relaxed text-ink-2">{parts.join(' · ')}</div>

      {open && (
        <div className="grid gap-x-5 gap-y-3 border-t border-hairline px-3 py-3 text-meta xl:grid-cols-2">
          <BriefGroup label="挂载事实失效" empty="没有挂载事实失效的意图">
            {blocked.map((f) => (
              <div key={f.id} className="truncate" title={f.title}>
                {f.title}
                <span className="ml-1 text-caution">（{(f.blocked_on ?? []).join('、') || '—'}）</span>
              </div>
            ))}
          </BriefGroup>
          <BriefGroup label="端口观测" empty="还没有 service 事实">
            {ports.map((p) => (
              <div key={p.port} className="truncate font-mono zrcin-nums">
                {p.port} × {p.hosts.length}
              </div>
            ))}
          </BriefGroup>
          <BriefGroup label="未覆盖主机" empty="每一台已知主机都有意图">
            {uncovered.slice(0, 8).map((c) => (
              <div key={c.host} className="truncate font-mono">
                {c.host}
                {c.services ? <span className="ml-1 text-ink-3">{c.services} 服务</span> : null}
              </div>
            ))}
            {uncovered.length > 8 && <div className="text-ink-3">还有 {uncovered.length - 8} 台…</div>}
          </BriefGroup>
        </div>
      )}
    </div>
  )
}

function BriefGroup({
  label,
  empty,
  children,
}: {
  label: string
  empty: string
  children: React.ReactNode
}) {
  // Children arrive as one node, an array from a map, or an array of those when
  // a group has a second expression (the "还有 N 台…" line). Flatten one level
  // so a group with no rows still gets its empty state instead of rendering [].
  const items = (Array.isArray(children) ? children.flat(1) : [children]).filter(Boolean)
  return (
    <div className="min-w-0">
      <div className="zrcin-eyebrow mb-1">{label}</div>
      {items.length === 0 ? <div className="text-ink-3">{empty}</div> : items}
    </div>
  )
}

// ---- onboarding -----------------------------------------------------------

function Onboarding({
  scope,
  bound,
  defaultNode,
  deciderPaused,
  canStart,
  starting,
  onStart,
  onNewGoal,
  onNavigate,
}: {
  scope: string
  bound: { id: string; transport?: string }[]
  defaultNode: string
  deciderPaused: boolean
  canStart: boolean
  starting: boolean
  onStart: () => void
  onNewGoal: () => void
  onNavigate?: (view: string) => void
}) {
  return (
    <Panel title="从这里开始">
      <div className="grid gap-6 md:grid-cols-3">
        <div className="min-w-0 space-y-2.5">
          <div className="flex items-center gap-2 text-ui font-semibold text-ink">
            <span className="flex h-5 w-5 items-center justify-center rounded-full bg-primary/12 font-mono text-meta zrcin-nums text-primary">1</span>
            写项目简报
          </div>
          <p className="text-caption leading-relaxed text-ink-2">
            简报与约束原样进入每次派发与决策。
          </p>
          <div className="zrcin-inset zrcin-break rounded-lg px-2.5 py-2 font-mono text-meta leading-relaxed text-ink-3">
            {scope || '未指定'}
          </div>
          <Button size="xs" variant="ghost" onClick={() => window.location.assign('/g/?view=projects')}>
            去改项目简报
          </Button>
        </div>
        <div className="min-w-0 space-y-2.5">
          <div className="flex items-center gap-2 text-ui font-semibold text-ink">
            <span className="flex h-5 w-5 items-center justify-center rounded-full bg-primary/12 font-mono text-meta zrcin-nums text-primary">2</span>
            目标（可先不定）
          </div>
          <Button size="xs" variant="outline" onClick={onNewGoal}>
            <Flag className="h-3.5 w-3.5" /> 新建目标
          </Button>
        </div>
        <div className="min-w-0 space-y-2.5">
          <div className="flex items-center gap-2 text-ui font-semibold text-ink">
            <span className="flex h-5 w-5 items-center justify-center rounded-full bg-primary/12 font-mono text-meta zrcin-nums text-primary">3</span>
            执行器
          </div>
          <div className="flex flex-wrap gap-1">
            {bound.length ? (
              bound.map((n) => (
                <Badge key={n.id} variant={n.id === defaultNode ? 'primary' : 'secondary'} className="font-mono">
                  {n.id}
                  {n.id === defaultNode ? ' · 首选' : ''}
                </Badge>
              ))
            ) : (
              <Badge variant="warning">还没有启用执行器</Badge>
            )}
          </div>
          <Button size="xs" variant="ghost" onClick={() => onNavigate?.('runtime')}>
            查看执行宿主
          </Button>
        </div>
      </div>
      <div className="mt-4 flex flex-wrap items-center gap-2 border-t border-hairline pt-4">
        <Button
          size="sm"
          className="ml-auto"
          onClick={onStart}
          disabled={!canStart || deciderPaused}
          loading={starting}
          loadingLabel="已排队…"
          title={
            !canStart
              ? '还没有启用执行器：先到「执行环境」检查执行器状态'
              : deciderPaused
                ? '项目已暂停：先点顶部「继续项目」'
                : undefined
          }
        >
          开始运行
        </Button>
      </div>
    </Panel>
  )
}

// ---- helpers --------------------------------------------------------------

/** A labelled mono value: 11px label, 12px tabular number/ID. */
function Row({ label, value }: { label: string; value: React.ReactNode }) {
  return (
    <div className="min-w-0">
      <div className="text-meta leading-4 text-ink-3">{label}</div>
      <div
        className="truncate font-mono text-caption leading-5 zrcin-nums text-ink-2"
        title={typeof value === 'string' ? value : undefined}
      >
        {value}
      </div>
    </div>
  )
}

/** A quiet section inside a panel: 11px label + hairline, so detail hierarchies
 *  read as sections rather than as nested cards. */
function SubSection({
  label,
  extra,
  children,
}: {
  label: string
  extra?: React.ReactNode
  children: React.ReactNode
}) {
  return (
    <div className="mt-3 border-t border-hairline pt-3">
      <div className="mb-2 flex items-center gap-2">
        <span className="text-meta font-medium text-ink-3">{label}</span>
        {extra && <span className="ml-auto">{extra}</span>}
      </div>
      {children}
    </div>
  )
}
