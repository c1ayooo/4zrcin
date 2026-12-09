import { useState } from 'react'
import { Boxes, Download, Network, RefreshCw } from 'lucide-react'
import { Badge, Button, Callout, Chip, EmptyState, Field, Input, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, Sheet, SheetContent, SheetHeader, SheetTitle, SkeletonList } from '@cyber/ui'
import { Page, Panel } from '@/components/Page'
import { api } from '@/lib/api'
import { useLoad } from '@/lib/hooks'
import {
  ASSET_LIBRARY_CHIPS,
  candidateActions,
  coverageDot,
  coverageIsEmpty,
  coverageMeta,
  groupVisibleUnderChip,
  type AssetLibraryChip,
} from '@/lib/asset-library'
import type { AssetCandidate, AssetGroup, AssetMember, AssetMirrorMeta, AssetSearchResponse, AssetSourceRow, AssetUnit, LibraryAsset } from '@/lib/types'

/**
 * 项目资产 tab 就是这个项目自己的资产库（docs/assets.md）：成员按根资产分组、
 * 行首覆盖状态点、页头 meta「已测 N / 范围内 M」与「未镜像 / 镜像失败」；查询
 * 语言搜索框切到搜索结果列表；行点开右侧抽屉看来源与下级、指派单位；页头
 * 「导出」下载当前查询的 gogo 形 JSONL，「重建」清空派生索引重跑镜像。候选行
 * 带登记/确认登记/放弃。导入面板照旧——操作员的显式导入不设候选，直接落事实。
 */

const TYPE_LABELS: Record<string, string> = {
  root_domain: '根域名', subdomain: '子域名', ip: 'IP', service: '服务', endpoint: '端点', app: '应用',
}

function typeLabel(type: string): string {
  return TYPE_LABELS[type] ?? type
}

// 候选行是组件不是函数：它带 useState，必须以 JSX 元素渲染——当普通函数
// 调用时它的 hooks 会挂进父组件的 hooks 序列，候选从 0 行变 1 行即
// 「Rendered more hooks」崩溃（真实渲染才暴露，单线测试看不见）。
function CandidateRow({ c, onDone }: { c: AssetCandidate; onDone: () => void }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const actions = candidateActions(c)
  async function run(fn: () => Promise<unknown>) {
    setBusy(true)
    setError('')
    try {
      await fn()
      onDone()
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  const raw = typeof c.raw === 'string' ? c.raw : JSON.stringify(c.raw)
  return (
    <li className="px-3 py-2.5">
      <div className="flex min-h-[24px] flex-wrap items-center gap-2">
        <span className="zrcin-break font-mono text-[13px] leading-5 text-ink">{raw}</span>
        <Badge size="sm" variant="muted">{c.status}</Badge>
        {actions.needsConfirm && <Badge size="sm" variant="warning">待确认</Badge>}
        {c.enqueued && <Badge size="sm" variant="info">已入队</Badge>}
        <span className="ml-auto flex items-center gap-1.5">
          {actions.canRegister && (
            actions.needsConfirm ? (
              <Button size="xs" variant="outline" disabled={busy} onClick={() => run(() => api.registerAssetCandidate(c.id, true))}>
                确认登记
              </Button>
            ) : (
              <Button size="xs" variant="outline" disabled={busy} onClick={() => run(() => api.registerAssetCandidate(c.id, false))}>
                登记
              </Button>
            )
          )}
          {actions.canDrop && (
            <Button size="xs" variant="ghost" disabled={busy} onClick={() => run(() => api.dropAssetCandidate(c.id))}>
              放弃
            </Button>
          )}
        </span>
      </div>
      {(c.reason || c.review_hits?.length) && (
        <p className="mt-1 text-[12px] leading-relaxed text-ink-2">
          {c.reason}
          {c.review_hits?.map((hit) => (
            <span key={hit.key + (hit.rule ?? '')} className="ml-2 text-warning">
              待确认：{hit.key}（{hit.rule}）
            </span>
          ))}
        </p>
      )}
      {error && <p className="mt-1 text-[12px] text-destructive">{error}</p>}
    </li>
  )
}

const rowButtonClass = 'flex w-full min-w-0 items-center gap-2 px-1 py-1.5 text-left transition-colors hover:bg-surface-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50'

interface DrawerTarget {
  asset: AssetMember | LibraryAsset
  children: LibraryAsset[]
}

export function Assets() {
  const members = useLoad(api.assetMembers, [])
  const candidates = useLoad(() => api.assetCandidates(''), [])
  const units = useLoad<{ units: AssetUnit[] }>(() => api.assetUnits(), [])
  const [chip, setChip] = useState<AssetLibraryChip>('all')
  const [expr, setExpr] = useState('')
  const [path, setPath] = useState('')
  const [kind, setKind] = useState<'assets' | 'traffic'>('assets')
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState('')
  const [selected, setSelected] = useState<DrawerTarget | null>(null)
  const [sources, setSources] = useState<AssetSourceRow[] | null>(null)
  const [sourceError, setSourceError] = useState('')
  const [newUnit, setNewUnit] = useState('')
  const [unitNote, setUnitNote] = useState('')
  const [rebuildNote, setRebuildNote] = useState('')
  const [rebuilding, setRebuilding] = useState(false)
  const [exporting, setExporting] = useState(false)
  const [exportNote, setExportNote] = useState('')

  const query = expr.trim()
  const search = useLoad<AssetSearchResponse | null>(async () => (query ? api.assetSearch(query) : null), [query])

  const coverage = members.data?.coverage ?? { tested: 0, untested: 0, outside: 0 }
  const groups = members.data?.groups ?? []
  const membersTruncated = members.data?.truncated ?? false
  const candidateRows = candidates.data?.candidates ?? []
  const unitRows = units.data?.units ?? []
  const visible = groupVisibleUnderChip(chip, groups)
  const meta: AssetMirrorMeta | undefined = query ? search.data?.meta : members.data?.meta
  const searching = query.length > 0
  const refresh = () => { members.reload(); candidates.reload(); if (query) search.reload() }

  async function openAsset(asset: AssetMember | LibraryAsset, children: LibraryAsset[]) {
    setSelected({ asset, children })
    setSources(null)
    setSourceError('')
    try {
      const detail = await api.assetDetail(asset.id)
      setSources(detail.sources)
    } catch (e) {
      // 失败与「无来源」是两件事：错误按错误显示，不冒充成「候选登记资产」。
      setSources([])
      setSourceError(e instanceof Error ? e.message : String(e))
    }
  }

  async function assignUnit(assetId: number, unitId: number) {
    try {
      await api.assetUnitAssign(assetId, unitId)
      setUnitNote('')
      members.reload()
      units.reload()
      setSelected((cur) => (cur && cur.asset.id === assetId
        ? { asset: { ...cur.asset, unit_id: unitId, unit: unitRows.find((u) => u.id === unitId)?.name }, children: cur.children }
        : cur))
    } catch (e) {
      setUnitNote(e instanceof Error ? e.message : String(e))
    }
  }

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
      members.reload()
    } catch (e) {
      setUnitNote(e instanceof Error ? e.message : String(e))
    }
  }

  async function rebuild() {
    setRebuilding(true)
    setRebuildNote('')
    try {
      const out = await api.assetRebuild()
      setRebuildNote(`重建完成：${out.facts} 条事实`)
      refresh()
    } catch (e) {
      setRebuildNote(e instanceof Error ? e.message : String(e))
    } finally {
      setRebuilding(false)
    }
  }

  async function exportJSONL() {
    setExporting(true)
    setExportNote('')
    try {
      const res = await fetch(api.assetExportUrl(query))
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

  async function runImport() {
    if (!path.trim()) {
      setNote('需要服务器上的文件路径')
      return
    }
    setBusy(true)
    setNote('')
    try {
      const res = kind === 'assets' ? await api.importAssets(path.trim()) : await api.importTraffic(path.trim())
      setNote(JSON.stringify(res))
      setPath('')
      refresh()
    } catch (e) {
      setNote(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  function memberGroupRow(group: AssetGroup) {
    const dot = coverageDot(group.asset.coverage)
    return (
      <li className="px-3 py-2.5">
        <button type="button" onClick={() => openAsset(group.asset, group.children)} className={rowButtonClass}>
          <Network className="h-3.5 w-3.5 shrink-0 text-ink-3" />
          <span className="zrcin-break font-mono text-[13px] font-medium leading-5 text-ink">
            {group.asset.label}
          </span>
          {dot && <span data-coverage={dot.tone} className={`text-eyebrow font-medium ${dot.tone === 'success' ? 'text-success' : 'text-warning'}`} title={dot.label}>{dot.label}</span>}
          {group.asset.unit && <Badge size="sm" variant="muted">{group.asset.unit}</Badge>}
          {group.asset.honeypot && (
            <span className="text-eyebrow font-medium text-warning" title={group.asset.honeypot.summary || '蜜罐特征命中（线索，不是结论）'}>
              蜜罐
            </span>
          )}
          <span className="zrcin-nums ml-auto shrink-0 font-mono text-[11px] text-ink-3">
            {group.children.length} 下级
          </span>
        </button>
        {group.children.length > 0 && (
          <div className="ml-4 mt-1 border-l border-hairline pl-3">
            {group.children.map((child) => (
              <button
                key={child.id}
                type="button"
                onClick={() => openAsset(child, [])}
                className={rowButtonClass}
              >
                <span className="min-w-0 truncate font-mono text-caption text-ink-2">{child.label}</span>
                {child.unit && <Badge size="sm" variant="muted">{child.unit}</Badge>}
                {child.honeypot && (
                  <span className="text-eyebrow font-medium text-warning" title="蜜罐特征命中（线索，不是结论）">蜜罐</span>
                )}
              </button>
            ))}
          </div>
        )}
      </li>
    )
  }

  return (
    <Page
      title="资产"
      meta={
        <>
          {!coverageIsEmpty(coverage) && (
            <span className="text-[11px] text-ink-3 zrcin-nums">{coverageMeta(coverage)}</span>
          )}
          <span className="text-[11px] text-ink-3 zrcin-nums">候选 {candidateRows.filter((c) => c.status !== 'dropped' && c.status !== 'registered').length}</span>
          {(meta?.skipped ?? 0) > 0 && (
            <span className="text-[11px] text-warning zrcin-nums" title="标题不可解析、未镜像进库的事实数（明细在实例日志）">
              未镜像 {meta!.skipped}
            </span>
          )}
          {(meta?.failed ?? 0) > 0 && (
            <span className="text-[11px] text-destructive zrcin-nums" title="镜像失败的事实数（磁盘、权限或并发写冲突；明细在实例日志，可用重建修复索引）">
              镜像失败 {meta!.failed}
            </span>
          )}
        </>
      }
      actions={
        <>
          <Button size="sm" variant="outline" onClick={refresh} disabled={members.loading || candidates.loading}>
            <RefreshCw className="h-3.5 w-3.5" /> 刷新
          </Button>
          <Button size="sm" variant="outline" onClick={() => void exportJSONL()} disabled={exporting} loading={exporting} loadingLabel="导出中…">
            <Download className="h-3.5 w-3.5" /> 导出
          </Button>
          <Button size="sm" variant="outline" onClick={() => void rebuild()} disabled={rebuilding} loading={rebuilding} loadingLabel="重建中…">
            重建
          </Button>
        </>
      }
    >
      <div className="grid grid-cols-1 items-start gap-4 xl:grid-cols-3">
        <div className="min-w-0 space-y-3 xl:col-span-2">
          {rebuildNote && <Callout tone={rebuildNote.startsWith('重建完成') ? 'success' : 'destructive'}>{rebuildNote}</Callout>}
          {exportNote && <Callout tone="destructive">{exportNote}</Callout>}

          <Field label="查询" hint={`查询语言，例如 type=="service" and port==443；留空看成员`}>
            <Input value={expr} onChange={(e) => setExpr(e.target.value)} placeholder='type=="service" and port==443'
              className="h-8 font-mono text-caption" spellCheck={false} autoComplete="off" />
          </Field>

          {!searching && (
            <div className="flex flex-wrap gap-1.5" role="group" aria-label="资产过滤">
              {ASSET_LIBRARY_CHIPS.map((entry) => (
                <Chip key={entry.id} active={chip === entry.id} onClick={() => setChip(entry.id)}>
                  {entry.label}
                </Chip>
              ))}
            </div>
          )}

          {(members.error || candidates.error) && (
            <Callout tone="destructive">
              {members.error || candidates.error}
              <Button size="xs" variant="outline" className="ml-2" onClick={() => { members.reload(); candidates.reload() }}>重试</Button>
            </Callout>
          )}
          {!searching && membersTruncated && (
            <Callout tone="warning">成员超过 500 条，只显示前 500 条；要看其余成员请用查询语言。</Callout>
          )}

          <Panel title={searching ? '查询结果' : '资产'} bodyClassName="p-0">
            {(members.loading || (searching && search.loading)) && (
              <div className="p-4"><SkeletonList count={4} /></div>
            )}
            {searching && search.error && (
              <div className="p-4"><Callout tone="destructive">{search.error}</Callout></div>
            )}
            {!searching && !members.loading && chip !== 'candidates' && groups.length === 0 && (
              <EmptyState icon={Boxes} title="还没有资产" description="还没有可解析的 host / service 事实。" />
            )}
            {!searching && chip === 'candidates' && candidateRows.length === 0 && !candidates.loading && (
              <EmptyState icon={Boxes} title="没有候选" description="现在还没有产生候选的来源；扫描结果的显式导入直接落事实，不经过候选。" />
            )}
            {!searching && chip !== 'candidates' && visible.length > 0 && (
              <ul role="list" className="divide-y divide-hairline" aria-label="资产">
                {visible.map((group) => <div key={group.asset.id}>{memberGroupRow(group)}</div>)}
              </ul>
            )}
            {!searching && chip === 'candidates' && candidateRows.length > 0 && (
              <ul role="list" className="divide-y divide-hairline" aria-label="候选">
                {candidateRows.map((c) => <div key={c.id}><CandidateRow c={c} onDone={refresh} /></div>)}
              </ul>
            )}
            {searching && search.data && search.data.items.length === 0 && !search.loading && (
              <EmptyState icon={Boxes} title="查询没有命中" description="换一个条件，或清空查询看成员。" />
            )}
            {searching && search.data && search.data.items.length > 0 && (
              <ul role="list" className="divide-y divide-hairline" aria-label="查询结果">
                {search.data.items.map((item) => (
                  <li key={item.id} className="px-3 py-2.5">
                    <button type="button" onClick={() => openAsset(item, [])} className={rowButtonClass}>
                      <span className="min-w-0 truncate font-mono text-[13px] font-medium text-ink">{item.label}</span>
                      <Badge size="sm" variant="muted">{typeLabel(item.type)}</Badge>
                      {item.unit && <Badge size="sm" variant="muted">{item.unit}</Badge>}
                      <span className="zrcin-nums ml-auto shrink-0 font-mono text-[11px] text-ink-3">
                        {item.last_seen.slice(0, 10)}
                      </span>
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </Panel>
        </div>

        <div className="min-w-0 space-y-3">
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

          <Panel title="导入" extra={<Badge size="sm" variant="muted">服务器文件</Badge>}>
            <div className="space-y-3">
              <div className="flex flex-wrap gap-1.5" role="group" aria-label="导入类型">
                <Chip active={kind === 'assets'} onClick={() => setKind('assets')}>扫描结果</Chip>
                <Chip active={kind === 'traffic'} onClick={() => setKind('traffic')}>HAR 流量</Chip>
              </div>
              <Field label="文件路径" hint={kind === 'assets' ? '相对案例目录，或绝对路径' : 'HAR 文件在服务器上的位置'}>
                <Input value={path} onChange={(e) => setPath(e.target.value)}
                  placeholder={kind === 'assets' ? 'cases/xxx/scan.jsonl' : 'C:\\caps\\site.har'}
                  className="h-8 font-mono text-[12px]" disabled={busy} autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} />
              </Field>
              <Button size="sm" onClick={runImport} loading={busy} loadingLabel="导入中…">
                <Download className="h-3.5 w-3.5" aria-hidden="true" /> 导入
              </Button>
              {note && (
                <pre role="status" className="zrcin-inset zrcin-break whitespace-pre-wrap rounded-lg p-2.5 font-mono text-[11px] leading-relaxed text-ink-2">
                  {note}
                </pre>
              )}
            </div>
          </Panel>
        </div>
      </div>

      <Sheet open={!!selected} onOpenChange={(open) => !open && setSelected(null)}>
        <SheetContent side="right" className="flex w-full flex-col gap-0 p-0 sm:max-w-3xl">
          {selected && (
            <>
              <SheetHeader className="border-b border-hairline p-4">
                <SheetTitle className="zrcin-break font-mono text-ui font-medium">{selected.asset.label}</SheetTitle>
                <div className="mt-1 flex flex-wrap items-center gap-2">
                  <Badge size="sm" variant="muted">{typeLabel(selected.asset.type)}</Badge>
                  <span className="font-mono text-meta text-ink-3">{selected.asset.key}</span>
                  <Select value={selected.asset.unit_id ? String(selected.asset.unit_id) : '0'} onValueChange={(v) => void assignUnit(selected.asset.id, Number(v))}>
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
                {selected.children.length > 0 && (
                  <Panel title="下级">
                    <ul role="list" className="divide-y divide-hairline">
                      {selected.children.map((child) => (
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
