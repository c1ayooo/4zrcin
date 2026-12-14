import { useMemo, useState } from 'react'
import { Boxes, Download, Network, RefreshCw, Search, Upload } from 'lucide-react'
import { Badge, Button, Callout, Chip, EmptyState, Input, Sheet, SheetContent, SheetHeader, SheetTitle, SkeletonList } from '@cyber/ui'
import { Page } from '@/components/Page'
import { ASSET_LIBRARY_CHIPS, coverageDot, groupVisibleUnderChip, type AssetLibraryChip } from '@/lib/asset-library'
import { assetCards, type AssetCard } from '@/lib/asset-graph'
import { api } from '@/lib/api'
import { useLoad } from '@/lib/hooks'
import type { AssetMember, AssetSearchResponse, AssetSourceRow } from '@/lib/types'

/**
 * 资产页（项目一级导航）：按根资产分卡，卡内按派生类型分行展示子域名、IP、
 * 服务（端口 / URL）与端点。派生字段只从服务端 attrs 读取，不重新判定关系；
 * 覆盖态也照服务端给出的原样显示。点标题或任一行开同一个事实来源抽屉。
 */

const TYPE_LABELS: Record<string, string> = {
  root_domain: '根域名', subdomain: '子域名', ip: 'IP', service: '服务', endpoint: '端点', app: '应用',
}
const typeLabel = (t: string) => TYPE_LABELS[t] ?? t

const rowButtonClass = 'flex w-full min-w-0 items-center gap-2 px-2 py-1.5 text-left transition-colors hover:bg-surface-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50'

function AssetCardView({ card, selected, onOpen }: { card: AssetCard; selected: number | null; onOpen: (id: number) => void }) {
  const dot = coverageDot(card.root.coverage)
  return (
    <article className="flex min-w-0 flex-col rounded-xl border border-hairline bg-card">
      <header className="flex shrink-0 flex-wrap items-center gap-2 border-b border-hairline px-4 py-3">
        <Network className="h-4 w-4 shrink-0 text-ink-3" aria-hidden="true" />
        <button
          type="button"
          onClick={() => onOpen(card.root.id)}
          className="zrcin-break min-w-0 flex-1 truncate text-left font-mono text-ui font-medium text-ink hover:underline"
          title={card.root.label}
        >
          {card.root.label}
        </button>
        <Badge size="sm" variant="muted">{typeLabel(card.root.type)}</Badge>
        {dot && (
          <span className={`text-eyebrow font-medium ${dot.tone === 'success' ? 'text-success' : 'text-warning'}`} title={dot.label}>
            {dot.label}
          </span>
        )}
        <span className="zrcin-nums shrink-0 font-mono text-meta text-ink-3">{card.children} 下级</span>
      </header>
      <div className="min-h-0 flex-1 px-4 py-3">
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-meta text-ink-3">
          <span>派生服务 <span className="zrcin-nums font-mono text-ink-2">{card.services}</span></span>
          <span>端口 <span className="zrcin-nums font-mono text-ink-2">{card.ports}</span></span>
          <span>URL <span className="zrcin-nums font-mono text-ink-2">{card.urls}</span></span>
        </div>
        {card.sections.length === 0 ? (
          <p className="mt-3 text-caption text-ink-3">这个根资产还没有下级实体。</p>
        ) : (
          <div className="mt-3 space-y-3">
            {card.sections.map((section) => (
              <section key={section.key} className="border-t border-hairline pt-3 first:border-t-0 first:pt-0">
                <h3 className="mb-1.5 text-meta font-medium text-ink-2">
                  {section.label}
                  <span className="zrcin-nums ml-1.5 font-mono text-ink-3">{section.rows.length}</span>
                </h3>
                <ul role="list" className="divide-y divide-hairline">
                  {section.rows.map((row) => {
                    const rowDot = coverageDot(row.coverage)
                    return (
                      <li key={row.id}>
                        <button
                          type="button"
                          onClick={() => onOpen(row.id)}
                          className={rowButtonClass + (selected === row.id ? ' bg-surface-2' : '')}
                        >
                          <span className="zrcin-break min-w-0 flex-1 truncate font-mono text-caption text-ink" title={row.label}>
                            {row.label}
                          </span>
                          {row.url && (
                            <span className="max-w-[38%] shrink-0 truncate font-mono text-meta text-ink-3" title={row.url}>
                              {row.url}
                            </span>
                          )}
                          {row.meta && <span className="shrink-0 font-mono text-meta text-ink-3">{row.meta}</span>}
                          {rowDot && (
                            <span className={`text-eyebrow ${rowDot.tone === 'success' ? 'text-success' : 'text-warning'}`} title={rowDot.label}>
                              {rowDot.label}
                            </span>
                          )}
                        </button>
                      </li>
                    )
                  })}
                </ul>
              </section>
            ))}
          </div>
        )}
      </div>
    </article>
  )
}

interface Detail {
  id: number
  label: string
  type: string
  sources: AssetSourceRow[]
}

export function AssetsGraph() {
  const members = useLoad(api.assetMembers, [])
  const [chip, setChip] = useState<AssetLibraryChip>('all')
  const [expr, setExpr] = useState('')
  const [selectedID, setSelectedID] = useState<number | null>(null)
  const [detail, setDetail] = useState<Detail | null>(null)
  const [detailError, setDetailError] = useState('')
  const [importOpen, setImportOpen] = useState(false)
  const [importPath, setImportPath] = useState('')
  const [importKind, setImportKind] = useState<'assets' | 'traffic'>('assets')
  const [importBusy, setImportBusy] = useState(false)
  const [importNote, setImportNote] = useState('')

  const groups = members.data?.groups ?? []
  const coverage = members.data?.coverage ?? { tested: 0, untested: 0, outside: 0 }
  const query = expr.trim()
  const search = useLoad<AssetSearchResponse | null>(async () => (query ? api.assetSearch(query) : null), [query])
  const searching = query.length > 0
  const searchIDs = useMemo(() => new Set(search.data?.items.map((i) => i.id) ?? []), [search.data])

  const shownGroups = useMemo(() => {
    const byChip = groupVisibleUnderChip(chip, groups)
    if (!searching) return byChip
    return byChip
      .map((g) => ({ asset: g.asset, children: g.children.filter((c) => searchIDs.has(c.id)) }))
      .filter((g) => searchIDs.has(g.asset.id) || g.children.length > 0)
  }, [groups, chip, searching, searchIDs])
  const cards = useMemo(() => assetCards(shownGroups), [shownGroups])
  const total = cards.reduce((sum, card) => sum + 1 + card.children, 0)

  async function openAsset(id: number) {
    const all: AssetMember[] = shownGroups.flatMap((g) => [g.asset, ...g.children])
    const node = all.find((m) => m.id === id)
    if (!node) return
    setSelectedID(id)
    setDetail({ id, label: node.label, type: node.type, sources: [] })
    setDetailError('')
    try {
      const res = await api.assetDetail(id)
      setDetail({ id, label: node.label, type: node.type, sources: res.sources })
    } catch (e) {
      setDetailError(e instanceof Error ? e.message : String(e))
    }
  }

  function closeDetail() {
    setSelectedID(null)
    setDetail(null)
    setDetailError('')
  }

  async function runImport() {
    if (!importPath.trim()) {
      setImportNote('需要服务器上的文件路径')
      return
    }
    setImportBusy(true)
    setImportNote('')
    try {
      const res = importKind === 'assets'
        ? await api.importAssets(importPath.trim())
        : await api.importTraffic(importPath.trim())
      setImportNote(JSON.stringify(res))
      setImportPath('')
      members.reload()
    } catch (e) {
      setImportNote(e instanceof Error ? e.message : String(e))
    } finally {
      setImportBusy(false)
    }
  }

  return (
    <Page
      title="资产"
      meta={
        <>
          <span className="zrcin-nums text-meta text-ink-3">根资产 {groups.length}</span>
          <span className="zrcin-nums text-meta text-ink-3">实体 {total}</span>
          <span className="zrcin-nums text-meta text-ink-3">已测 {coverage.tested} / 范围内 {coverage.tested + coverage.untested}</span>
        </>
      }
      actions={
        <>
          <Button size="sm" variant="outline" asChild>
            <a href={api.assetExportUrl('')} download>
              <Download className="h-3.5 w-3.5" aria-hidden="true" /> 导出
            </a>
          </Button>
          <Button size="sm" onClick={() => setImportOpen(true)}>
            <Upload className="h-3.5 w-3.5" aria-hidden="true" /> 导入
          </Button>
          <Button size="sm" variant="outline" onClick={() => members.reload()} disabled={members.loading}>
            <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" /> 刷新
          </Button>
        </>
      }
    >
      {members.error && (
        <Callout tone="destructive">
          {members.error}
          <Button size="xs" variant="outline" className="ml-2" onClick={() => members.reload()}>重试</Button>
        </Callout>
      )}
      {search.error && <Callout tone="destructive">{search.error}</Callout>}

      <div className="flex flex-wrap items-center gap-2">
        <div className="relative w-[220px] max-w-full">
          <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-3" aria-hidden="true" />
          <Input
            value={expr}
            onChange={(e) => setExpr(e.target.value)}
            placeholder="搜索资产…"
            aria-label="搜索资产"
            className="h-8 pl-8 text-caption"
            spellCheck={false}
            autoComplete="off"
          />
        </div>
        <div className="flex flex-wrap gap-1.5" role="group" aria-label="资产过滤">
          {ASSET_LIBRARY_CHIPS.filter((c) => c.id !== 'candidates').map((entry) => (
            <Chip key={entry.id} active={chip === entry.id} onClick={() => setChip(entry.id)}>
              {entry.label}
            </Chip>
          ))}
        </div>
      </div>

      {members.loading ? (
        <div className="mt-3"><SkeletonList count={3} /></div>
      ) : cards.length === 0 ? (
        <div className="mt-3">
          <EmptyState icon={Boxes} title={searching ? '查询没有命中' : '还没有资产'} description="换一个条件，或先导入扫描结果。" />
        </div>
      ) : (
        <div className="mt-3 grid grid-cols-1 gap-3 lg:grid-cols-2 2xl:grid-cols-3">
          {cards.map((card) => (
            <AssetCardView key={card.root.id} card={card} selected={selectedID} onOpen={(id) => void openAsset(id)} />
          ))}
        </div>
      )}

      <Sheet open={!!detail} onOpenChange={(open) => !open && closeDetail()}>
        <SheetContent side="right" className="w-full sm:max-w-lg">
          <SheetHeader>
            <SheetTitle className="zrcin-break font-mono">{detail?.label}</SheetTitle>
            {detail && <Badge size="sm" variant="muted" className="mt-1">{typeLabel(detail.type)}</Badge>}
          </SheetHeader>
          <div className="mt-4 space-y-2">
            <h3 className="zrcin-section-title">事实来源</h3>
            {detailError && <Callout tone="destructive">{detailError}</Callout>}
            {detail && detail.sources.length === 0 && !detailError ? (
              <p className="text-caption text-ink-3">这条资产没有可核对的事实来源。</p>
            ) : (
              <ul role="list" className="divide-y divide-hairline">
                {(detail?.sources ?? []).map((src) => (
                  <li key={src.project_id + src.fact_id} className="flex flex-wrap items-center gap-2 py-2 text-caption">
                    <span className="font-mono text-ink">{src.fact_id}</span>
                    <span className="font-mono text-ink-3">v{src.assert_ver}</span>
                    {src.status === 'withdrawn' && <Badge size="sm" variant="warning">已撤回</Badge>}
                    <span className="zrcin-nums ml-auto font-mono text-meta text-ink-3">{src.observed_at.slice(0, 10)}</span>
                  </li>
                ))}
              </ul>
            )}
          </div>
        </SheetContent>
      </Sheet>

      <Sheet open={importOpen} onOpenChange={setImportOpen}>
        <SheetContent side="right" className="w-full sm:max-w-md">
          <SheetHeader><SheetTitle>导入资产</SheetTitle></SheetHeader>
          <div className="mt-4 space-y-3">
            <div className="flex flex-wrap gap-1.5" role="group" aria-label="导入类型">
              <Chip active={importKind === 'assets'} onClick={() => setImportKind('assets')}>扫描结果</Chip>
              <Chip active={importKind === 'traffic'} onClick={() => setImportKind('traffic')}>HAR 流量</Chip>
            </div>
            <Input
              value={importPath}
              onChange={(e) => setImportPath(e.target.value)}
              placeholder={importKind === 'assets' ? 'cases/xxx/scan.jsonl' : 'C:\\caps\\site.har'}
              aria-label="服务器文件路径"
              className="h-8 font-mono text-caption"
              spellCheck={false}
              autoComplete="off"
            />
            <Button size="sm" onClick={() => void runImport()} loading={importBusy} loadingLabel="导入中…">
              <Download className="h-3.5 w-3.5" aria-hidden="true" /> 导入
            </Button>
            {importNote && <Callout tone="info">{importNote}</Callout>}
          </div>
        </SheetContent>
      </Sheet>
    </Page>
  )
}
