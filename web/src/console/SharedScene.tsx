import { useMemo, useState } from 'react'
import { ArrowUpRight } from 'lucide-react'
import type { BoardResponse, FrontierItem, RoundCell, Run } from '@/lib/types'
import { fmtTime, frontierMarkers, type FrontierMarker } from '@/lib/format'
import { fmtTokens } from '@/lib/overview-insights'
import { factHref } from '@/lib/report-trace'
import { flipHead, premiseMark, roundAt } from '@/lib/kalman'

// ---------------------------------------------------------------------------
// 共享现场 — 账本视角，默认打开的会话页视图（docs/04 §2）。
//
// 三块面板照静态打样（web/prototype/console-swarm.html）：
//   ① 意图流 · 待领活：board.frontier 按热度排序（服务端已排，这里再显式排一次）；
//      热度只解释与排序，不是派发准入，也不自动生成 run。行下的前提可靠性标注
//      是并排的新信息，不进热度、不改排序（卡尔曼支线，kalman/premise.go）。
//   ② 活跃流 · 在跑：board.running_intents 一行一条 run，读 RunPulse 的最近动作、
//      上下文占用与静默时长；派发来源取 Run.dispatched_by。
//   ③ 热事实 · 供料：board.hot_facts 未消费优先；只是提示，不自动生成意图。
//   ④ 翻转 · 覆盖格 与 ⑤ 决策轮序列：只读的抽看清单（指挥官/操作员材料），
//      数据为空时整块不渲染（协调面板的在先做法）。
//
// 点击任一行下钻：意图→只读意图视图，run→执行会话过程视图（原有 ProcessView/SSE）。
// 翻转清单里的事实走界面现成的打开方式（?view=graph&fact=，同报告页）。
// 本组件不连任何事件流，也不写账本；派发是操作员的显式决定，走 api.runIntent。
// ---------------------------------------------------------------------------

export interface SharedSceneProps {
  board?: BoardResponse
  runs: Run[]
  /** 当前已下钻到的意图，用来给活跃流做「只看这条」。 */
  focusIntentID?: string
  onOpenIntent: (intentID: string) => void
  onOpenRun: (runID: string) => void
  onDispatch: (intentID: string) => void
  /** 正在派发的意图 id（按钮 disabled，避免重复点击）。 */
  dispatchingID?: string
  /** 上一次派发的回执：已派发到哪个 run，或失败原因。 */
  dispatchNote?: string
  /** 应用内打开一条事实（?view=graph&fact=）；不传时链接退回真实地址。 */
  onOpenFact?: (factID: string) => void
}

const markerClass = (tone: FrontierMarker['tone']): string => {
  switch (tone) {
    case 'warning':
      return 'border-warning/30 bg-warning/10 text-warning'
    case 'info':
      return 'border-info/30 bg-info/10 text-info'
    case 'secondary':
      return 'border-border bg-surface-2 text-ink-2'
    default:
      return 'border-hairline bg-surface-2 text-ink-3'
  }
}

function SectionHead({ title }: { title: string }) {
  return (
    <div className="px-3 pb-2 pt-3">
      <span className="text-ui font-semibold text-ink-1">{title}</span>
    </div>
  )
}

/** One fact id, openable the way the interface already opens facts
 *  (`?view=graph&fact=`, the report page's precedent). A middle click or a
 *  copied URL still works when no handler is wired. */
function FactLink({ id, onOpenFact }: { id: string; onOpenFact?: (id: string) => void }) {
  return (
    <a
      href={factHref(id)}
      onClick={(event) => {
        if (!onOpenFact) return
        event.preventDefault()
        onOpenFact(id)
      }}
      title={`打开事实 ${id} 的断言版本、复核与原始证据`}
      className="inline-flex min-w-0 items-center gap-0.5 rounded font-mono text-meta text-ink-3 underline-offset-2 transition-colors hover:text-primary hover:underline"
    >
      <span className="zrcin-break">{id}</span>
      <ArrowUpRight className="h-3 w-3 flex-none" aria-hidden="true" />
    </a>
  )
}

/** One counter cell of the round series: zero dims to ink-3, a real count
 *  stays ink-1. */
const counted = (v: number): { text: string; cls: string } => ({
  text: String(v),
  cls: v === 0 ? 'text-ink-3' : 'text-ink-1',
})

/** One row of the decision-round series (三计数 / 新增 / 未测 三段共用同一形状):
 *  the label cell plus one number cell per counted round. The td is written
 *  once here; `cell` carries what differs — the value, its tint and the hover
 *  text. */
function SeriesRow({
  label,
  rounds,
  cell,
  border = false,
  mutedLabel = false,
}: {
  label: string
  rounds: RoundCell[]
  cell: (c: RoundCell) => { text: string; cls: string; title?: string }
  /** 三计数与未测行与上一段之间有分隔线；新增段的分量行没有。 */
  border?: boolean
  /** 未测行的标签用更弱的一级文字。 */
  mutedLabel?: boolean
}) {
  return (
    <tr className={border ? 'border-t border-hairline' : undefined}>
      <th scope="row" className={`py-0.5 pr-2 text-meta font-normal ${mutedLabel ? 'text-ink-3' : 'text-ink-2'}`}>
        {label}
      </th>
      {rounds.map((c) => {
        const v = cell(c)
        return (
          <td key={c.at} title={v.title} className={`zrcin-nums px-1.5 py-0.5 text-right font-mono text-caption ${v.cls}`}>
            {v.text}
          </td>
        )
      })}
    </tr>
  )
}

export function SharedScene({
  board,
  runs,
  focusIntentID,
  onOpenIntent,
  onOpenRun,
  onDispatch,
  dispatchingID,
  dispatchNote,
  onOpenFact,
}: SharedSceneProps) {
  // 服务端已按热度降序给出 frontier；这里的排序让「热度只排序」在前端也成立，
  // 缺热度的旧账本按 0 处理，保持服务端原有次序。
  const frontier = useMemo(
    () =>
      [...(board?.frontier ?? board?.operator_frontier ?? [])].sort(
        (a, b) => (b.heat?.score ?? 0) - (a.heat?.score ?? 0),
      ),
    [board],
  )
  const running = board?.running_intents ?? []
  const hotFacts = board?.hot_facts ?? []
  const flips = board?.premise_flips ?? []
  const series = board?.progress_series ?? []
  const runByID = useMemo(() => new Map(runs.map((r) => [r.id, r])), [runs])

  const [onlyIntent, setOnlyIntent] = useState('')
  const visibleRunning = onlyIntent ? running.filter((item) => item.id === onlyIntent) : running

  return (
    <div className="min-h-0 flex-1 overflow-y-auto px-3 pb-5">
      {dispatchNote && (
        <p className="mt-2 rounded-md border border-hairline bg-surface-2 px-3 py-1.5 text-caption text-ink-2" role="status">
          {dispatchNote}
        </p>
      )}

      <section aria-label="意图流 · 待领活">
        <SectionHead title="① 意图流 · 待领活" />
        {frontier.length === 0 ? (
          <p className="px-3 pb-2 text-caption text-ink-3">没有待领活的意图</p>
        ) : (
          <div className="flex flex-col gap-1.5 px-2">
            {frontier.map((item: FrontierItem) => {
              const markers = frontierMarkers(item)
              const heat = item.heat?.score ?? 0
              // 前提可靠性标注（读时投影，键缺席就不渲染）：与热度标记并排的
              // 新信息，不并进热度、不改排序。
              const premise = (item.premise_reliability ?? []).map(premiseMark)
              return (
                <div key={item.id} className="rounded-lg border border-hairline bg-surface-1 px-3 py-2">
                  <div className="flex items-center gap-2">
                    <button
                      type="button"
                      onClick={() => onOpenIntent(item.id)}
                      title={item.title}
                      className="min-w-0 flex-1 truncate text-left text-ui font-semibold text-ink-1 hover:text-primary"
                    >
                      <span className="font-mono text-meta text-ink-3">{item.id}</span> {item.title}
                    </button>
                    <span className="zrcin-nums flex-none font-mono text-meta text-warning">{heat.toFixed(2)}</span>
                    <span className="h-1 w-12 flex-none overflow-hidden rounded-full bg-surface-3" aria-hidden="true">
                      <span className="block h-full bg-warning" style={{ width: `${Math.min(100, Math.max(0, heat * 100))}%` }} />
                    </span>
                    <button
                      type="button"
                      disabled={Boolean(dispatchingID)}
                      onClick={() => onDispatch(item.id)}
                      aria-label={`派发意图 ${item.id}`}
                      className="flex-none rounded-md border border-border bg-surface-2 px-2.5 py-0.5 text-meta font-semibold text-ink-2 transition-colors hover:bg-surface-3 hover:text-ink-1 disabled:opacity-40"
                    >
                      派发
                    </button>
                  </div>
                  {markers.length > 0 && (
                    <div className="mt-1.5 flex flex-wrap gap-1">
                      {markers.map((m) => (
                        <span
                          key={m.key}
                          title={m.detail}
                          className={`rounded border px-1.5 py-px text-meta ${markerClass(m.tone)}`}
                        >
                          {m.label}
                        </span>
                      ))}
                    </div>
                  )}
                  {premise.length > 0 && (
                    <div className="mt-1.5 flex flex-wrap items-center gap-1">
                      <span className="flex-none text-meta text-ink-3">前提</span>
                      {premise.map((m) => (
                        <span
                          key={m.fact}
                          title={m.detail}
                          className={`rounded border px-1.5 py-px text-meta ${
                            m.warning ? 'border-warning/30 bg-warning/10 text-warning' : 'border-hairline bg-surface-2 text-ink-3'
                          }`}
                        >
                          <span className="font-mono">{m.fact}</span> {m.text}
                        </span>
                      ))}
                    </div>
                  )}
                </div>
              )
            })}
          </div>
        )}
      </section>

      <section aria-label="活跃流 · 在跑" className="border-t border-hairline">
        <SectionHead title="② 活跃流 · 在跑" />
        {running.length > 1 && (
          <div className="flex flex-wrap gap-1 px-3 pb-2">
            <button
              type="button"
              aria-pressed={!onlyIntent}
              onClick={() => setOnlyIntent('')}
              className={`rounded-md px-2 py-0.5 text-meta transition-colors ${!onlyIntent ? 'bg-surface-3 text-ink-1' : 'text-ink-3 hover:bg-surface-2'}`}
            >
              全部
            </button>
            {running.slice(0, 8).map((item) => (
              <button
                key={item.id}
                type="button"
                aria-pressed={onlyIntent === item.id}
                onClick={() => setOnlyIntent(item.id)}
                className={`rounded-md px-2 py-0.5 font-mono text-meta transition-colors ${onlyIntent === item.id ? 'bg-surface-3 text-ink-1' : 'text-ink-3 hover:bg-surface-2'}`}
              >
                {item.id}
              </button>
            ))}
          </div>
        )}
        {visibleRunning.length === 0 ? (
          <p className="px-3 pb-2 text-caption text-ink-3">没有正在跑的 run</p>
        ) : (
          <div className="flex flex-col gap-1 px-2">
            {visibleRunning.map((item) => {
              const pulse = item.pulse
              const run = pulse ? runByID.get(pulse.run) : undefined
              const ctxPct =
                pulse?.context_window && pulse.context_window > 0
                  ? Math.round(((pulse.context_tokens ?? 0) / pulse.context_window) * 100)
                  : 0
              const last = pulse?.last_tool || pulse?.last_text || item.title
              return (
                <button
                  key={item.id}
                  type="button"
                  onClick={() => (pulse?.run ? onOpenRun(pulse.run) : onOpenIntent(item.id))}
                  title={pulse?.run ?? item.title}
                  className={`flex w-full items-center gap-2.5 rounded-lg px-2.5 py-2 text-left transition-colors hover:bg-surface-2 ${
                    focusIntentID === item.id ? 'bg-surface-2' : ''
                  }`}
                >
                  <span className="h-2 w-2 flex-none rounded-full bg-success motion-safe:animate-pulse" aria-hidden="true" />
                  <span className="min-w-0 flex-1">
                    <span className="block font-mono text-caption font-semibold text-ink-1">
                      {pulse?.run ?? item.id} · {item.id}
                    </span>
                    <span className="block truncate text-meta text-ink-3">
                      {last} · {fmtTokens(run?.tokens ?? 0)} tok · {run?.declared_facts ?? 0} 事实 · 上下文 {ctxPct}%
                      {(pulse?.tool_failures ?? 0) > 0 ? ` · 工具失败 ${pulse?.tool_failures}` : ''}
                    </span>
                  </span>
                  <span className="flex-none text-right text-meta text-ink-3">
                    <span className="block truncate text-ink-2">{run?.dispatched_by ?? '—'}</span>
                    <span className="zrcin-nums block font-mono">静默 {pulse?.idle_seconds ?? 0}s</span>
                  </span>
                </button>
              )
            })}
          </div>
        )}
      </section>

      <section aria-label="热事实 · 供料" className="border-t border-hairline">
        <SectionHead title="③ 热事实 · 供料" />
        {hotFacts.length === 0 ? (
          <p className="px-3 pb-2 text-caption text-ink-3">没有可提示的热事实</p>
        ) : (
          <div className="px-2">
            {hotFacts.map((f) => (
              <div key={f.id} className="flex items-center gap-2 border-b border-hairline px-1.5 py-1.5 text-caption last:border-b-0">
                <span className="flex-none rounded border border-border bg-surface-2 px-1 font-mono text-meta text-ink-2">
                  {f.kind}
                </span>
                <span className="min-w-0 flex-1 truncate" title={f.title}>
                  <span className="font-mono text-meta text-ink-3">{f.id}</span> · {f.title}
                </span>
                <span className="zrcin-nums flex-none font-mono text-meta text-ink-3">{f.score.toFixed(2)}</span>
                <span
                  className={`flex-none rounded border px-1.5 py-px text-meta ${
                    f.unconsumed ? 'border-warning/30 bg-warning/10 text-warning' : 'border-hairline bg-surface-2 text-ink-2'
                  }`}
                >
                  {f.unconsumed ? '无消费者' : `${f.consumers} 条意图`}
                </span>
              </div>
            ))}
          </div>
        )}
      </section>

      {/* 翻转清单：同一条覆盖格上的观察前后结果不同——「现场变了」的可见残留。
          哪一侧为准归读者判断；事实走界面现成的打开方式。空清单整块不渲染。 */}
      {flips.length > 0 && (
        <section aria-label="翻转 · 覆盖格" className="border-t border-hairline">
          <SectionHead title="④ 翻转 · 覆盖格" />
          <div className="flex flex-col gap-1 px-2 pb-2">
            {flips.map((f) => (
              <div key={f.key} className="rounded-lg border border-hairline bg-surface-1 px-3 py-2">
                <div className="truncate text-caption font-semibold text-ink-1">{flipHead(f)}</div>
                <div className="mt-1 flex flex-col gap-0.5">
                  {f.results.map((r) => (
                    <div key={`${r.fact}:v${r.claim_version}`} className="flex min-w-0 items-baseline gap-2 text-caption">
                      <span className="zrcin-mono flex-none rounded border border-border bg-surface-2 px-1 text-meta text-ink-2">
                        {r.result}
                      </span>
                      <FactLink id={r.fact} onOpenFact={onOpenFact} />
                      <span className="zrcin-mono flex-none text-meta text-ink-3">v{r.claim_version}</span>
                      <span className="zrcin-mono ml-auto flex-none text-meta text-ink-3">{fmtTime(r.at)}</span>
                    </div>
                  ))}
                </div>
              </div>
            ))}
          </div>
        </section>
      )}

      {/* 决策轮序列：最近几个计入轮的三计数与窗口内运行增益，旧到新。未测量
          行是「没有结算记录」的运行数——产出未知，不与零产出混写。空序列整块
          不渲染；序列只进界面，不进决策摘要。 */}
      {series.length > 0 && (
        <section aria-label="决策轮序列" className="border-t border-hairline">
          <SectionHead title="⑤ 决策轮序列" />
          <div className="overflow-x-auto px-2 pb-3">
            <table className="min-w-max text-left">
              <thead>
                <tr>
                  <th scope="col" aria-label="计数" />
                  {series.map((c) => (
                    <th
                      key={c.at}
                      scope="col"
                      title={fmtTime(c.at)}
                      className="zrcin-nums px-1.5 pb-1 font-mono text-meta font-normal text-ink-3"
                    >
                      {roundAt(c.at)}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                <SeriesRow label="动作" border rounds={series} cell={(c) => counted(c.activity)} />
                <SeriesRow label="知识" border rounds={series} cell={(c) => counted(c.knowledge)} />
                <SeriesRow label="验收" border rounds={series} cell={(c) => counted(c.acceptance)} />
                <tr className="border-t border-hairline">
                  <th scope="row" colSpan={series.length + 1} className="pb-0.5 pt-2 pr-2 text-meta font-normal text-ink-3">新增</th>
                </tr>
                <SeriesRow label="事实" rounds={series} cell={(c) => counted(c.gain.facts)} />
                <SeriesRow label="能力" rounds={series} cell={(c) => counted(c.gain.capabilities)} />
                <SeriesRow label="访问" rounds={series} cell={(c) => counted(c.gain.access)} />
                <SeriesRow label="覆盖" rounds={series} cell={(c) => counted(c.gain.coverage)} />
                <SeriesRow
                  label="未测"
                  border
                  mutedLabel
                  rounds={series}
                  cell={(c) => {
                    const unmeasured = c.unmeasured ?? 0
                    return unmeasured > 0
                      ? {
                          text: String(unmeasured),
                          cls: 'font-semibold text-warning',
                          title: `窗口内 ${unmeasured} 个运行没有结算记录，它们的产出未知，不计入上面的新增`,
                        }
                      : { text: '—', cls: 'text-ink-3' }
                  }}
                />
              </tbody>
            </table>
          </div>
        </section>
      )}
    </div>
  )
}
