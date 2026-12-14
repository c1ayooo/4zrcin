// 态势页顶部的三个读数件：40px 工具条、运行趋势、事实构成。
//
// 四条统一规则落在这里：
// 1. 间距只用固定刻度（4/8/12/16/24px，即 Tailwind 的 1/2/3/4/6），卡片 p-4、
//    行间 gap-2、块间 gap-4，不再用 clamp 随视口漂移；
// 2. 文字无衬线，数字等宽（font-mono + .zrcin-nums）；
// 3. 灰阶分层（surface/ink 阶梯）只留一个强调色：趋势的今天、构成的最大一类
//    用 primary，其余一律灰阶，不给失败另上红色；
// 4. 所有元素共用同一组对齐边：工具条、指标、两张图与外层内容列同一条
//    内容边（外壳 p-3 + gap-3）与 gap-4，图内标签列宽固定。

import { useState, type ReactNode } from 'react'
import { Maximize2, Minimize2, RefreshCw } from 'lucide-react'
import { Button } from '@cyber/ui'
import { cn } from '@cyber/theme'
import { Panel } from '@/components/Page'
import { fmtInt } from '@/lib/format'
import { factComposition, fmtTokenTotal, runTrend, tokenSummaryText, tokenTrend, trendSummary } from '@/lib/overview-insights'
import type { BoardResponse, Run } from '@/lib/types'

/** 内容工具条：本页控件统一 40px。高度来自 `--zrcin-control` 的页面级覆盖
 *  （`.zrcin-dashboard-toolbar`），不在这里写死像素。 */
export function DashboardToolbar({ onRefresh, refreshing }: { onRefresh: () => void; refreshing: boolean }) {
  return (
    <div className="zrcin-dashboard-toolbar flex flex-wrap items-center gap-2 rounded-xl border border-hairline bg-card p-2">
      <div className="ml-auto flex items-center gap-2">
        <Button variant="outline" onClick={onRefresh} loading={refreshing}>
          <RefreshCw className="size-4" aria-hidden="true" />
          刷新
        </Button>
      </div>
    </div>
  )
}

/**
 * 运行趋势：一天一根柱，按 started_at 的本地日历日分桶。
 * 柱高按窗口内最大值归一，今天（最右一根）用唯一强调色；其余灰阶。
 */
export function RunTrendChart({ runs, windowDays, focusAction }: { runs: readonly Run[]; windowDays: number; focusAction?: ReactNode }) {
  const buckets = runTrend(runs, windowDays)
  const total = buckets.reduce((sum, bucket) => sum + bucket.total, 0)
  const peak = Math.max(1, ...buckets.map((bucket) => bucket.total))
  const middle = buckets[Math.floor(buckets.length / 2)]
  return (
    <Panel
      className="zrcin-card-touch min-h-0 flex-1"
      title="运行趋势"
      extra={
        <span className="flex items-center gap-2">
          <span className="text-meta text-ink-3">
            近 {windowDays} 天 · 共 <span className="font-mono zrcin-nums text-ink-2">{fmtInt(total)}</span> 次
          </span>
          {focusAction}
        </span>
      }
      bodyClassName="min-h-0"
    >
      {total === 0 ? (
        <div className="flex h-full min-h-44 items-center justify-center">
          <p className="text-caption text-ink-3">近 {windowDays} 天没有运行记录。</p>
        </div>
      ) : (
        <div className="flex h-full flex-col gap-3">
          <div className="flex items-baseline gap-2">
            <span className="font-mono zrcin-nums text-stat font-semibold leading-none text-ink">{fmtInt(total)}</span>
            <span className="text-caption text-ink-3">次运行</span>
            <span className="ml-auto text-meta text-ink-3">按开始日分桶</span>
          </div>
          <div role="img" aria-label={trendSummary(buckets, windowDays)} className="mt-auto">
            {/* 30/90 天时柱距收到 1px：8px 的间距会把窄屏的柱子挤成头发丝。 */}
            <div className={cn('flex h-28 items-end border-b border-hairline', buckets.length > 7 ? 'gap-px' : 'gap-2')}>
              {buckets.map((bucket, index) => (
                <div
                  key={bucket.day}
                  className="flex h-full min-w-0 flex-1 items-end"
                  title={`${bucket.day}：${bucket.total} 次（完成 ${bucket.done} / 失败 ${bucket.failed} / 运行中 ${bucket.running}）`}
                >
                  <div
                    className={cn(
                      'w-full rounded-t-sm',
                      index === buckets.length - 1 ? 'bg-primary' : 'bg-ink-3/45',
                    )}
                    style={{ height: bucket.total ? `${Math.max(3, Math.round((bucket.total / peak) * 100))}%` : 0 }}
                  />
                </div>
              ))}
            </div>
            {buckets.length <= 7 ? (
              <div className={cn('mt-1 flex', buckets.length > 31 ? 'gap-px' : 'gap-2')}>
                {buckets.map((bucket) => (
                  <span key={bucket.day} className="min-w-0 flex-1 whitespace-nowrap text-center font-mono zrcin-nums text-meta text-ink-3">
                    {bucket.label}
                  </span>
                ))}
              </div>
            ) : (
              // 30/90 天时每根柱只有几像素宽，逐柱写字会互相压住；轴只标
              // 首、中、尾三个日期，位置仍贴着同一块绘图区。
              <div className="mt-1 flex justify-between font-mono zrcin-nums text-meta text-ink-3">
                <span>{buckets[0].label}</span>
                <span>{middle.label}</span>
                <span>{buckets[buckets.length - 1].label}</span>
              </div>
            )}
          </div>
        </div>
      )}
    </Panel>
  )
}

/**
 * 消耗：近 30 天模型上报的 token 用量。缓存输入（命中）用唯一强调色，未命中
 * 输入与输出用两级灰，三段相加就是当天柱高。命中率单独一只环——这张卡最想
 * 回答的就是「缓存省了多少」。未上报用量的 run 只计数，不补零。
 */
export function TokenUsageChart({
  runs,
  windowDays,
  focusAction,
}: {
  runs: readonly Run[]
  windowDays: number
  focusAction?: ReactNode
}) {
  const { buckets, summary } = tokenTrend(runs, windowDays)
  const peak = Math.max(1, ...buckets.map((bucket) => bucket.total))
  const middle = buckets[Math.floor(buckets.length / 2)]
  return (
    <Panel
      className="zrcin-card-touch min-h-0 flex-1"
      title="消耗"
      extra={
        <span className="flex items-center gap-2">
          <span className="text-meta text-ink-3">近 {windowDays} 天</span>
          {focusAction}
        </span>
      }
      bodyClassName="min-h-0"
    >
      {summary.total === 0 ? (
        <div className="flex h-full min-h-44 items-center justify-center">
          <p className="text-caption text-ink-3">近 {windowDays} 天没有模型上报的用量。</p>
        </div>
      ) : (
        <div className="flex h-full flex-col gap-3">
          <div className="flex items-center gap-3">
            <div className="min-w-0 flex-1">
              <div className="flex items-baseline gap-2">
                <span
                  className="font-mono zrcin-nums text-stat font-semibold leading-none text-ink"
                  title={`${fmtInt(summary.total)} tokens`}
                >
                  {fmtTokenTotal(summary.total)}
                </span>
                <span className="text-caption text-ink-3">tokens</span>
              </div>
              <p
                className="mt-1 truncate text-meta text-ink-3"
                title={`${fmtInt(summary.requests)} 次请求 · ${fmtInt(summary.runs)} 个 run 上报了用量`}
              >
                {fmtInt(summary.requests)} 次请求 · {fmtInt(summary.runs)} 个 run
              </p>
            </div>
            <CacheHitGauge rate={summary.hitRate} className="ml-auto" />
          </div>

          <div role="img" aria-label={tokenSummaryText(summary, windowDays)}>
            <div className="flex h-24 items-end border-b border-hairline">
              {buckets.map((bucket) => (
                <div
                  key={bucket.day}
                  className="flex h-full min-w-0 flex-1 items-end px-px"
                  title={`${bucket.label}：${fmtInt(bucket.total)} tokens（缓存 ${fmtInt(bucket.cached)} / 其他输入 ${fmtInt(bucket.input)} / 输出 ${fmtInt(bucket.output)}）`}
                >
                  {bucket.total > 0 && (
                    <div
                      className="flex w-full flex-col overflow-hidden rounded-t-sm"
                      style={{ height: `${Math.max(2, Math.round((bucket.total / peak) * 100))}%` }}
                    >
                      <span className="min-h-0 basis-0 bg-ink-3/20" style={{ flexGrow: bucket.output }} />
                      <span className="min-h-0 basis-0 bg-ink-3/45" style={{ flexGrow: bucket.input }} />
                      <span className="min-h-0 basis-0 bg-primary" style={{ flexGrow: bucket.cached }} />
                    </div>
                  )}
                </div>
              ))}
            </div>
            {buckets.length <= 7 ? (
              <div className="mt-1 flex gap-2">
                {buckets.map((bucket) => (
                  <span
                    key={bucket.day}
                    className="min-w-0 flex-1 whitespace-nowrap text-center font-mono zrcin-nums text-meta text-ink-3"
                  >
                    {bucket.label}
                  </span>
                ))}
              </div>
            ) : (
              <div className="mt-1 flex justify-between font-mono zrcin-nums text-meta text-ink-3">
                <span>{buckets[0].label}</span>
                <span>{middle.label}</span>
                <span>{buckets[buckets.length - 1].label}</span>
              </div>
            )}
          </div>

          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-meta text-ink-3">
            <TokenLegend className="bg-primary" label="缓存输入" value={summary.cached} />
            <TokenLegend className="bg-ink-3/45" label="其他输入" value={summary.input} />
            <TokenLegend className="bg-ink-3/20" label="输出" value={summary.output} />
            {summary.unknownRuns > 0 && (
              <span className="ml-auto whitespace-nowrap" title="这些 run 的模型没有上报用量，未计入任何数字">
                {fmtInt(summary.unknownRuns)} 个 run 未上报
              </span>
            )}
          </div>
        </div>
      )}
    </Panel>
  )
}

function TokenLegend({ className, label, value }: { className: string; label: string; value: number }) {
  return (
    <span className="flex items-center gap-1.5 whitespace-nowrap" title={`${label} ${fmtInt(value)}`}>
      <span className={`size-1.5 shrink-0 rounded-full ${className}`} aria-hidden="true" />
      <span>{label}</span>
      <span className="font-mono zrcin-nums text-ink-2">{fmtTokenTotal(value)}</span>
    </span>
  )
}

/** 缓存命中率：一只 44px 的环，中心写百分比；没有输入时写「—」。 */
function CacheHitGauge({ rate, className }: { rate?: number; className?: string }) {
  const pct = rate === undefined ? undefined : Math.round(rate * 100)
  const radius = 15
  const circumference = 2 * Math.PI * radius
  return (
    <span className={cn('flex shrink-0 items-center gap-2', className)}>
      <span className="relative size-11">
        <svg viewBox="0 0 40 40" className="size-11 -rotate-90" aria-hidden="true">
          <circle cx="20" cy="20" r={radius} fill="none" strokeWidth="4" className="stroke-surface-3" />
          {pct !== undefined && pct > 0 && (
            <circle
              cx="20"
              cy="20"
              r={radius}
              fill="none"
              strokeWidth="4"
              strokeLinecap="round"
              className="stroke-primary"
              strokeDasharray={circumference}
              strokeDashoffset={circumference * (1 - pct / 100)}
            />
          )}
        </svg>
        <span className="absolute inset-0 flex items-center justify-center font-mono zrcin-nums text-meta font-semibold text-ink">
          {pct === undefined ? '—' : `${pct}%`}
        </span>
      </span>
      <span className="text-meta leading-tight text-ink-3">
        缓存
        <br />
        命中
      </span>
    </span>
  )
}

/**
 * 事实构成：账本事实按类型计数。最大一类用唯一强调色，其余灰阶；
 * 超过五行时余量合成「其余 N 类」，不把第 6 行以下悄悄丢掉。
 */
export function FactCompositionChart({ board, focusAction }: { board: BoardResponse; focusAction?: ReactNode }) {
  const { slices, total } = factComposition(board)
  const rows = slices.slice(0, 5)
  const rest = slices.slice(5)
  const restCount = rest.reduce((sum, slice) => sum + slice.count, 0)
  const peak = Math.max(1, ...slices.map((slice) => slice.count))
  return (
    <Panel
      className="zrcin-card-touch min-h-0 flex-1"
      title="事实构成"
      extra={<span className="flex items-center gap-2"><span className="text-meta text-ink-3">账本累计</span>{focusAction}</span>}
      bodyClassName="min-h-0"
    >
      {total === 0 ? (
        <div className="flex h-full min-h-44 items-center justify-center">
          <p className="text-caption text-ink-3">账本里还没有事实。</p>
        </div>
      ) : (
        <div className="flex h-full flex-col gap-3">
          <div className="flex items-baseline gap-2">
            <span className="font-mono zrcin-nums text-stat font-semibold leading-none text-ink">{fmtInt(total)}</span>
            <span className="text-caption text-ink-3">条事实 · {slices.length} 类</span>
          </div>
          <dl className="flex flex-col gap-2">
            {rows.map((slice, index) => (
              <CompositionRow
                key={slice.kind}
                label={slice.label}
                count={slice.count}
                width={Math.max(2, Math.round((slice.count / peak) * 100))}
                accent={index === 0}
              />
            ))}
            {restCount > 0 && (
              <CompositionRow
                label={`其余 ${rest.length} 类`}
                count={restCount}
                width={Math.max(2, Math.round((restCount / peak) * 100))}
              />
            )}
          </dl>
        </div>
      )}
    </Panel>
  )
}

/**
 * 三张参考图共用一行。点某张的放大按钮让它原位铺满整行，另外两张收成底部
 * 缩略项；点缩略项即切换，不写 URL、不触发导航。焦点是本地组件状态：刷新后
 * 回到默认的并排，阅读位置仍由 Page 记忆。
 */
type InsightKey = 'trend' | 'tokens' | 'composition'

const INSIGHT_LABELS: Record<InsightKey, string> = {
  trend: '运行趋势',
  tokens: '消耗',
  composition: '事实构成',
}

export function InsightFocusBoard({ runs, windowDays, board }: {
  runs: readonly Run[]
  windowDays: number
  board: BoardResponse
}) {
  const [focus, setFocus] = useState<InsightKey | null>(null)
  const focusButton = (key: InsightKey) => {
    const label = INSIGHT_LABELS[key]
    return (
      <Button
        size="icon-xs"
        variant="ghost"
        aria-label={focus === key ? `还原${label}` : `放大${label}`}
        title={focus === key ? `还原${label}` : `放大${label}（原位，不跳转）`}
        onClick={() => setFocus(focus === key ? null : key)}
      >
        {focus === key ? <Minimize2 className="size-3.5" aria-hidden="true" /> : <Maximize2 className="size-3.5" aria-hidden="true" />}
      </Button>
    )
  }
  const cards: { key: InsightKey; node: ReactNode }[] = [
    { key: 'trend', node: <RunTrendChart runs={runs} windowDays={windowDays} focusAction={focusButton('trend')} /> },
    { key: 'tokens', node: <TokenUsageChart runs={runs} windowDays={windowDays} focusAction={focusButton('tokens')} /> },
    { key: 'composition', node: <FactCompositionChart board={board} focusAction={focusButton('composition')} /> },
  ]
  const shown = focus ? cards.filter((card) => card.key === focus) : cards
  const hidden = cards.filter((card) => card.key !== focus)
  return (
    <div className="flex shrink-0 flex-col gap-4">
      {/* 同排三张图等高：拉伸轨道 + 卡片填满，底边对齐；放大时仍是单列。
          趋势最宽（一天一根柱），token 与构成各占一列。 */}
      <div className={cn('grid gap-4', focus ? 'grid-cols-1' : 'xl:grid-cols-[minmax(0,1.7fr)_minmax(0,1.15fr)_minmax(0,1fr)]')}>
        {shown.map((card) => (
          <div key={card.key} className={cn('relative flex min-w-0 flex-col', focus === card.key && 'zrcin-focus-expand')}>
            {card.node}
          </div>
        ))}
      </div>
      {focus && (
        <div className="flex flex-wrap gap-2">
          {hidden.map((card) => (
            <button
              key={card.key}
              type="button"
              className="zrcin-card-touch flex min-w-0 flex-1 items-center gap-2 rounded-xl border border-hairline bg-card px-4 py-2 text-left text-caption text-ink-2 transition-colors hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
              onClick={() => setFocus(card.key)}
              aria-label={`切换到${INSIGHT_LABELS[card.key]}`}
            >
              <Maximize2 className="size-3.5 shrink-0" aria-hidden="true" />
              <span className="min-w-0 truncate">缩略项 · 切换到{INSIGHT_LABELS[card.key]}</span>
            </button>
          ))}
        </div>
      )}
    </div>
  )
}

function CompositionRow({
  label,
  count,
  width,
  accent = false,
}: {
  label: string
  count: number
  width: number
  accent?: boolean
}) {
  return (
    <div className="grid grid-cols-[4.5rem_minmax(0,1fr)_2.5rem] items-center gap-2">
      <dt className="truncate text-caption text-ink-2" title={label}>{label}</dt>
      <dd className="min-w-0">
        <div className="h-1.5 w-full overflow-hidden rounded-full bg-surface-2">
          <div
            className={cn('h-full rounded-full', accent ? 'bg-primary' : 'bg-ink-3/45')}
            style={{ width: `${width}%` }}
          />
        </div>
      </dd>
      <dd className="text-right font-mono zrcin-nums text-meta text-ink-2">{fmtInt(count)}</dd>
    </div>
  )
}
