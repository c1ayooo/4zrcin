// 事实页（?view=evidence&tab=facts）：意图登记的事实清单。
//
// 只读浏览面：关键词、类型、撤回状态、来源意图四个筛选 + 游标分页；行打开
// 右侧抽屉读全文、引用与证据副本。事实只有「在账本里／已撤回」一种状态，
// 没有核验判定列——独立复核是追加记录，入口留在图谱的事实面板（`?fact=`），
// 这一页不复制那套断言版本与复核记录。
//
// 数据全部来自账本：列表走 /api/facts（服务端排序与分页），抽屉按 id 读
// /api/facts/{id} 取证据行；计数、来源与观察时间原样显示，缺字段就留空。
import { useState } from 'react'
import { FileText, RefreshCw } from 'lucide-react'
import { Badge, Button, Callout, EmptyState, Input, ScrollArea, SheetTitle, SkeletonList } from '@cyber/ui'
import { cn } from '@cyber/theme'
import { DataError } from '@/components/DataError'
import { DetailSheet } from '@/components/DetailSheet'
import { EvidencePreview } from '@/components/EvidencePreview'
import { MiniMarkdown } from '@/components/MiniMarkdown'
import { Page, Panel } from '@/components/Page'
import { api } from '@/lib/api'
import { evidencePreviewFile, type PreviewFile } from '@/lib/evidence-preview'
import { fmtTime, severityLabel, severityVariant, shortID } from '@/lib/format'
import { useLoad } from '@/lib/hooks'
import { FACT_KIND_LABELS } from '@/lib/overview-insights'
import type { Fact } from '@/lib/types'

const PAGE_ROWS = 200
const KIND_OPTIONS = Object.entries(FACT_KIND_LABELS)

function kindLabel(kind: string): string {
  return FACT_KIND_LABELS[kind] ?? kind
}

const NO_FILTER = { q: '', kind: '', status: '', intent: '' }

export function Facts() {
  const [openFact, setOpenFact] = useState<Fact | null>(null)
  const [filters, setFilters] = useState(NO_FILTER)
  // 输入框是草稿：打字不查询，且清空筛选必须同时清掉框里的字（所以受控）。
  const [draft, setDraft] = useState(NO_FILTER)
  const [cursors, setCursors] = useState([''])
  const cursor = cursors.at(-1)
  const { q, kind, status, intent } = filters
  const queryKey = JSON.stringify([q, kind, status, intent, cursor])
  const list = useLoad(async () => ({
    queryKey,
    page: await api.factsPage({
      limit: PAGE_ROWS,
      cursor,
      q: q || undefined,
      kind: kind || undefined,
      status: status === '' ? undefined : (status as 'active' | 'withdrawn'),
      intent: intent || undefined,
    }),
  }), [queryKey])
  const page = list.data?.queryKey === queryKey ? list.data.page : undefined
  const busy = list.loading || list.refreshing
  const filtered = Boolean(q || kind || status || intent)

  return (
    <Page
      title="事实"
      actions={
        <Button size="sm" variant="outline" disabled={busy} onClick={() => {
          if (cursors.length > 1) setCursors([''])
          else list.reload()
        }}>
          <RefreshCw className={cn('h-3.5 w-3.5', list.refreshing && 'motion-safe:animate-spin')} /> 刷新
        </Button>
      }
    >
      {!busy && list.error && <DataError error={list.error} onRetry={list.reload} className="mb-3" />}

      <Panel
        title="事实清单"
        extra={page && (
          <span className="zrcin-nums font-mono text-meta text-ink-3">{page.total} 条</span>
        )}
        bodyClassName="p-0"
      >
        <form className="flex flex-wrap items-end gap-2 border-b border-hairline px-3 py-2.5" onSubmit={(event) => {
          event.preventDefault()
          setFilters({ ...draft, q: draft.q.trim(), intent: draft.intent.trim() })
          setCursors([''])
        }}>
          <label className="text-meta text-ink-3">
            关键词
            <Input name="q" value={draft.q} placeholder="标题 / 摘要 / ID" className="mt-1 h-8"
              onChange={(event) => setDraft((d) => ({ ...d, q: event.target.value }))} />
          </label>
          <label className="text-meta text-ink-3">
            类型
            <select name="kind" value={draft.kind} className="mt-1 block h-8 rounded-md border border-hairline bg-card px-2 text-ink"
              onChange={(event) => setDraft((d) => ({ ...d, kind: event.target.value }))}>
              <option value="">全部</option>
              {KIND_OPTIONS.map(([value, label]) => (
                <option key={value} value={value}>{label}</option>
              ))}
            </select>
          </label>
          <label className="text-meta text-ink-3">
            状态
            <select name="status" value={draft.status} className="mt-1 block h-8 rounded-md border border-hairline bg-card px-2 text-ink"
              onChange={(event) => setDraft((d) => ({ ...d, status: event.target.value }))}>
              <option value="">全部</option>
              <option value="active">在账本</option>
              <option value="withdrawn">已撤回</option>
            </select>
          </label>
          <label className="text-meta text-ink-3">
            来源意图 ID
            <Input name="intent" value={draft.intent} className="mt-1 h-8"
              onChange={(event) => setDraft((d) => ({ ...d, intent: event.target.value }))} />
          </label>
          <Button type="submit" size="sm" variant="outline">筛选</Button>
        </form>

        {!page && busy && (
          <div className="p-4">
            <SkeletonList count={6} />
          </div>
        )}

        {page?.facts.length === 0 && (
          <EmptyState
            icon={FileText}
            title={filtered ? '没有符合条件的事实' : '账本里还没有事实'}
            action={filtered ? (
              <Button size="sm" variant="outline" onClick={() => {
                setDraft(NO_FILTER)
                setFilters(NO_FILTER)
                setCursors([''])
              }}>
                清空筛选
              </Button>
            ) : undefined}
          />
        )}

        {page && page.facts.length > 0 && (
          <ul role="list" className="divide-y divide-hairline" aria-label="事实">
            {page.facts.map((fact, index) => (
              <li
                key={fact.id}
                className={cn(
                  'flex items-start gap-3 px-2.5 py-2.5 transition-colors',
                  index >= 8 && '[contain-intrinsic-size:auto_6rem] [content-visibility:auto]',
                  openFact?.id === fact.id
                    ? 'bg-primary/[0.09] zrcin-selected'
                    : 'hover:bg-surface-2 focus-within:bg-surface-2',
                )}
              >
                <button
                  type="button"
                  onClick={() => setOpenFact(fact)}
                  title="点击查看全文与证据"
                  className="flex min-w-0 flex-1 flex-col gap-1 rounded-md text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                >
                  <span className="flex flex-wrap items-center gap-1.5">
                    <Badge size="sm" variant="outline">{kindLabel(fact.kind)}</Badge>
                    {fact.severity && (
                      <Badge size="sm" variant={severityVariant(fact.severity)}>{severityLabel(fact.severity)}</Badge>
                    )}
                    {fact.withdrawn && (
                      <Badge size="sm" variant="warning" title={fact.retraction_reason || '作者或操作员撤回了这条断言'}>
                        已撤回
                      </Badge>
                    )}
                    <span className="font-mono text-meta text-ink-3">{fact.id}</span>
                  </span>
                  <span className="block truncate text-ui font-medium leading-5 text-ink" title={fact.title}>
                    {fact.title}
                  </span>
                  {fact.summary && (
                    <span className="line-clamp-2 text-caption leading-5 text-ink-2">{fact.summary}</span>
                  )}
                  <span className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-meta leading-4 text-ink-3">
                    <span className="font-mono">意图 {shortID(fact.intent_id)}</span>
                    <span className="zrcin-nums font-mono">证据 {(fact.evidence_ids ?? []).length}</span>
                    <span>置信 {fact.declared_confidence || '—'}</span>
                  </span>
                </button>
                <span className="zrcin-nums shrink-0 whitespace-nowrap font-mono text-meta leading-4 text-ink-3">
                  {fmtTime(fact.observed_at || fact.created_at)}
                </span>
              </li>
            ))}
          </ul>
        )}

        {(cursors.length > 1 || page?.next_cursor) && (
          <div className="flex flex-wrap items-center gap-2 border-t border-hairline px-3 py-2.5 text-meta text-ink-3">
            <Button size="xs" variant="outline" disabled={busy || cursors.length === 1}
              onClick={() => setCursors(cursors.slice(0, -1))}>
              上一页
            </Button>
            <Button size="xs" variant="outline" disabled={busy || !page?.next_cursor} onClick={() => {
              if (page?.next_cursor) setCursors([...cursors, page.next_cursor])
            }}>
              下一页
            </Button>
            <span role="status" className="zrcin-nums font-mono">
              第 {cursors.length} 页 · 按入账时间倒序
            </span>
          </div>
        )}
      </Panel>

      <FactSheet fact={openFact} onOpenChange={(open) => !open && setOpenFact(null)} />
    </Page>
  )
}

/**
 * 一条事实的阅读面：正文用列表行已有的那份，证据行按 id 另取（列表不背
 * 证据正文）。详情读失败只影响证据区，标题与正文照常可读。
 *
 * 断言版本与复核记录不在这一页铺开：图谱的事实面板（`?fact=`）才是它们
 * 的归属，这里只给入口。
 */
function FactSheet({ fact, onOpenChange }: { fact: Fact | null; onOpenChange: (open: boolean) => void }) {
  const [preview, setPreview] = useState<PreviewFile | null>(null)
  const id = fact?.id ?? ''
  const detail = useLoad(
    async () => (id ? { id, data: await api.fact(id) } : { id: '', data: undefined }),
    [id],
  )
  const loaded = detail.data?.id === id ? detail.data.data : undefined
  const evidence = loaded?.evidence ?? []
  const graphHref = fact ? `?view=graph#${encodeURIComponent(`f:${fact.id}`)}` : ''
  const intentHref = fact ? `?view=runs&intent=${encodeURIComponent(fact.intent_id)}` : ''

  return (
    <DetailSheet
      open={!!fact}
      onOpenChange={onOpenChange}
      header={fact && (
        <>
          <div className="zrcin-eyebrow">事实</div>
          <SheetTitle className="zrcin-break text-h3 leading-6 text-ink">{fact.title}</SheetTitle>
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <Badge size="sm" variant="outline">{kindLabel(fact.kind)}</Badge>
            {fact.severity && (
              <Badge size="sm" variant={severityVariant(fact.severity)}>{severityLabel(fact.severity)}</Badge>
            )}
            {fact.withdrawn && <Badge size="sm" variant="warning">已撤回</Badge>}
            {fact.origin && <Badge size="sm" variant="muted">{fact.origin}</Badge>}
          </div>
          <div className="zrcin-break flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-meta leading-4 text-ink-3">
            <span>id {fact.id}</span>
            <span>意图 {fact.intent_id}</span>
            <span className="zrcin-nums">观察于 {fmtTime(fact.observed_at || fact.created_at)}</span>
            {fact.claim_version !== undefined && <span className="zrcin-nums">断言 v{fact.claim_version}</span>}
          </div>
        </>
      )}
    >
      {fact && (
        <>
          <ScrollArea className="min-h-0 flex-1 [&_[data-radix-scroll-area-viewport]>div]:!block">
            <div className="min-w-0 space-y-4 px-5 py-4">
              {fact.withdrawn && (
                <Callout tone="warning">
                  {`已撤回${fact.retraction_reason ? `：${fact.retraction_reason}` : ''}${fact.retracted_at ? `（${fmtTime(fact.retracted_at)}）` : ''}`}
                </Callout>
              )}
              {fact.summary && (
                <p className="zrcin-break whitespace-pre-wrap text-body leading-relaxed text-ink-2">{fact.summary}</p>
              )}
              {fact.doc && fact.doc !== fact.summary && (
                <div className="zrcin-inset rounded-lg p-3">
                  <MiniMarkdown text={fact.doc} />
                </div>
              )}

              <section className="space-y-1.5">
                <h3 className="zrcin-section-title">证据</h3>
                {detail.error ? (
                  <DataError error={detail.error} onRetry={detail.reload} />
                ) : !loaded ? (
                  <SkeletonList count={2} />
                ) : evidence.length === 0 ? (
                  <p className="text-caption text-ink-3">这条事实没有关联证据</p>
                ) : (
                  <ul role="list" className="divide-y divide-hairline rounded-lg border border-hairline">
                    {evidence.map((e) => (
                      <li key={e.id} className="flex items-center gap-2 px-3 py-2">
                        <button
                          type="button"
                          onClick={() => setPreview(evidencePreviewFile(e))}
                          title="预览证据（不离开本页，不下载）"
                          className="min-w-0 flex-1 rounded-md text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                        >
                          <span className="zrcin-break block font-mono text-ui leading-5 text-ink">
                            {e.name || e.uri.split('/').pop() || e.uri}
                          </span>
                          <span className="zrcin-break mt-0.5 block font-mono text-meta leading-4 text-ink-3">{e.uri}</span>
                        </button>
                      </li>
                    ))}
                  </ul>
                )}
              </section>

              {(fact.refs ?? []).length > 0 && (
                <section className="space-y-1.5">
                  <h3 className="zrcin-section-title">引用</h3>
                  <ul role="list" className="space-y-1">
                    {(fact.refs ?? []).map((ref, index) => (
                      <li key={`${ref.scheme}:${ref.locator}:${index}`} className="zrcin-break font-mono text-meta leading-4 text-ink-2">
                        {ref.scheme}:{ref.locator}
                      </li>
                    ))}
                  </ul>
                </section>
              )}

              <div className="flex flex-wrap gap-2 border-t border-hairline pt-3">
                <Button asChild size="xs" variant="outline">
                  <a href={intentHref}>打开来源意图</a>
                </Button>
                <Button asChild size="xs" variant="ghost">
                  <a href={graphHref}>在图谱中定位</a>
                </Button>
              </div>
            </div>
          </ScrollArea>
          <EvidencePreview file={preview} onOpenChange={(open) => !open && setPreview(null)} />
        </>
      )}
    </DetailSheet>
  )
}
