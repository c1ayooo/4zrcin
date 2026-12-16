import { useMemo, useState } from 'react'
import { Boxes, Download, Network, RefreshCw, Search, Upload } from 'lucide-react'
import { Badge, Button, Callout, Chip, EmptyState, Input, Sheet, SheetContent, SheetHeader, SheetTitle, SkeletonList } from '@cyber/ui'
import { Page } from '@/components/Page'
import { AssetCanvas, ASSET_TYPE_LEGEND } from '@/components/AssetCanvas'
import { ASSET_LIBRARY_CHIPS, coverageDot, groupVisibleUnderChip, type AssetLibraryChip } from '@/lib/asset-library'
import { assetCorrespondence, assetRowMeta } from '@/lib/asset-graph'
import { api } from '@/lib/api'
import { useLoad } from '@/lib/hooks'
import type { AssetGroup, AssetMember, AssetSearchResponse, AssetSourceRow } from '@/lib/types'

/**
 * 资产页（项目一级导航）：左画布 + 右清单两栏。画布只承载结构——从属边
 * （根资产 → 下级）与解析边（子域名 record_value → IP，虚线）；端口、URL、
 * 服务名这些数据行在侧栏清单里逐行可读，画布不再把数据压成色点（上一版
 * 星点画布的失败原因）。派生字段只从服务端 attrs 读取，不重新判定关系；
 * 点画布节点或清单行开同一个事实来源抽屉。
 */

const TYPE_LABELS: Record<string, string> = {
  root_domain: '根域名', subdomain: '子域名', ip: 'IP', service: '服务', endpoint: '端点', app: '应用',
}
const typeLabel = (t: string) => TYPE_LABELS[t] ?? t

const LEGEND_TOKEN: Record<string, string> = Object.fromEntries(ASSET_TYPE_LEGEND.map((e) => [e.type, e.token]))

function TypeDot({ type }: { type: string }) {
  return (
    <span
      className="inline-block h-2 w-2 shrink-0 rounded-full"
      style={{ background: LEGEND_TOKEN[type] ?? 'var(--ink-3)' }}
      aria-hidden="true"
    />
  )
}

function CoverageMark({ coverage }: { coverage?: AssetMember['coverage'] }) {
  const dot = coverageDot(coverage)
  if (!dot) return null
  return (
    <span className={`shrink-0 text-eyebrow font-medium ${dot.tone === 'success' ? 'text-success' : 'text-warning'}`} title={dot.label}>
      {dot.label}
    </span>
  )
}

const rowButtonClass = 'flex w-full min-w-0 items-center gap-2 px-3 py-1.5 text-left transition-colors hover:bg-surface-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50'

function ListRows({ groups, selectedID, onOpen }: { groups: AssetGroup[]; selectedID: number | null; onOpen: (id: number) => void }) {
  return (
    <ul role="list" className="divide-y divide-hairline">
      {groups.map((g) => (
        <li key={g.asset.id}>
          <button
            type="button"
            onClick={() => onOpen(g.asset.id)}
            className={rowButtonClass + (selectedID === g.asset.id ? ' bg-surface-2' : '')}
          >
            <TypeDot type={g.asset.type} />
            <span className="zrcin-break min-w-0 flex-1 truncate font-mono text-caption font-medium text-ink" title={g.asset.label}>
              {g.asset.label}
            </span>
            {g.children.length > 0 && (
              <span className="zrcin-nums shrink-0 font-mono text-meta text-ink-3">{g.children.length} 下级</span>
            )}
            <CoverageMark coverage={g.asset.coverage} />
          </button>
          {g.children.length > 0 && (
            <ul role="list">
              {g.children.map((c) => {
                const m = assetRowMeta(c)
                return (
                  <li key={c.id}>
                    <button
                      type="button"
                      onClick={() => onOpen(c.id)}
                      className={rowButtonClass + ' pl-7' + (selectedID === c.id ? ' bg-surface-2' : '')}
                    >
                      <TypeDot type={c.type} />
                      <span className="zrcin-break min-w-0 flex-1 truncate font-mono text-caption text-ink-2" title={c.label}>
                        {c.label}
                      </span>
                      {m.meta && <span className="shrink-0 font-mono text-meta text-ink-3">{m.meta}</span>}
                      {m.url && (
                        <span className="max-w-[36%] shrink-0 truncate font-mono text-meta text-ink-3" title={m.url}>
                          {m.url}
                        </span>
                      )}
                      <CoverageMark coverage={c.coverage} />
                    </button>
                  </li>
                )
              })}
            </ul>
          )}
        </li>
      ))}
    </ul>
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
  const resolutions = useMemo(() => assetCorrespondence(shownGroups), [shownGroups])
  const total = shownGroups.reduce((sum, g) => sum + 1 + g.children.length, 0)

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
      <div className="@container">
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
        ) : shownGroups.length === 0 ? (
          <div className="mt-3">
            <EmptyState icon={Boxes} title={searching ? '查询没有命中' : '还没有资产'} description="换一个条件，或先导入扫描结果。" />
          </div>
        ) : (
          <div className="mt-3 flex min-w-0 flex-col gap-3 @3xl:flex-row">
            <div className="min-w-0 flex-1 space-y-2">
              <AssetCanvas
                groups={shownGroups}
                resolutions={resolutions}
                selectedID={selectedID}
                onOpen={(id) => void openAsset(id)}
              />
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-meta text-ink-3">
                <span>颜色=类型：</span>
                {ASSET_TYPE_LEGEND.map((entry) => (
                  <span key={entry.type} className="inline-flex items-center gap-1">
                    <span className="inline-block h-2 w-2 rounded-sm" style={{ background: entry.token }} />
                    {entry.label}
                  </span>
                ))}
                <span className="inline-flex items-center gap-1">
                  <span className="inline-block h-px w-4 border-t border-hairline" aria-hidden="true" />
                  实线=从属
                </span>
                <span className="inline-flex items-center gap-1">
                  <Network className="h-3 w-3 text-info" aria-hidden="true" />
                  虚线=解析到
                </span>
              </div>
            </div>
            <aside data-testid="asset-list" className="flex w-full shrink-0 flex-col @3xl:w-[320px]">
              <div className="zrcin-panel overflow-hidden rounded-xl">
                <p className="border-b border-hairline bg-surface-2/50 px-3 py-2 text-meta text-ink-3">
                  资产清单 · {total}
                </p>
                <div className="max-h-[480px] overflow-y-auto overscroll-contain">
                  <ListRows groups={shownGroups} selectedID={selectedID} onOpen={(id) => void openAsset(id)} />
                </div>
              </div>
            </aside>
          </div>
        )}
      </div>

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
