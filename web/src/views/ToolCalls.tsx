import { useMemo, useState } from 'react'
import { RefreshCw, Trophy } from 'lucide-react'
import { Badge, Button, Callout, Chip, EmptyState, Meter, SkeletonList, StatTile } from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { api } from '@/lib/api'
import { fmtInt, fmtTime, prettyArguments } from '@/lib/format'
import { usePoll, type AsyncState } from '@/lib/hooks'
import {
  TOOL_ROWS_VISIBLE,
  TOOL_SORTS,
  averageMs,
  failureRate,
  formatMs,
  formatRate,
  sortToolRows,
  type ToolSort,
} from '@/lib/tool-stats'
import type { ToolsResponse } from '@/lib/types'

/**
 * 工具调用是项目口径：运行日志属于这个项目，记录、排行与失败原因都从这里读。
 * 工具与命令的目录在应用目录（实例级），本页不重复展示。
 */
export function ToolCallsView({ data }: { data: AsyncState<ToolsResponse> }) {
  const [sort, setSort] = useState<ToolSort>('calls')
  const [expanded, setExpanded] = useState(false)
  const rows = data.data?.leaderboard ?? []
  const recent = data.data?.recent_calls ?? []
  const sorted = useMemo(() => sortToolRows(rows, sort), [rows, sort])
  const visible = expanded ? sorted : sorted.slice(0, TOOL_ROWS_VISIBLE)
  const total = rows.reduce((sum, row) => sum + row.calls, 0)
  const max = rows.reduce((value, row) => Math.max(value, row.calls), 1)
  const refreshing = data.refreshing
  const refresh = () => data.reload()

  const metrics = [
    { label: '项目工具调用', value: data.data ? fmtInt(total) : '—', hint: `${fmtInt(data.data?.runs_scanned ?? 0)} 条运行日志`, icon: Trophy },
    { label: '记录到结果', value: data.data ? fmtInt(recent.length) : '—', hint: '最新调用及其返回', icon: Trophy },
  ]

  return (
    <Page
      title="工具调用"
      meta={`本项目 · ${fmtInt(data.data?.runs_scanned ?? 0)} 份运行日志`}
      actions={
        <Button size="sm" variant="outline" disabled={refreshing} aria-label="刷新工具调用" onClick={refresh}>
          <RefreshCw className={refreshing ? 'h-3.5 w-3.5 motion-safe:animate-spin' : 'h-3.5 w-3.5'} />
          {refreshing ? '刷新中…' : '刷新'}
        </Button>
      }
    >
      <div className="space-y-4">
        {data.error && (
          <Callout tone="destructive">
            {data.error}
            <Button size="xs" variant="outline" className="ml-2" onClick={refresh}>
              重试
            </Button>
          </Callout>
        )}

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          {metrics.map(({ label, value, hint, icon: Icon }) => (
            <div key={label} className="zrcin-panel rounded-xl p-4">
              <StatTile
                label={label}
                value={value}
                hint={hint}
                size="lg"
                icon={<Icon className="h-3.5 w-3.5" />}
              />
            </div>
          ))}
        </div>

        <Panel title={`调用记录 · ${recent.length} 条`} extra={<span className="text-caption text-ink-3">按时间倒序 · 带结果预览</span>}>
          {data.loading && !data.data ? (
            <SkeletonList count={3} />
          ) : recent.length === 0 ? (
            <EmptyState icon={Trophy} title="还没有调用结果" description="运行日志里出现带结果的工具调用后会显示在这里。" />
          ) : (
            <div className="divide-y divide-hairline">
              {recent.map((call) => {
                // The summary answers "what happened"; the expansion answers
                // "exactly what was sent and what came back" — arguments and
                // the full result, the detail the ranking cannot show.
                const args = prettyArguments(call.arguments)
                return (
                  <details key={`${call.run_id}:${call.call_id ?? call.at}:${call.tool}`} data-testid="tool-call-record" className="group py-2.5 first:pt-0 last:pb-0">
                    <summary className="cursor-pointer select-none">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="zrcin-break font-mono text-caption font-medium text-ink">{call.tool}</span>
                        <Badge size="sm" variant={call.ok === false ? 'destructive' : call.ok === true ? 'success' : 'muted'}>
                          {call.ok === false ? '失败' : call.ok === true ? '成功' : '未知'}
                        </Badge>
                        {call.duration_ms !== undefined && (
                          <span className="zrcin-nums font-mono text-meta text-ink-3">{formatMs(call.duration_ms)}</span>
                        )}
                        <span className="zrcin-nums ml-auto font-mono text-meta text-ink-3">{fmtTime(call.at)}</span>
                      </div>
                      <p className="zrcin-break mt-1 font-mono text-meta leading-4 text-ink-3">
                        运行 {call.run_id}{args ? ` · ${args}` : ''}
                      </p>
                    </summary>
                    <div className="mt-1.5 space-y-1.5 border-l border-hairline pl-3">
                      {call.arguments && (
                        <div>
                          <p className="text-meta leading-4 text-ink-3">参数</p>
                          <pre className="zrcin-scroll zrcin-break mt-1 max-h-40 whitespace-pre-wrap rounded-md bg-surface-2/70 p-2 font-mono text-meta text-ink-2">{call.arguments}</pre>
                        </div>
                      )}
                      {call.result ? (
                        <div>
                          <p className="text-meta leading-4 text-ink-3">结果</p>
                          <pre className="zrcin-scroll zrcin-break mt-1 max-h-64 whitespace-pre-wrap rounded-md bg-surface-2/70 p-2 font-mono text-meta text-ink-2">{call.result}</pre>
                        </div>
                      ) : (
                        <p className="text-meta text-ink-3">这条调用没有记录结果文本</p>
                      )}
                      {call.call_id && (
                        <p className="zrcin-nums font-mono text-meta text-ink-3">call {call.call_id}</p>
                      )}
                    </div>
                  </details>
                )
              })}
            </div>
          )}
        </Panel>

        <Panel title={`项目调用排行 · ${rows.length} 种`}>
          {data.loading ? (
            <SkeletonList count={4} />
          ) : rows.length === 0 ? (
            <EmptyState
              icon={Trophy}
              title={(data.data?.runs_scanned ?? 0) === 0 ? '还没有运行日志' : '这些日志里没有工具调用'}
              description={(data.data?.runs_scanned ?? 0) === 0 ? undefined : `已扫描 ${fmtInt(data.data?.runs_scanned ?? 0)} 份运行日志`}
            />
          ) : (
            <div>
              {/* The API's own order is calls; the operator may ask a different
                  question of the same rows. Rate and duration come from the
                  totals the server already sends. */}
              <div className="mb-3 flex flex-wrap items-center gap-1.5" role="group" aria-label="排行排序">
                <span className="text-meta text-ink-3">排序</span>
                {TOOL_SORTS.map(option => (
                  <Chip key={option.id} active={sort === option.id} onClick={() => setSort(option.id)}>
                    {option.label}
                  </Chip>
                ))}
              </div>
              <div className="space-y-3">
                {visible.map((row, index) => {
                  const rate = failureRate(row)
                  const average = averageMs(row)
                  return (
                    <div key={`${row.local ? 'local' : 'native'}:${row.tool}`} className="flex items-start gap-3">
                      <span className="zrcin-nums mt-0.5 w-5 shrink-0 text-right font-mono text-meta text-ink-3">
                        {String(index + 1).padStart(2, '0')}
                      </span>
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
                          <span className="zrcin-break font-mono text-caption text-ink">
                            {row.tool}
                            {row.local && <Badge size="sm" variant="muted" className="ml-2">本机</Badge>}
                          </span>
                          <span className="zrcin-nums shrink-0 font-mono text-meta text-ink-3">
                            {fmtInt(row.calls)} 次 · {fmtInt(row.runs)} 份日志
                          </span>
                        </div>
                        <Meter
                          className="my-1.5"
                          value={Math.max(2, (row.calls / max) * 100)}
                          aria-label={`${row.tool} 调用占比`}
                        />
                        <p className="zrcin-nums flex flex-wrap items-center gap-x-3 gap-y-0.5 text-meta leading-4 text-ink-3">
                          <span title="失败数 / 有结果的调用数">
                            失败 {formatRate(rate)}
                            {rate !== null && <span className="opacity-70">（{fmtInt(row.failures ?? 0)}/{fmtInt(row.completed ?? 0)}）</span>}
                          </span>
                          <span title="已完成调用的平均耗时；没有耗时记录时显示 —">均耗时 {formatMs(average)}</span>
                          <span>最近 {fmtTime(row.last_at)}</span>
                        </p>
                        {row.error_kinds?.length ? (
                          // Top three labels only: enough to see "it keeps dying
                          // on --tlsv1.2", not a log viewer. Native details keeps
                          // it keyboard- and screen-reader-usable with no state.
                          <details className="mt-1 text-meta leading-4 text-ink-3">
                            <summary className="cursor-pointer select-none">
                              失败原因 · {row.error_kinds.length} 类
                            </summary>
                            <ul className="mt-1 space-y-0.5 pl-3">
                              {row.error_kinds.map(kind => (
                                <li key={kind.label} className="zrcin-break flex items-baseline gap-2">
                                  <span className="zrcin-nums shrink-0 font-mono text-ink-2">×{kind.count}</span>
                                  <span className="min-w-0 font-mono">{kind.label}</span>
                                </li>
                              ))}
                            </ul>
                          </details>
                        ) : null}
                      </div>
                    </div>
                  )
                })}
              </div>
              {sorted.length > TOOL_ROWS_VISIBLE && (
                // The list is capped so a long arsenal does not push the page
                // down; the total stays in the title and on this button.
                <div className="mt-3 border-t border-hairline pt-2.5">
                  <Button size="xs" variant="ghost" onClick={() => setExpanded(value => !value)}>
                    {expanded ? `收起（只显示前 ${TOOL_ROWS_VISIBLE}）` : `展开全部 ${sorted.length} 种`}
                  </Button>
                </div>
              )}
            </div>
          )}
        </Panel>
      </div>
    </Page>
  )
}

export function ToolCalls() {
  const data = usePoll(api.tools, 10000)
  return <ToolCallsView data={data} />
}
