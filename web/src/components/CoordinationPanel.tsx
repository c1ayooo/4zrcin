import { Network } from 'lucide-react'
import { Badge, EmptyState } from '@cyber/ui'
import { Panel } from '@/components/Page'
import type { BoardResponse, CoordinationEntity } from '@/lib/types'

/**
 * 同实体协调：哪些已登记实体上有多条意图在跑，以及哪些已完成的动作改了实体
 * 却没有事实记录新状态。整块只读——不占租约、不做闸门、不拒绝派发；两列都是
 * 有界摘要，总数与已显示条数一起给出，读者不会把「这 12 行」当成账本全量。
 *
 * 没有登记实体的 running 意图列为未知，不按标题或正文猜实体。
 */
export function CoordinationPanel({
  board,
  onOpenIntent,
  className,
}: {
  board?: BoardResponse
  onOpenIntent?: (intentID: string) => void
  className?: string
}) {
  const coordination = board?.coordination
  const entities = coordination?.entities ?? []
  const unreconciled = coordination?.unreconciled ?? []
  const unknown = coordination?.running_without_entity ?? []
  if (!coordination || (entities.length === 0 && unreconciled.length === 0 && unknown.length === 0)) {
    return null
  }
  const entityTotal = coordination.entity_total ?? entities.length
  const unreconciledTotal = coordination.unreconciled_total ?? unreconciled.length
  return (
    <Panel
      data-testid="overview-coordination"
      title={
        <span className="flex items-center gap-1.5">
          <Network className="h-3.5 w-3.5 text-ink-3" /> 同实体协调
        </span>
      }
      extra={
        <span className="text-meta text-ink-3">
          只读提示，不拦派发
        </span>
      }
      bodyClassName="p-3"
      className={className}
    >
      {entities.length === 0 && unreconciled.length === 0 ? (
        <EmptyState
          title="没有需要协调的实体"
          description="意图或动作登记了实体后，这里会显示谁在动同一个实体。"
        />
      ) : (
        <div className="space-y-3">
          {entities.length > 0 && (
            <section className="space-y-1.5">
              <div className="flex items-center gap-2">
                <span className="text-caption text-ink-2">实体占用</span>
                <span className="zrcin-nums font-mono text-meta text-ink-3">
                  {entities.length}/{entityTotal}
                </span>
                {entityTotal > entities.length && (
                  <Badge size="sm" variant="secondary" title="账本里的实体总数；这里只显示有在跑意图或有动作的前几条">
                    已截断
                  </Badge>
                )}
              </div>
              <ul className="space-y-1">
                {entities.map((entity) => (
                  <EntityRow key={entity.entity_ref} entity={entity} onOpenIntent={onOpenIntent} />
                ))}
              </ul>
            </section>
          )}
          {unreconciled.length > 0 && (
            <section className="space-y-1.5">
              <div className="flex items-center gap-2">
                <span className="text-caption text-ink-2">动作已完但实体没有新事实</span>
                <span className="zrcin-nums font-mono text-meta text-ink-3">
                  {unreconciled.length}/{unreconciledTotal}
                </span>
              </div>
              <ul className="space-y-1">
                {unreconciled.map((row) => (
                  <li key={row.id} className="flex flex-wrap items-center gap-2 text-caption text-ink-2">
                    <span className="zrcin-break min-w-0 flex-1 truncate">{row.name || row.id}</span>
                    <span className="text-meta text-ink-3">
                      {row.reason === 'no_entity' ? '未登记实体' : '同实体之后没有新事实'}
                    </span>
                  </li>
                ))}
              </ul>
              <p className="text-meta text-ink-3">
                提示落一条状态事实即可消除；不拦动作、不挡派发。
              </p>
            </section>
          )}
          {unknown.length > 0 && (
            <p className="text-meta text-ink-3">
              另有 {unknown.length} 条在跑意图没有登记实体，按未知列出，不从标题推断。
            </p>
          )}
        </div>
      )}
    </Panel>
  )
}

function EntityRow({
  entity,
  onOpenIntent,
}: {
  entity: CoordinationEntity
  onOpenIntent?: (intentID: string) => void
}) {
  const running = entity.running ?? []
  const actions = entity.actions ?? []
  return (
    <li className="flex flex-wrap items-center gap-2">
      <span className="zrcin-break min-w-0 flex-1 truncate font-mono text-caption text-ink-2">
        {entity.entity_ref}
      </span>
      {running.length > 0 && (
        <Badge size="sm" variant="warning" title="正在这个实体上跑的意图">
          {entity.running_count ?? running.length} 在跑
        </Badge>
      )}
      {actions.length > 0 && (
        <Badge size="sm" variant="secondary" title="登记在这个实体上的外部动作">
          {actions.length} 动作
        </Badge>
      )}
      {running.length > 0 && onOpenIntent && (
        <button
          type="button"
          className="text-meta text-ink-3 underline-offset-2 hover:text-ink-1 hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
          onClick={() => onOpenIntent(running[0])}
        >
          看意图
        </button>
      )}
    </li>
  )
}
