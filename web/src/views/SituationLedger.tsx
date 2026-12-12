import { useEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode } from 'react'
import { Maximize2, Minimize2 } from 'lucide-react'
import { Badge, Button, Callout, EmptyState, Meter, SkeletonList, StatTile } from '@cyber/ui'
import { cn } from '@cyber/theme'
import { Page } from '@/components/Page'
import { api } from '@/lib/api'
import { usePoll } from '@/lib/hooks'
import { fmtAgo, fmtInt, fmtSpanCoarse, fmtTime } from '@/lib/format'
import { PHASE_LABEL, phaseOf, isPhaseActive } from '@/lib/decider'
import type { BoardItem, BoardResponse, UsageBreakdown } from '@/lib/types'
import {
  actorIndex,
  assignSlots,
  busSide,
  mergeChanges,
  orderPending,
  toFlowEvents,
  type ChangeRow,
} from '@/situation/flow'
import { FlowStage } from '@/situation/stage'

/**
 * 运行态势：项目级大屏，数据全部来自 board / api.changes / api.usageBreakdown。
 * 没有上报的数字显示「未知」，不显示 0；计数条里的「线索」读 facts.notes
 * （kind=note 的事实行计数）。executor没有固定阵列——运行中意图 + 脉冲就是
 * executor本身；左总线是运行中的意图、右总线是待派发的意图，槽位按意图 ID
 * 稳定取 --actor-* 标识色，没有意图归属的行保持灰阶。
 *
 * 观感是本页专用的 HUD 框架（.zrcin-hud-*，UI DESIGN.md §5.5 登记的变体）：
 * 方角细线面板、骑边等宽标题、格间细线；其他页面不受影响。
 *
 * 全屏：页头按钮或 F 键进入应用内全屏（onImmersiveChange 上报外壳，外壳据此
 * 不渲染侧栏；列宽放宽到 320px），Esc 或再按 F 退出。
 * prefers-reduced-motion 时画布不飞粒子，只画静态弧线高亮（stage.tsx）。
 */

/** 意图 ID 的标识色 token 引用（style 写 CSS 变量，TSX 无字面量颜色）。 */
function actorVar(intentID: string): CSSProperties {
  return { '--zrcin-actor': `var(--actor-${actorIndex(intentID) + 1})` } as CSSProperties
}

/** 未上报的数字：显示「未知」，不显示 0。 */
function Unknown() {
  return <span className="text-ink-3">未知</span>
}

function Count({ value }: { value: number | undefined }) {
  return <>{value === undefined ? <Unknown /> : fmtInt(value)}</>
}

/** HUD 面板：方角细线 + 骑边等宽标题（编号 / 名称）+ 右侧对齐计数。 */
function Hud({
  index,
  title,
  count,
  testid,
  className,
  bodyClassName,
  children,
}: {
  index: string
  title: string
  count?: ReactNode
  testid?: string
  className?: string
  bodyClassName?: string
  children: ReactNode
}) {
  return (
    <section className={cn('zrcin-hud flex min-h-0 flex-col', className)} data-testid={testid} aria-label={title}>
      <span className="zrcin-hud-title">
        {index} / {title}
      </span>
      {count !== undefined && <span className="zrcin-hud-count zrcin-nums">{count}</span>}
      <div className={cn('min-h-0 flex-1 px-3 pb-3 pt-5', bodyClassName)}>{children}</div>
    </section>
  )
}

function usageRow(label: string, total: number | undefined) {
  return (
    <div key={label} className="flex items-baseline justify-between gap-2 py-1.5">
      <span className="text-caption text-ink-2">{label}</span>
      <span className="zrcin-nums font-mono text-caption text-ink">{total === undefined ? '—' : fmtInt(total)}</span>
    </div>
  )
}

function usageBuckets(usage: UsageBreakdown | undefined) {
  if (!usage) return null
  return [
    usageRow('commander', usage.commander?.total),
    usageRow('executor（含支援）', usage.executor_total?.total),
    usageRow('裁判 JEV', usage.judge?.jev?.total),
    usageRow('裁判 LLM', usage.judge?.llm?.total),
    usageRow('合计', usage.all?.total),
  ]
}

function CounterBar({ board }: { board?: BoardResponse }) {
  const intents = board?.intents
  const facts = board?.facts
  return (
    <section className="zrcin-hud shrink-0" aria-label="运行计数">
      <div className="zrcin-hud-metrics grid-cols-4 @min-[560px]:grid-cols-8">
        <StatTile label="待派发" value={<Count value={intents?.pending} />} tone={intents?.pending ? 'default' : 'muted'} />
        <StatTile label="运行中" value={<Count value={intents?.running} />} tone={intents?.running ? 'primary' : 'muted'} />
        <StatTile label="完成" value={<Count value={intents?.done} />} tone={intents?.done ? 'default' : 'muted'} />
        <StatTile label="已停放" value={<Count value={intents?.parked} />} tone={intents?.parked ? 'default' : 'muted'} />
        <StatTile label="事实" value={<Count value={facts?.total} />} tone={facts?.total ? 'default' : 'muted'} />
        <StatTile label="线索" value={<Count value={facts?.notes} />} tone={facts?.notes ? 'default' : 'muted'} />
        <StatTile label="证据" value={<Count value={board?.evidence} />} tone={board?.evidence ? 'default' : 'muted'} />
        <StatTile label="运行" value={<Count value={board?.runs.running} />} tone={board?.runs.running ? 'primary' : 'muted'} />
      </div>
    </section>
  )
}

function CommanderPanel({ board }: { board?: BoardResponse }) {
  const dec = board?.decider
  const phase = phaseOf(dec)
  const active = isPhaseActive(phase)
  // commander相关一律 --primary（语义判定照旧走语义色）。
  const dot = active || !dec?.paused ? 'bg-primary' : 'bg-warning'
  const ctxTokens = dec?.context_tokens
  const ctxWindow = dec?.context_window
  // 服务端算好的 context_percent 优先；缺了再由 tokens/window 推，两者都缺是未知。
  const ctxPercent =
    typeof dec?.context_percent === 'number'
      ? (dec.context_percent >= 0 && dec.context_percent <= 100 ? dec.context_percent : null)
      : typeof ctxTokens === 'number' && typeof ctxWindow === 'number' && ctxWindow > 0
        ? (ctxTokens / ctxWindow) * 100
        : null
  return (
    <Hud index="01" title="commander" testid="situation-commander" count={dec ? `第 ${fmtInt(dec.rounds)} 轮` : undefined}>
      {!dec ? (
        <SkeletonList count={3} />
      ) : (
        <div className="space-y-3">
          <div className="flex items-center gap-2">
            <span className={cn('size-1.5 shrink-0 rounded-full', dot)} aria-hidden="true" />
            <span className="text-ui font-medium text-ink">{dec.paused ? '已暂停' : (PHASE_LABEL[phase] ?? phase)}</span>
          </div>
          <div className="space-y-1.5">
            <div className="flex items-baseline justify-between gap-2">
              <span className="text-caption text-ink-2">上下文占用</span>
              <span className="zrcin-nums font-mono text-meta text-ink-3">
                {ctxPercent === null ? <Unknown /> : `${Math.round(ctxPercent)}%`}
              </span>
            </div>
            {ctxPercent !== null && (
              <Meter value={ctxPercent} max={100} tone="primary" aria-label="commander上下文占用" />
            )}
          </div>
          <div className="flex items-baseline justify-between gap-2">
            <span className="text-caption text-ink-2">心跳间隔</span>
            <span className="zrcin-nums font-mono text-caption text-ink">
              {typeof dec.heartbeat_seconds === 'number' ? fmtSpanCoarse(dec.heartbeat_seconds) : <Unknown />}
            </span>
          </div>
        </div>
      )}
    </Hud>
  )
}

/** guard 活动表里这一意图的未完成工具调用数；没上报就是未知。 */
function openToolsOf(board: BoardResponse | undefined, intentID: string): number | undefined {
  const entry = board?.guard?.activity?.find((item) => item.intent_id === intentID)
  return entry?.open_tools
}

function RunningIntentRow({ item, board }: { item: BoardItem; board?: BoardResponse }) {
  const pulse = item.pulse
  const ctxKnown = typeof pulse?.context_tokens === 'number' && typeof pulse?.context_window === 'number' && pulse.context_window > 0
  const openTools = openToolsOf(board, item.id)
  return (
    <li className="zrcin-actor-edge space-y-1.5 py-2.5 pl-2.5" style={actorVar(item.id)} data-testid="situation-running-intent">
      <div className="flex items-center gap-2">
        <span className="zrcin-actor-dot size-1.5 shrink-0" aria-hidden="true" />
        <span className="min-w-0 truncate text-ui font-medium text-ink" title={item.title}>{item.title}</span>
        <span className="zrcin-nums ml-auto shrink-0 font-mono text-meta text-ink-3">
          {pulse ? <>空闲 {fmtSpanCoarse(pulse.idle_seconds)}</> : <Unknown />}
        </span>
      </div>
      {ctxKnown && (
        <Meter
          value={pulse!.context_tokens!}
          max={pulse!.context_window!}
          fill={`var(--actor-${actorIndex(item.id) + 1})`}
          aria-label={`${item.title} 上下文占用`}
        />
      )}
      <div className="zrcin-break font-mono text-meta leading-4 text-ink-3">
        当前工具 {pulse?.last_tool || '—'} · 未完成工具调用 <Count value={openTools} />
      </div>
    </li>
  )
}

function RunningPanel({ board, slots }: { board?: BoardResponse; slots: ReturnType<typeof assignSlots> }) {
  const running = board?.running_intents ?? []
  return (
    <Hud index="02" title="运行中的意图" testid="situation-running" count={running.length} className="min-h-32">
      {!board ? (
        <SkeletonList count={3} />
      ) : running.length === 0 ? (
        <EmptyState compact title="没有运行中的意图" />
      ) : (
        <ul className="zrcin-hud-rows -my-1">
          {slots.map((slot) => {
            const item = running.find((entry) => entry.id === slot.intent)
            return item ? <RunningIntentRow key={slot.intent} item={item} board={board} /> : null
          })}
        </ul>
      )}
    </Hud>
  )
}

function FrontierPanel({ board }: { board?: BoardResponse }) {
  const frontier = board?.operator_frontier ?? board?.frontier ?? []
  return (
    <Hud index="04" title="前沿" testid="situation-frontier">
      {!board ? (
        <SkeletonList count={2} />
      ) : frontier.length === 0 ? (
        <EmptyState compact title="前沿为空" />
      ) : (
        <ul className="zrcin-hud-rows -my-0.5">
          {frontier.map((item) => (
            <li key={item.id} className="flex items-center gap-2 py-1.5">
              {/* 待派发前沿行：意图名左侧的标识色圆点；判定仍是语义徽标。 */}
              <span className="zrcin-actor-dot size-1.5 shrink-0" style={actorVar(item.id)} aria-hidden="true" />
              <span className="min-w-0 truncate text-caption text-ink" title={item.title}>{item.title}</span>
              <span className="ml-auto flex shrink-0 items-center gap-1">
                {item.ready && <Badge variant="success" size="sm">就绪</Badge>}
                {!item.ready && <Badge variant="warning" size="sm">受阻</Badge>}
                {(item.premise_changed?.length ?? 0) > 0 && <Badge variant="caution" size="sm">前提变化</Badge>}
              </span>
            </li>
          ))}
        </ul>
      )}
    </Hud>
  )
}

function RecentFactsPanel({ board }: { board?: BoardResponse }) {
  const facts = board?.recent_facts ?? []
  return (
    <Hud index="05" title="最近事实" testid="situation-recent-facts">
      {!board ? (
        <SkeletonList count={2} />
      ) : facts.length === 0 ? (
        <EmptyState compact title="没有事实" />
      ) : (
        <ul className="zrcin-hud-rows -my-0.5">
          {facts.slice(0, 6).map((fact) => (
            <li key={fact.id} className="min-w-0 py-1.5">
              <div className="flex items-baseline gap-2">
                <span className="min-w-0 truncate text-caption text-ink" title={fact.title}>{fact.title}</span>
                <span className="zrcin-nums ml-auto shrink-0 font-mono text-meta text-ink-3">{fmtAgo(fact.created_at)}</span>
              </div>
              <div className="font-mono text-meta leading-4 text-ink-3">{fact.kind}</div>
            </li>
          ))}
        </ul>
      )}
    </Hud>
  )
}

function DonePanel({ board }: { board?: BoardResponse }) {
  const done = board?.done_intents ?? []
  return (
    <Hud index="06" title="完成的意图" testid="situation-done" count={done.length}>
      {!board ? (
        <SkeletonList count={2} />
      ) : done.length === 0 ? (
        <EmptyState compact title="没有完成的意图" />
      ) : (
        <ul className="space-y-1">
          {done.slice(-8).map((id) => (
            <li key={id} className="zrcin-break font-mono text-meta leading-4 text-ink-2">{id}</li>
          ))}
        </ul>
      )}
    </Hud>
  )
}

function ChangesPanel({ rows, error }: { rows: ChangeRow[]; error?: string }) {
  const latest = [...rows].slice(-30).reverse()
  return (
    <Hud index="07" title="账本变更流" testid="situation-changes" count={rows.length} className="h-full">
      {error && <Callout tone="destructive">{error}</Callout>}
      {latest.length === 0 && !error ? (
        <EmptyState compact title="账本还没有变更" />
      ) : (
        <ul className="zrcin-scroll h-full space-y-0.5 overflow-y-auto">
          {latest.map((row) => (
            <li key={row.seq} className="flex items-baseline gap-2 py-0.5">
              <span className="zrcin-nums w-10 shrink-0 font-mono text-meta text-ink-3">{row.seq}</span>
              {row.kind === 'intent' && (
                <span className="zrcin-actor-dot size-1.5 shrink-0 self-center" style={actorVar(row.id)} aria-hidden="true" />
              )}
              <Badge variant="outline" size="sm">{row.kind}</Badge>
              <span className="zrcin-break min-w-0 font-mono text-meta text-ink-2">{row.id}</span>
              <span className="zrcin-nums ml-auto shrink-0 font-mono text-meta text-ink-3">{fmtTime(row.at)}</span>
            </li>
          ))}
        </ul>
      )}
    </Hud>
  )
}

function UsagePanel({ usage, error }: { usage?: UsageBreakdown; error?: string }) {
  return (
    <Hud index="08" title="用量" testid="situation-usage" className="h-full">
      {error && <Callout tone="destructive">{error}</Callout>}
      {!usage && !error ? (
        <SkeletonList count={4} />
      ) : (
        <div className="zrcin-hud-rows">{usageBuckets(usage)}</div>
      )}
    </Hud>
  )
}

function SituationBody({ board, wide }: { board?: BoardResponse; wide: boolean }) {
  // 变更流的游标续拉：每页用上一页的 next_cursor，flow.ts 按 seq 去重。
  const cursorRef = useRef('')
  const changes = usePoll(
    () =>
      api
        .changes(cursorRef.current ? { cursor: cursorRef.current } : {})
        .then((page) => {
          cursorRef.current = page.next_cursor || cursorRef.current
          return page
        }),
    5000,
  )
  const usage = usePoll(() => api.usageBreakdown(), 15000)

  const [rows, setRows] = useState<ChangeRow[]>([])
  useEffect(() => {
    if (changes.data?.changes?.length) setRows((prev) => mergeChanges(prev, changes.data!.changes))
  }, [changes.data])

  const factIntents = useMemo(() => {
    const map = new Map<string, string>()
    for (const fact of board?.recent_facts ?? []) {
      if (fact.intent_id) map.set(fact.id, fact.intent_id)
    }
    return map
  }, [board?.recent_facts])

  const events = useMemo(() => toFlowEvents(rows, factIntents), [rows, factIntents])
  const slots = useMemo(() => assignSlots(board?.running_intents ?? []), [board?.running_intents])

  // 左总线 = 运行中的意图；右总线 = 待派发（前沿的 ready 排前，缺前沿退回
  // open_intents 原序）。各收拢到 8 个槽，余数画「+N」。
  const left = useMemo(
    () => busSide(slots.map((slot) => ({ intent: slot.intent, title: slot.title, actor: slot.actor }))),
    [slots],
  )
  const pendingOrder = useMemo(
    () => orderPending(board?.frontier ?? board?.operator_frontier, board?.open_intents),
    [board?.frontier, board?.operator_frontier, board?.open_intents],
  )
  const right = useMemo(
    () => busSide(pendingOrder.map(({ id, title }) => ({ intent: id, title, actor: actorIndex(id) }))),
    [pendingOrder],
  )
  const idle = left.slots.length === 0 && right.slots.length === 0

  return (
    // ≥900px 容器时根占满 wrapper 高度，三行网格（auto/1fr/200px）才锁得住
    // 视口；窄容器高度随内容，整页滚动。
    <div
      className={cn(
        'zrcin-hud-page grid gap-3 @min-[900px]:h-full @min-[900px]:min-h-0',
        wide && 'zrcin-hud-wide',
      )}
      data-testid="situation-body"
    >
      {/* 行 1：计数条。 */}
      <CounterBar board={board} />

      {/* 行 2：主体。容器 ≥900px 锁进视口三列（280 : 1fr : 300，全屏 320）；
          窄容器画布排到最前（order -1）、固定 320px 高，其余面板单列堆叠，
          整页滚动——画布必须第一屏可见。 */}
      <div className="flex min-h-0 flex-col gap-3 @min-[900px]:grid @min-[900px]:grid-cols-[var(--zrcin-hud-left)_minmax(0,1fr)_var(--zrcin-hud-right)]">
        {/* pt-2.5 给第一个面板的骑边标题留出上缘（列内滚动时不裁字）。 */}
        <div className="zrcin-scroll flex flex-col gap-3 pt-2.5 @min-[900px]:min-h-0 @min-[900px]:overflow-y-auto">
          <CommanderPanel board={board} />
          <RunningPanel board={board} slots={slots} />
        </div>
        <Hud
          index="03"
          title="账本环流"
          testid="situation-stage-panel"
          className="order-first h-80 @min-[900px]:order-none @min-[900px]:h-auto @min-[900px]:min-h-0 @min-[900px]:flex-1"
          bodyClassName="relative p-0"
        >
          <div className="absolute inset-0">
            <FlowStage events={events} left={left} right={right} facts={board?.facts} />
          </div>
          {idle && (
            <span className="pointer-events-none absolute inset-x-0 bottom-2 text-center font-mono text-meta text-ink-3">
              没有进行中的意图
            </span>
          )}
        </Hud>
        <div className="zrcin-scroll flex flex-col gap-3 pt-2.5 @min-[900px]:min-h-0 @min-[900px]:overflow-y-auto">
          <FrontierPanel board={board} />
          <RecentFactsPanel board={board} />
          <DonePanel board={board} />
        </div>
      </div>

      {/* 行 3：变更流 ｜ 用量，桌面锁 200px、内部滚动；窄屏自然高度。 */}
      <div className="grid auto-rows-auto gap-3 @min-[900px]:h-[200px] @min-[900px]:grid-cols-2">
        <ChangesPanel rows={rows} error={changes.error} />
        <UsagePanel usage={usage.data} error={usage.error} />
      </div>
    </div>
  )
}

export function Situation({ board, onImmersiveChange }: { board?: BoardResponse; onImmersiveChange?: (open: boolean) => void }) {
  const [immersive, setImmersiveState] = useState(false)
  // 全屏状态上报给外壳：外壳据此外侧栏（见 GraphView），让「不渲染」是真的。
  const setImmersive = (open: boolean) => {
    setImmersiveState(open)
    onImmersiveChange?.(open)
  }
  useEffect(() => () => onImmersiveChange?.(false), [onImmersiveChange])

  // F 进入/退出，Esc 退出；输入控件聚焦时不抢键。
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      const target = event.target
      const typing =
        typeof HTMLElement === 'function' &&
        target instanceof HTMLElement &&
        (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.tagName === 'SELECT' || target.isContentEditable)
      if (event.key === 'Escape' && immersive) {
        setImmersive(false)
        return
      }
      if ((event.key === 'f' || event.key === 'F') && !typing && !event.metaKey && !event.ctrlKey && !event.altKey) {
        setImmersive(!immersive)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [immersive])

  const body = <SituationBody board={board} wide={immersive} />

  if (immersive) {
    return (
      <div
        className="@container fixed inset-0 z-50 flex flex-col gap-3 overflow-y-auto bg-background p-3 @min-[900px]:overflow-hidden"
        data-testid="situation-immersive"
      >
        <header className="flex shrink-0 items-center gap-3">
          <h2 className="text-h2 font-semibold tracking-tight text-ink">运行态势</h2>
          <Button
            size="sm"
            variant="outline"
            className="ml-auto"
            data-testid="situation-fullscreen"
            aria-label="退出全屏"
            title="退出全屏（Esc）"
            onClick={() => setImmersive(false)}
          >
            <Minimize2 className="h-4 w-4" aria-hidden="true" />
            <span className="whitespace-nowrap">退出全屏</span>
          </Button>
        </header>
        <div className="flex min-h-full flex-col @min-[900px]:min-h-0 @min-[900px]:flex-1">{body}</div>
      </div>
    )
  }

  return (
    // 窄容器整页滚动：Page 的 body 基类是 overflow-hidden（scroll={false}），
    // 这里用容器查询放开——基础 overflow-y-auto 与基类不同组（overflow vs
    // overflow-y），两者共存；容器 ≥900px 由 @min-[900px]:overflow-hidden 收回
    // 锁视口的三行网格。
    <Page
      title="运行态势"
      scroll={false}
      className="@container overflow-y-auto @min-[900px]:overflow-hidden"
      meta={board ? <>快照 {fmtTime(board.generated_at)}</> : undefined}
      actions={
        <Button
          size="sm"
          variant="outline"
          data-testid="situation-fullscreen"
          aria-label="进入全屏"
          title="进入全屏（F）"
          onClick={() => setImmersive(true)}
        >
          <Maximize2 className="h-4 w-4" aria-hidden="true" />
          <span className="whitespace-nowrap">全屏</span>
        </Button>
      }
    >
      <div className="flex min-h-full flex-col pt-3">{body}</div>
    </Page>
  )
}
