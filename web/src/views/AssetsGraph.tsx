import { useEffect, useMemo, useRef, useState } from 'react'
import { Boxes, Crosshair, Download, RefreshCw } from 'lucide-react'
import { Badge, Button, Callout, Chip, EmptyState, Sheet, SheetContent, SheetHeader, SheetTitle, SkeletonList } from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { ASSET_LIBRARY_CHIPS, coverageDot, groupVisibleUnderChip, type AssetLibraryChip } from '@/lib/asset-library'
import { assetTypeDistribution, layoutAssetGraph, type AssetGraphLayout } from '@/lib/asset-graph'
import { CANVAS, readGraphPalette } from '@/graph/palette'
import { api } from '@/lib/api'
import { useLoad } from '@/lib/hooks'
import type { AssetGroup, AssetMember, AssetSourceRow } from '@/lib/types'

/**
 * 资产页（一级导航）：力导向关系图谱 + 右侧资产清单 + 来源类型分布。
 * 图谱的「从属」来自资产分组树（已落账的结构），不是新造的事实关系；节点
 * 覆盖态按服务端给出的 coverage 原样着色，不在前端重新判定。点节点/清单行
 * 都打开同一详情抽屉，来源事实由 assetDetail 提供。
 */

const TYPE_LABELS: Record<string, string> = {
  root_domain: '根域名', subdomain: '子域名', ip: 'IP', service: '服务', endpoint: '端点', app: '应用',
}
const typeLabel = (t: string) => TYPE_LABELS[t] ?? t

const rowButtonClass = 'flex w-full min-w-0 items-center gap-2 px-2 py-1.5 text-left transition-colors hover:bg-surface-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50'

type Colors = typeof CANVAS

/** Canvas 从 CSS token 取色，主题切换时重读；与图谱主画布同一套 palette。 */
function useAssetColors(): Colors {
  const [colors, setColors] = useState<Colors>({ ...CANVAS })
  useEffect(() => {
    if (typeof document === 'undefined' || !document.documentElement || typeof getComputedStyle !== 'function') return
    const root = document.documentElement
    const sync = () => setColors(readGraphPalette(getComputedStyle(root)).colors)
    sync()
    const observer = new MutationObserver(sync)
    observer.observe(root, { attributes: true, attributeFilter: ['class'] })
    return () => observer.disconnect()
  }, [])
  return colors
}

function nodeColor(colors: Colors, node: { root: boolean; coverage?: string }): string {
  if (node.root) return colors.primary
  if (node.coverage === 'tested') return colors.success
  if (node.coverage === 'untested') return colors.warning
  return colors.ink3
}

/** 页面按固定画布算一次布局；按实际容器等比缩放，不每帧重跑力模拟。 */
function scaleLayout(layout: AssetGraphLayout, w: number, h: number): AssetGraphLayout {
  const sx = layout.nodes.length ? w / 900 : 1
  const sy = layout.nodes.length ? h / 560 : 1
  return {
    edges: layout.edges,
    nodes: layout.nodes.map((n) => ({ ...n, x: n.x * sx, y: n.y * sy })),
  }
}

function AssetCanvas({ layout, selected, onSelect }: { layout: AssetGraphLayout; selected: number | null; onSelect: (id: number) => void }) {
  const ref = useRef<HTMLCanvasElement | null>(null)
  const wrapRef = useRef<HTMLDivElement | null>(null)
  const colors = useAssetColors()
  const [size, setSize] = useState({ w: 900, h: 560 })

  useEffect(() => {
    const el = wrapRef.current
    if (!el || typeof ResizeObserver === 'undefined') return
    const ro = new ResizeObserver((entries) => {
      const r = entries[0]?.contentRect
      if (r && r.width > 0 && r.height > 0) setSize({ w: Math.round(r.width), h: Math.round(r.height) })
    })
    ro.observe(el)
    return () => ro.disconnect()
  }, [])

  const scaled = useMemo(() => scaleLayout(layout, size.w, size.h), [layout, size.w, size.h])

  useEffect(() => {
    const canvas = ref.current
    if (!canvas) return
    const dpr = typeof window !== 'undefined' ? window.devicePixelRatio || 1 : 1
    canvas.width = size.w * dpr
    canvas.height = size.h * dpr
    const ctx = canvas.getContext('2d')
    if (!ctx) return
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
    ctx.fillStyle = colors.background
    ctx.fillRect(0, 0, size.w, size.h)

    const byID = new Map(scaled.nodes.map((n) => [n.id, n]))
    ctx.lineWidth = 1
    ctx.strokeStyle = colors.hairline
    for (const edge of scaled.edges) {
      const s = byID.get(edge.source)
      const t = byID.get(edge.target)
      if (!s || !t) continue
      ctx.beginPath()
      ctx.moveTo(s.x, s.y)
      ctx.lineTo(t.x, t.y)
      ctx.stroke()
    }
    for (const n of scaled.nodes) {
      const r = n.root ? 9 : 5
      ctx.beginPath()
      ctx.arc(n.x, n.y, selected === n.id ? r + 3 : r, 0, Math.PI * 2)
      ctx.fillStyle = nodeColor(colors, n)
      ctx.fill()
      if (selected === n.id) {
        ctx.strokeStyle = colors.ink
        ctx.lineWidth = 2
        ctx.stroke()
      }
      if (n.root) {
        ctx.fillStyle = colors.ink2
        ctx.font = '11px monospace'
        ctx.fillText(n.label.length > 22 ? n.label.slice(0, 22) + '…' : n.label, n.x + 12, n.y + 4)
      }
    }
  }, [scaled, colors, selected, size])

  function handleClick(event: React.MouseEvent<HTMLCanvasElement>) {
    const canvas = ref.current
    if (!canvas) return
    const rect = canvas.getBoundingClientRect()
    const x = event.clientX - rect.left
    const y = event.clientY - rect.top
    let best: { id: number; d: number } | null = null
    for (const n of scaled.nodes) {
      const d = Math.hypot(n.x - x, n.y - y)
      if (d < (n.root ? 16 : 12) && (!best || d < best.d)) best = { id: n.id, d }
    }
    if (best) onSelect(best.id)
  }

  return (
    <div ref={wrapRef} className="relative h-[min(62vh,560px)] min-h-[320px] w-full overflow-hidden rounded-lg border border-hairline bg-background">
      <canvas ref={ref} onClick={handleClick} className="block h-full w-full cursor-crosshair" role="img" aria-label="资产关系图谱，点击节点查看资产详情" />
      {layout.nodes.length === 0 && (
        <div className="pointer-events-none absolute inset-0 flex items-center justify-center">
          <span className="text-caption text-ink-3">还没有资产可绘制</span>
        </div>
      )}
    </div>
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
  const [selectedID, setSelectedID] = useState<number | null>(null)
  const [detail, setDetail] = useState<Detail | null>(null)
  const [detailError, setDetailError] = useState('')

  const groups = members.data?.groups ?? []
  const visible = groupVisibleUnderChip(chip, groups)
  const layout = useMemo(() => layoutAssetGraph(groups), [groups])
  const distribution = useMemo(() => assetTypeDistribution(groups), [groups])
  const maxCount = distribution[0]?.count ?? 1

  const allMembers: AssetMember[] = useMemo(() => {
    const out: AssetMember[] = []
    for (const g of visible) { out.push(g.asset); out.push(...g.children) }
    return out
  }, [visible])

  async function openAsset(id: number) {
    const node = allMembers.find((m) => m.id === id)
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

  return (
    <Page
      title="资产"
      meta={
        <>
          <span className="zrcin-nums text-meta text-ink-3">根资产 {groups.length}</span>
          <span className="zrcin-nums text-meta text-ink-3">实体 {layout.nodes.length}</span>
        </>
      }
      actions={
        <>
          <Button size="sm" variant="outline" onClick={() => members.reload()} disabled={members.loading}>
            <RefreshCw className="h-3.5 w-3.5" /> 刷新
          </Button>
          <Button size="sm" variant="outline" asChild>
            <a href={api.assetExportUrl('')} download>
              <Download className="h-3.5 w-3.5" /> 导出
            </a>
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

      <Panel title="来源类型分布" bodyClassName="p-4">
        {distribution.length === 0 ? (
          <p className="text-caption text-ink-3">还没有资产。</p>
        ) : (
          <div className="flex flex-wrap gap-x-6 gap-y-2">
            {distribution.map((slice) => (
              <div key={slice.type} className="flex min-w-[150px] items-center gap-2">
                <span className="w-16 shrink-0 text-caption text-ink-2">{typeLabel(slice.type)}</span>
                <span className="h-1.5 flex-1 overflow-hidden rounded-full bg-surface-2">
                  <span className="block h-full rounded-full bg-primary" style={{ width: `${Math.max(4, (slice.count / maxCount) * 100)}%` }} />
                </span>
                <span className="zrcin-nums w-10 shrink-0 text-right font-mono text-meta text-ink-3">{slice.count}</span>
              </div>
            ))}
          </div>
        )}
      </Panel>

      <div className="mt-3 flex flex-wrap gap-1.5" role="group" aria-label="资产过滤">
        {ASSET_LIBRARY_CHIPS.filter((c) => c.id !== 'candidates').map((entry) => (
          <Chip key={entry.id} active={chip === entry.id} onClick={() => setChip(entry.id)}>
            {entry.label}
          </Chip>
        ))}
      </div>

      <div className="mt-3 grid grid-cols-1 gap-3 xl:grid-cols-[minmax(0,1fr)_320px]">
        <Panel title="关系图谱" extra={<span className="flex items-center gap-1 text-meta text-ink-3"><Crosshair className="h-3 w-3" /> 点节点看详情</span>} bodyClassName="p-3">
          {members.loading ? (
            <div className="p-4"><SkeletonList count={4} /></div>
          ) : groups.length === 0 ? (
            <EmptyState icon={Boxes} title="还没有资产" />
          ) : (
            <AssetCanvas layout={layout} selected={selectedID} onSelect={(id) => void openAsset(id)} />
          )}
        </Panel>

        <Panel title="资产清单" bodyClassName="p-0">
          {allMembers.length === 0 ? (
            <div className="p-4"><EmptyState icon={Boxes} title="没有资产" description="切换筛选或先导入扫描结果。" /></div>
          ) : (
            <ul role="list" className="zrcin-scroll max-h-[min(62vh,560px)] divide-y divide-hairline overflow-y-auto">
              {allMembers.map((m) => {
                const dot = coverageDot(m.coverage)
                return (
                  <li key={m.id}>
                    <button type="button" onClick={() => void openAsset(m.id)} className={rowButtonClass + (selectedID === m.id ? ' bg-surface-2' : '')}>
                      <Boxes className="h-3.5 w-3.5 shrink-0 text-ink-3" />
                      <span className="zrcin-break min-w-0 flex-1 truncate font-mono text-caption text-ink">{m.label}</span>
                      {dot && <span className={`text-eyebrow ${dot.tone === 'success' ? 'text-success' : 'text-warning'}`}>{dot.label}</span>}
                      <Badge size="sm" variant="muted">{typeLabel(m.type)}</Badge>
                    </button>
                  </li>
                )
              })}
            </ul>
          )}
        </Panel>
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
    </Page>
  )
}
