// 经验库（战场知识 → 经验库）：节点上 JEV 沉淀的 Claim 与 Reflex，只读投影。
// 发布与编译是模型经节点 jev 命令做的事，控制台不代办；节点没配 JEV 或会话
// 不在节点上时，接口给 state=unavailable，这里显示错误而不是空表。

import { BrainCircuit, RefreshCw } from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  EmptyState,
  ListRow,
  SkeletonList,
  StatusIndicator,
} from '@cyber/ui'
import { Panel } from '@/components/Page'
import { api } from '@/lib/api'
import { fmtTime } from '@/lib/format'
import { useLoad } from '@/lib/hooks'
import {
  jevClaimSummary,
  jevClaimTypeLabel,
  jevLearningLabel,
  jevModeLabel,
  jevReflexStateLabel,
  jevReflexSummary,
  jevStatusLabel,
} from '@/lib/jev.ts'

export function JevLibrary() {
  const lib = useLoad(() => api.jevLibrary(), [])
  const view = lib.data
  const library = view?.library

  return (
    <div className="min-h-0 flex-1 overflow-auto overscroll-contain">
      <div className="mx-auto max-w-[1200px] space-y-4 p-4 pb-8 sm:p-6">
        {lib.error && (
          <div role="alert">
            <Callout tone="destructive">
              {lib.error}
              <Button size="xs" variant="outline" className="ml-2" onClick={() => lib.reload()}>重试</Button>
            </Callout>
          </div>
        )}
        {view?.state === 'unavailable' && (
          <div role="alert">
            <Callout tone="destructive">
              {view.reason}
              <Button size="xs" variant="outline" className="ml-2" onClick={() => lib.reload()}>重试</Button>
            </Callout>
          </div>
        )}
        {lib.loading && <SkeletonList count={4} />}
        {view?.state === 'available' && library && (
          <>
            <Panel
              title="节点状态"
              extra={
                <Button size="xs" variant="ghost" disabled={lib.refreshing} aria-label="刷新经验库"
                  onClick={() => lib.reload()}>
                  <RefreshCw className={lib.refreshing ? 'h-3.5 w-3.5 motion-safe:animate-spin' : 'h-3.5 w-3.5'} />
                  刷新
                </Button>
              }
            >
              <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
                <StatusIndicator status={jevStatusLabel(library.status).tone === 'success' ? 'success' : jevStatusLabel(library.status).tone === 'warning' ? 'warning' : 'idle'}
                  label={`JEV ${jevStatusLabel(library.status).label}`} />
                <span className="text-caption text-ink-2">接管：{jevModeLabel(library.mode)}</span>
                {library.learning && <span className="text-caption text-ink-2">{jevLearningLabel(library.learning)}</span>}
                {library.revision && (
                  <span className="zrcin-nums shrink-0 font-mono text-[11px] text-ink-3" title="库内容摘要">
                    rev {library.revision.slice(0, 12)}
                  </span>
                )}
                <span className="zrcin-nums ml-auto shrink-0 font-mono text-[11px] text-ink-3">
                  经会话 {view.session_id} · {fmtTime(view.checked_at)}
                </span>
              </div>
              {(library.status === 'off' || library.status === 'unavailable') && (
                <p className="mt-2 text-caption text-ink-3">
                  库内容是节点留下的记录；当前配置下不会新增判断或编译。
                </p>
              )}
            </Panel>

            <Panel title={`Claim · ${library.claims.length}`}>
              {library.claims.length === 0 ? (
                <EmptyState
                  compact
                  icon={BrainCircuit}
                  title="还没有已发布的判断"
                  description="执行者在运行中用节点的 jev 命令发布 Claim 后，会出现在这里。"
                />
              ) : (
                <div className="divide-y divide-hairline">
                  {library.claims.map(claim => (
                    <ListRow key={claim.id} className="min-h-[52px] gap-2.5 px-2.5 py-2.5">
                      <span className="flex min-w-0 items-center gap-2">
                        <Badge size="sm" variant="secondary" className="shrink-0">{jevClaimTypeLabel(claim.type)}</Badge>
                        <span className="zrcin-break min-w-0 text-[13px] text-ink">{jevClaimSummary(claim)}</span>
                      </span>
                      <span className="mt-0.5 block shrink-0 font-mono text-[11px] text-ink-3">{claim.id}</span>
                    </ListRow>
                  ))}
                </div>
              )}
            </Panel>

            <Panel title={`Reflex · ${library.reflexes.length}`}>
              {library.reflexes.length === 0 ? (
                <EmptyState
                  compact
                  icon={BrainCircuit}
                  title="还没有编译出的反射"
                  description="Claim 经节点编译并与证据复核通过后，会成为 Reflex 出现在这里。"
                />
              ) : (
                <div className="divide-y divide-hairline">
                  {library.reflexes.map(reflex => (
                    <ListRow key={reflex.id} className="min-h-[52px] gap-2.5 px-2.5 py-2.5">
                      <span className="flex min-w-0 items-center gap-2">
                        <Badge size="sm" variant={reflex.archived ? 'muted' : 'success'} className="shrink-0">
                          {jevReflexStateLabel(reflex)}
                        </Badge>
                        <span className="zrcin-break min-w-0 text-[13px] text-ink">{jevReflexSummary(reflex)}</span>
                      </span>
                      <span className="mt-1 flex min-w-0 flex-wrap items-center gap-x-3 gap-y-0.5">
                        <span className="shrink-0 font-mono text-[11px] text-ink-3">{reflex.id}</span>
                        {reflex.claim_ids?.length ? (
                          <span className="zrcin-break min-w-0 font-mono text-[11px] text-ink-3">
                            依据 {reflex.claim_ids.join('、')}
                          </span>
                        ) : null}
                        {reflex.archived && reflex.archive_reason && (
                          <span className="zrcin-break min-w-0 text-[11px] text-ink-3">归档：{reflex.archive_reason}</span>
                        )}
                      </span>
                    </ListRow>
                  ))}
                </div>
              )}
            </Panel>
          </>
        )}
      </div>
    </div>
  )
}
