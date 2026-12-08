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

import { RefreshCw } from 'lucide-react'
import { Button } from '@cyber/ui'
import { cn } from '@cyber/theme'
import { Panel } from '@/components/Page'
import { fmtInt } from '@/lib/format'
import {
  TREND_WINDOWS,
  factComposition,
  runTrend,
  trendSummary,
  type TrendWindow,
} from '@/lib/overview-insights'
import type { BoardResponse, Run } from '@/lib/types'

/** 内容工具条：本页控件统一 40px。高度来自 `--zrcin-control` 的页面级覆盖
 *  （`.zrcin-dashboard-toolbar`），不在这里写死像素。 */
export function DashboardToolbar({
  windowDays,
  onWindowChange,
  onRefresh,
  refreshing,
}: {
  windowDays: TrendWindow
  onWindowChange: (days: TrendWindow) => void
  onRefresh: () => void
  refreshing: boolean
}) {
  return (
    <div className="zrcin-dashboard-toolbar flex flex-wrap items-center gap-2 rounded-xl border border-hairline bg-card p-2">
      <span className="px-1 text-caption text-ink-3">运行时间窗</span>
      <div role="group" aria-label="运行时间窗" className="flex items-center gap-1">
        {TREND_WINDOWS.map((days) => (
          <Button
            key={days}
            variant="ghost"
            active={days === windowDays}
            aria-pressed={days === windowDays}
            onClick={() => onWindowChange(days)}
          >
            近 {days} 天
          </Button>
        ))}
      </div>
      <div className="ml-auto flex items-center gap-2">
        <span className="text-meta text-ink-3">趋势与构成只读账本</span>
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
export function RunTrendChart({ runs, windowDays }: { runs: readonly Run[]; windowDays: TrendWindow }) {
  const buckets = runTrend(runs, windowDays)
  const total = buckets.reduce((sum, bucket) => sum + bucket.total, 0)
  const peak = Math.max(1, ...buckets.map((bucket) => bucket.total))
  const middle = buckets[Math.floor(buckets.length / 2)]
  return (
    <Panel
      title="运行趋势"
      extra={
        <span className="text-meta text-ink-3">
          近 {windowDays} 天 · 共 <span className="font-mono zrcin-nums text-ink-2">{fmtInt(total)}</span> 次
        </span>
      }
      bodyClassName="min-h-52"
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
          <div role="img" aria-label={trendSummary(buckets, windowDays)}>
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
 * 事实构成：账本事实按类型计数。最大一类用唯一强调色，其余灰阶；
 * 超过五行时余量合成「其余 N 类」，不把第 6 行以下悄悄丢掉。
 */
export function FactCompositionChart({ board }: { board: BoardResponse }) {
  const { slices, total } = factComposition(board)
  const rows = slices.slice(0, 5)
  const rest = slices.slice(5)
  const restCount = rest.reduce((sum, slice) => sum + slice.count, 0)
  const peak = Math.max(1, ...slices.map((slice) => slice.count))
  return (
    <Panel
      title="事实构成"
      extra={<span className="text-meta text-ink-3">账本累计</span>}
      bodyClassName="min-h-52"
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
