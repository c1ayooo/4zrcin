import { useState } from 'react'
import { Boxes, Download, RefreshCw } from 'lucide-react'
import { Badge, Button, Callout, Chip, EmptyState, Field, Input, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, Sheet, SheetContent, SheetHeader, SheetTitle, SkeletonList } from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { useLoad } from '@/lib/hooks'
import { api } from '@/lib/api'
import type { AssetSourceRow, AssetTreeResponse, AssetUnit, LibraryAsset } from '@/lib/types'

/**
 * 全局资产库（4zassets）：整库读——查询语言搜索框（`unit==…` 按单位筛）、
 * 类型 Chip、按根资产分组的可折叠列表；点行开右侧 DetailSheet 看来源与
 * 下级，单位在库里指派。页头「未镜像 N」只在有不可解析事实时出现。
 */


interface TreeResponse {
  roots: { asset: LibraryAsset; children: LibraryAsset[] }[]
  meta: { mirrored: number; skipped: number; failed: number }
}

const TYPE_CHIPS: readonly { id: string; label: string }[] = [
  { id: '', label: '全部类型' },
  { id: 'root_domain', label: '根域名' },
  { id: 'subdomain', label: '子域名' },
  { id: 'ip', label: 'IP' },
  { id: 'service', label: '服务' },
  { id: 'endpoint', label: '端点' },
  { id: 'app', label: '应用' },
]

const TYPE_LABELS: Record<string, string> = {
  root_domain: '根域名', subdomain: '子域名', ip: 'IP', service: '服务', endpoint: '端点', app: '应用',
}

function typeLabel(type: string): string {
  return TYPE_LABELS[type] ?? type
}

export function AssetLibrary() {
  const [expr, setExpr] = useState('')
  const [typeFilter, setTypeFilter] = useState('')
  const [selected, setSelected] = useState<LibraryAsset | null>(null)
  const [selectedChildren, setSelectedChildren] = useState<LibraryAsset[]>([])
  const [sources, setSources] = useState<AssetSourceRow[] | null>(null)
  const [sourceError, setSourceError] = useState('')
  const [rebuilding, setRebuilding] = useState(false)
  const [rebuildNote, setRebuildNote] = useState('')
  const [exporting, setExporting] = useState(false)
  const [exportNote, setExportNote] = useState('')
  const [newUnit, setNewUnit] = useState('')
  const [unitNote, setUnitNote] = useState('')

  const tree = useLoad<AssetTreeResponse>(async () => {
    const clauses: string[] = []
    if (typeFilter) clauses.push(`type=="${typeFilter}"`)
    if (expr.trim()) clauses.push(expr.trim())
    return api.assetLibraryTree(clauses.join(' and '))
  }, [expr, typeFilter])

  const units = useLoad<{ units: AssetUnit[] }>(() => api.assetUnits(), [])
  const unitRows = units.data?.units ?? []

  async function createUnit() {
    if (!newUnit.trim()) return
    try {
      await api.assetUnitCreate(newUnit.trim())
      setNewUnit('')
      setUnitNote('')
      units.reload()
    } catch (e) {
      setUnitNote(e instanceof Error ? e.message : String(e))
    }
  }

  async function removeUnit(id: number) {
    try {
      await api.assetUnitDelete(id)
      setUnitNote('')
      units.reload()
      tree.reload()
    } catch (e) {
      setUnitNote(e instanceof Error ? e.message : String(e))
    }
  }

  async function assignUnit(assetId: number, unitId: number) {
    try {
      await api.assetUnitAssign(assetId, unitId)
      setUnitNote('')
      tree.reload()
      units.reload()
    } catch (e) {
      setUnitNote(e instanceof Error ? e.message : String(e))
    }
  }

  async function exportJSONL() {
    setExporting(true)
    setExportNote('')
    try {
      const res = await fetch(api.assetLibraryExport(expr.trim()))
      if (!res.ok) {
        const body = await res.json().catch(() => ({}))
        throw new Error(body.error || String(res.status))
      }
      const url = URL.createObjectURL(await res.blob())
      const a = document.createElement('a')
      a.href = url
      a.download = 'assets-gogo.jsonl'
      a.click()
      URL.revokeObjectURL(url)
    } catch (e) {
      setExportNote(e instanceof Error ? e.message : String(e))
    } finally {
      setExporting(false)
    }
  }

  const roots = tree.data?.roots ?? []
  const skipped = tree.data?.meta.skipped ?? 0
  const failed = tree.data?.meta.failed ?? 0

  async function openAsset(asset: LibraryAsset, children: LibraryAsset[]) {
    setSelected(asset)
    setSelectedChildren(children)
    setSources(null)
    setSourceError('')
    try {
      const detail = await api.assetLibraryDetail(asset.id)
      setSources(detail.sources)
    } catch (e) {
      // 失败与「无来源」是两件事：错误按错误显示，不冒充成「候选登记资产」。
      setSources([])
      setSourceError(e instanceof Error ? e.message : String(e))
    }
  }

  async function rebuild() {
    setRebuilding(true)
    setRebuildNote('')
    try {
      const out = await api.assetLibraryRebuild()
      setRebuildNote(`重建完成：${out.projects} 个项目 ${out.facts} 条事实`)
      tree.reload()
    } catch (e) {
      setRebuildNote(e instanceof Error ? e.message : String(e))
    } finally {
      setRebuilding(false)
    }
  }

  return (
    <Page
      title="资产库"
      meta={
        <>
          {skipped > 0 && (
            <span className="text-meta text-warning zrcin-nums" title="标题不可解析、未镜像进库的事实数（明细在实例日志）">
              未镜像 {skipped}
            </span>
          )}
          {failed > 0 && (
            <span
              className="text-meta text-destructive zrcin-nums"
              title="镜像失败的事实数（磁盘、权限或并发写冲突；明细在实例日志，可用重建修复索引）"
            >
              镜像失败 {failed}
            </span>
          )}
          <span className="text-meta text-ink-3 zrcin-nums">根资产 {roots.length}</span>
        </>
      }
      actions={
        <>
          <Button size="sm" variant="outline" onClick={() => tree.reload()} disabled={tree.loading}>
            <RefreshCw className="h-3.5 w-3.5" /> 刷新
          </Button>
          <Button size="sm" variant="outline" onClick={() => void exportJSONL()} disabled={exporting} loading={exporting} loadingLabel="导出中…">
            <Download className="h-3.5 w-3.5" /> 导出
          </Button>
          <Button size="sm" variant="outline" onClick={() => void rebuild()} disabled={rebuilding} loading={rebuilding} loadingLabel="重建中…">
            重建资产库
          </Button>
        </>
      }
    >
      <div className="mx-auto w-full max-w-[88rem] space-y-4">
        {rebuildNote && <Callout tone={rebuildNote.startsWith('重建完成') ? 'success' : 'destructive'}>{rebuildNote}</Callout>}
        {exportNote && <Callout tone="destructive">{exportNote}</Callout>}
        <Panel title="搜索" bodyClassName="space-y-3">
          <Field label="查询" hint={`例如 type=="service" and port==443；留空看整库`}>
            <Input value={expr} onChange={(e) => setExpr(e.target.value)} placeholder='type=="service" and port==443'
              className="h-8 font-mono text-caption" spellCheck={false} autoComplete="off" />
          </Field>
          <div className="flex flex-wrap gap-1.5" role="group" aria-label="类型过滤">
            {TYPE_CHIPS.map((chip) => (
              <Chip key={chip.id} active={typeFilter === chip.id} onClick={() => setTypeFilter(chip.id)}>{chip.label}</Chip>
            ))}
          </div>
        </Panel>

        <Panel title="单位" bodyClassName="space-y-2">
          {unitNote && <Callout tone="destructive">{unitNote}</Callout>}
          {unitRows.length === 0 && <p className="text-caption text-ink-2">还没有单位。</p>}
          {unitRows.length > 0 && (
            <ul role="list" className="divide-y divide-hairline">
              {unitRows.map((u) => (
                <li key={u.id} className="flex items-center gap-2 px-1 py-1.5 text-caption">
                  <span className="text-ink">{u.name}</span>
                  <span className="zrcin-nums text-ink-3">{u.assets}</span>
                  <Button size="xs" variant="ghost" className="ml-auto" disabled={u.assets > 0} onClick={() => void removeUnit(u.id)}>
                    删除
                  </Button>
                </li>
              ))}
            </ul>
          )}
          <div className="flex gap-2">
            <Input value={newUnit} onChange={(e) => setNewUnit(e.target.value)} placeholder="单位名称"
              className="h-8" onKeyDown={(e) => e.key === 'Enter' && void createUnit()} />
            <Button size="sm" variant="outline" onClick={() => void createUnit()}>新建</Button>
          </div>
        </Panel>

        <Panel title="库" bodyClassName="p-0">
          {tree.loading && <div className="p-4"><SkeletonList count={4} /></div>}
          {tree.error && <div className="p-4"><Callout tone="destructive">{tree.error}</Callout></div>}
          {!tree.loading && roots.length === 0 && (
            <EmptyState icon={Boxes} title="库里还没有资产" description="还没有项目写过可解析的 host 或 service 事实。" />
          )}
          {roots.length > 0 && (
            <ul role="list" className="divide-y divide-hairline" aria-label="资产库">
              {roots.map((root) => (
                <li key={root.asset.id} className="px-3 py-2">
                  <button
                    type="button"
                    onClick={() => openAsset(root.asset, root.children)}
                    className="flex w-full min-w-0 items-center gap-2 px-1 py-1.5 text-left transition-colors hover:bg-surface-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                  >
                    <span className="min-w-0 truncate font-mono text-ui font-medium text-ink">{root.asset.label}</span>
                    <Badge size="sm" variant="muted">{typeLabel(root.asset.type)}</Badge>
                    {root.asset.unit && <Badge size="sm" variant="muted">{root.asset.unit}</Badge>}
                    <span className="ml-auto shrink-0 font-mono text-meta text-ink-3 zrcin-nums">
                      {root.asset.last_seen.slice(0, 10)}
                    </span>
                  </button>
                  {root.children.length > 0 && (
                    <div className="ml-4 mt-1 border-l border-hairline pl-3">
                      {root.children.map((child) => (
                        <button
                          key={child.id}
                          type="button"
                          onClick={() => openAsset(child, [])}
                          className="flex w-full min-w-0 items-center gap-2 px-1 py-1 text-left transition-colors hover:bg-surface-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                        >
                          <span className="min-w-0 truncate font-mono text-caption text-ink-2">{child.label}</span>
                          <Badge size="sm" variant="muted">{typeLabel(child.type)}</Badge>
                        </button>
                      ))}
                    </div>
                  )}
                </li>
              ))}
            </ul>
          )}
        </Panel>
      </div>

      <Sheet open={!!selected} onOpenChange={(open) => !open && setSelected(null)}>
        <SheetContent side="right" className="flex w-full flex-col gap-0 p-0 sm:max-w-3xl">
          {selected && (
            <>
              <SheetHeader className="border-b border-hairline p-4">
                <SheetTitle className="zrcin-break font-mono text-ui font-medium">{selected.label}</SheetTitle>
                <div className="mt-1 flex flex-wrap items-center gap-2">
                  <Badge size="sm" variant="muted">{typeLabel(selected.type)}</Badge>
                  <span className="font-mono text-meta text-ink-3">{selected.key}</span>
                  <Select value={selected.unit_id ? String(selected.unit_id) : '0'} onValueChange={(v) => void assignUnit(selected.id, Number(v))}>
                    <SelectTrigger className="ml-auto h-7 w-[160px] text-caption"><SelectValue /></SelectTrigger>
                    <SelectContent>
                      <SelectItem value="0">未归属</SelectItem>
                      {unitRows.map((u) => (
                        <SelectItem key={u.id} value={String(u.id)}>{u.name}</SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
              </SheetHeader>
              <div className="min-h-0 flex-1 space-y-4 overflow-y-auto p-4">
                <Panel title="来源">
                  {sourceError && (
                    <Callout tone="destructive">{sourceError}</Callout>
                  )}
                  {sources === null ? (
                    <div className="p-2"><SkeletonList count={2} /></div>
                  ) : !sourceError && sources.length === 0 ? (
                    <p className="p-2 text-caption text-ink-2">这条资产来自候选登记，没有事实来源。</p>
                  ) : (
                    <ul role="list" className="divide-y divide-hairline">
                      {sources.map((src) => (
                        <li key={src.project_id + src.fact_id} className="flex flex-wrap items-center gap-2 px-2 py-2 text-caption">
                          <span className="font-mono text-ink">{src.project_id}</span>
                          <span className="font-mono text-ink-3">{src.fact_id}</span>
                          <span className="zrcin-nums text-ink-3">v{src.assert_ver}</span>
                          {src.status === 'withdrawn' && <Badge size="sm" variant="warning">已撤回</Badge>}
                          {src.evidence.length > 0 && (
                            <span
                              className="max-w-[220px] truncate font-mono text-ink-3"
                              title={src.evidence.join('；')}
                            >
                              {src.evidence.length === 1 ? src.evidence[0] : `${src.evidence.length} 条证据`}
                            </span>
                          )}
                          <span className="ml-auto font-mono text-ink-3 zrcin-nums">{src.observed_at.slice(0, 10)}</span>
                        </li>
                      ))}
                    </ul>
                  )}
                </Panel>
                {selectedChildren.length > 0 && (
                  <Panel title="下级">
                    <ul role="list" className="divide-y divide-hairline">
                      {selectedChildren.map((child) => (
                        <li key={child.id} className="flex items-center gap-2 px-2 py-2 text-caption">
                          <span className="font-mono text-ink">{child.label}</span>
                          <Badge size="sm" variant="muted">{typeLabel(child.type)}</Badge>
                        </li>
                      ))}
                    </ul>
                  </Panel>
                )}
              </div>
            </>
          )}
        </SheetContent>
      </Sheet>
    </Page>
  )
}
