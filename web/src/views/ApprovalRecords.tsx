import { useCallback, useEffect, useState } from 'react'
import { ListChecks } from 'lucide-react'
import { Badge, Button, Callout, EmptyState, ListRow, SkeletonList } from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { WorkspaceSidebar } from '@/components/WorkspaceSidebar'
import { api } from '@/lib/api'
import type { GuardrailRecord } from '@/lib/types'
import { fmtTime } from '@/lib/format'

/** 分页档位：与后端默认 limit 对齐，「加载更多」每档 +50（上限在服务端）。 */
const PAGE_SIZE = 50

function decisionBadge(approve: boolean) {
  return approve ? (
    <Badge variant="success" size="sm" className="shrink-0">批准</Badge>
  ) : (
    <Badge variant="danger" size="sm" className="shrink-0">拒绝</Badge>
  )
}

/** 一条记录的稳定键：run + operation + 时刻，服务端不发记录 id。 */
function recordKey(rec: GuardrailRecord) {
  return `${rec.run_id}\n${rec.operation_id ?? ''}\n${rec.time}`
}

/**
 * 已做出的审批决定（kind=guardrail action=resolve 的运行日志回读）。列表加
 * 详情两栏，窄容器折叠成单栏（WorkspaceSidebar 的 disclosure 做法，同会话页）。
 * 记录是审计原文：工具与参数在快照缺失时为空，界面照实留空，不补猜测值。
 */
export function ApprovalRecords() {
  const [records, setRecords] = useState<GuardrailRecord[]>()
  const [hasMore, setHasMore] = useState(false)
  const [error, setError] = useState('')
  const [loading, setLoading] = useState(true)
  const [loadingMore, setLoadingMore] = useState(false)
  const [limit, setLimit] = useState(PAGE_SIZE)
  const [selectedKey, setSelectedKey] = useState('')
  const [listOpen, setListOpen] = useState(false)

  const load = useCallback(async (nextLimit: number) => {
    if (nextLimit <= PAGE_SIZE) setLoading(true)
    else setLoadingMore(true)
    try {
      const page = await api.guardrailRecords(nextLimit)
      setRecords(page.records)
      setHasMore(page.has_more)
      setError('')
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setLoading(false)
      setLoadingMore(false)
    }
  }, [])

  useEffect(() => { void load(limit) }, [load, limit])

  const selected = records?.find((rec) => recordKey(rec) === selectedKey)
  const firstLoad = loading && records === undefined

  const listBody = (
    <>
      {firstLoad && <SkeletonList count={5} />}
      {error && (
        <Callout tone="destructive">
          <span className="block">读取审批记录失败：{error}</span>
          <Button size="sm" variant="outline" className="mt-2" onClick={() => void load(limit)}>重试</Button>
        </Callout>
      )}
      {!firstLoad && !error && records?.length === 0 && (
        <EmptyState icon={ListChecks} title="还没有审批记录" />
      )}
      {records && records.length > 0 && (
        <>
          {records.map((rec) => (
            <ListRow
              key={recordKey(rec)}
              active={recordKey(rec) === selectedKey}
              onClick={() => setSelectedKey(recordKey(rec))}
              className="mb-1"
            >
              <span className="flex min-w-0 items-center gap-2">
                <span className="min-w-0 truncate text-ui font-medium text-ink">{rec.tool || '—'}</span>
                {decisionBadge(rec.approve)}
              </span>
              <span className="mt-1 flex min-w-0 items-center gap-2 text-meta text-ink-3">
                <span className="font-mono zrcin-nums">{fmtTime(rec.time)}</span>
              </span>
            </ListRow>
          ))}
          {hasMore && (
            <Button
              size="sm"
              variant="outline"
              className="mt-1"
              loading={loadingMore}
              onClick={() => setLimit((v) => v + PAGE_SIZE)}
            >
              加载更多
            </Button>
          )}
        </>
      )}
    </>
  )

  return (
    <Page title="审批记录" scroll={false} className="@container">
      <div className="flex h-full min-h-0 flex-col pt-3">
        <div className="flex min-h-0 flex-1 flex-col gap-4 @3xl:flex-row">
          <WorkspaceSidebar
            label="审批列表"
            summary={`${records?.length ?? 0} 条`}
            expanded={listOpen}
            onToggle={() => setListOpen((v) => !v)}
            className="@3xl:w-[340px]"
          >
            <Panel className="flex min-h-0 flex-1 flex-col overflow-hidden" bodyClassName="min-h-0 flex-1 overflow-y-auto p-2">
              {listBody}
            </Panel>
          </WorkspaceSidebar>
          <section aria-label="审批详情" className="min-h-[240px] min-w-0 flex-1 overflow-y-auto overscroll-contain @3xl:min-h-0">
            {selected ? (
              <Panel className="min-h-0" bodyClassName="min-w-0 space-y-4">
                <div className="flex min-w-0 items-center gap-2">
                  <h2 className="min-w-0 truncate text-h4 font-semibold text-ink">{selected.tool || '—'}</h2>
                  {decisionBadge(selected.approve)}
                </div>
                <section className="min-w-0">
                  <p className="text-meta text-ink-3">参数</p>
                  {selected.arguments_text ? (
                    <pre className="zrcin-scroll zrcin-break mt-1 max-h-80 overflow-auto whitespace-pre-wrap rounded-lg bg-surface-2 p-3 font-mono text-caption leading-relaxed text-ink-2">
                      {selected.arguments_text}
                    </pre>
                  ) : (
                    <p className="mt-1 text-caption text-ink-3">没有记录参数</p>
                  )}
                </section>
                <dl className="min-w-0 space-y-2 text-ui">
                  <div className="flex gap-3">
                    <dt className="shrink-0 text-ink-3">理由</dt>
                    <dd className="zrcin-break min-w-0 whitespace-pre-wrap text-ink-2">{selected.reason || '—'}</dd>
                  </div>
                  <div className="flex gap-3">
                    <dt className="shrink-0 text-ink-3">会话 ID</dt>
                    <dd className="zrcin-mono zrcin-break min-w-0 text-caption text-ink-2">{selected.session_id}</dd>
                  </div>
                  <div className="flex gap-3">
                    <dt className="shrink-0 text-ink-3">运行 ID</dt>
                    <dd className="zrcin-mono zrcin-break min-w-0 text-caption text-ink-2">{selected.run_id}</dd>
                  </div>
                </dl>
              </Panel>
            ) : (
              <div className="flex h-full min-h-[240px] items-center justify-center">
                <EmptyState compact icon={ListChecks} title="选择一条审批记录" />
              </div>
            )}
          </section>
        </div>
      </div>
    </Page>
  )
}
