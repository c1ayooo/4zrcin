import { useState } from 'react'
import { Boxes, Download, Network } from 'lucide-react'
import { Badge, Button, Callout, Chip, EmptyState, Field, Input, SkeletonList } from '@cyber/ui'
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
import type { AssetCandidate, AssetGroup } from '@/lib/types'

/**
 * 项目资产 tab 读资产库（4zassets）：按根资产分组、行首覆盖状态点、页头
 * meta「已测 N / 范围内 M」；候选行带登记/确认登记/放弃。导入面板照旧——
 * 操作员的显式导入不设候选，直接落事实。
 */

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

function assetGroupRow(group: AssetGroup) {
  const dot = coverageDot(group.asset.coverage)
  return (
    <li className="px-3 py-2.5">
      <div className="flex min-h-[24px] flex-wrap items-center gap-2">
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
      </div>
      {group.children.length > 0 && (
        <div className="mt-2 flex flex-wrap gap-1.5">
          {group.children.map((child) => (
            <span
              key={child.id}
              title={child.label}
              className="zrcin-inset flex max-w-full items-center gap-1.5 rounded px-1.5 py-1"
            >
              <span className="zrcin-nums shrink-0 font-mono text-[11px] font-medium text-ink-2">{child.label}</span>
              {child.honeypot && (
                <span className="text-eyebrow font-medium text-warning" title="蜜罐特征命中（线索，不是结论）">蜜罐</span>
              )}
            </span>
          ))}
        </div>
      )}
    </li>
  )
}

export function Assets() {
  const members = useLoad(api.assetMembers, [])
  const candidates = useLoad(() => api.assetCandidates(''), [])
  const [chip, setChip] = useState<AssetLibraryChip>('all')
  const [path, setPath] = useState('')
  const [kind, setKind] = useState<'assets' | 'traffic'>('assets')
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState('')

  const coverage = members.data?.coverage ?? { tested: 0, untested: 0, outside: 0 }
  const groups = members.data?.groups ?? []
  const membersTruncated = members.data?.truncated ?? false
  const candidateRows = candidates.data?.candidates ?? []
  const visible = groupVisibleUnderChip(chip, groups)
  const refresh = () => { members.reload(); candidates.reload() }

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

  return (
    <Page
      title="资产"
      meta={
        <>
          {!coverageIsEmpty(coverage) && (
            <span className="text-[11px] text-ink-3 zrcin-nums">{coverageMeta(coverage)}</span>
          )}
          <span className="text-[11px] text-ink-3 zrcin-nums">候选 {candidateRows.filter((c) => c.status !== 'dropped' && c.status !== 'registered').length}</span>
        </>
      }
      actions={
        <Button size="sm" variant="outline" onClick={refresh} disabled={members.loading || candidates.loading}>
          <Network className="h-3.5 w-3.5" /> 刷新
        </Button>
      }
    >
      <div className="grid grid-cols-1 items-start gap-4 xl:grid-cols-3">
        <div className="min-w-0 space-y-3 xl:col-span-2">
          <div className="flex flex-wrap gap-1.5" role="group" aria-label="资产过滤">
            {ASSET_LIBRARY_CHIPS.map((entry) => (
              <Chip key={entry.id} active={chip === entry.id} onClick={() => setChip(entry.id)}>
                {entry.label}
              </Chip>
            ))}
          </div>

          {(members.error || candidates.error) && (
            <Callout tone="destructive">
              {members.error || candidates.error}
              <Button size="xs" variant="outline" className="ml-2" onClick={() => { members.reload(); candidates.reload() }}>重试</Button>
            </Callout>
          )}
          {membersTruncated && (
            <Callout tone="warning">成员超过 500 条，只显示前 500 条；要看其余成员请用查询语言。</Callout>
          )}

          <Panel title="资产" bodyClassName="p-0">
            {members.loading && (
              <div className="p-4"><SkeletonList count={4} /></div>
            )}
            {!members.loading && chip !== 'candidates' && groups.length === 0 && (
              <EmptyState icon={Boxes} title="还没有资产" description="导入扫描结果（gogo / neutron JSONL），事实会镜像进资产库。" />
            )}
            {chip === 'candidates' && candidateRows.length === 0 && (
              <EmptyState icon={Boxes} title="没有候选" description="现在还没有产生候选的来源；扫描结果的显式导入直接落事实，不经过候选。" />
            )}
            {chip !== 'candidates' && visible.length > 0 && (
              <ul role="list" className="divide-y divide-hairline" aria-label="资产">
                {visible.map((group) => <div key={group.asset.id}>{assetGroupRow(group)}</div>)}
              </ul>
            )}
            {chip === 'candidates' && candidateRows.length > 0 && (
              <ul role="list" className="divide-y divide-hairline" aria-label="候选">
                {candidateRows.map((c) => <div key={c.id}><CandidateRow c={c} onDone={refresh} /></div>)}
              </ul>
            )}
          </Panel>
        </div>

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
    </Page>
  )
}
