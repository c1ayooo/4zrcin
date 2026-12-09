import { useEffect, useState, type ReactNode } from 'react'
import { Bug, Download, ExternalLink, Eye, ShieldCheck, Waypoints } from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  Chip,
  EmptyState,
  Input,
  ScrollArea,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  SheetTitle,
  SkeletonList,
  StatusIndicator,
} from '@cyber/ui'
import { cn } from '@cyber/theme'
import { MiniMarkdown } from '@/components/MiniMarkdown'
import { EvidencePreview } from '@/components/EvidencePreview'
import { DataError } from '@/components/DataError'
import { DetailSheet } from '@/components/DetailSheet'
import { Page, Panel } from '@/components/Page'
import { SearchField } from '@/components/SearchField'
import { api } from '@/lib/api'
import { vulnEvidencePreviewFile, type PreviewFile } from '@/lib/evidence-preview'
import {
  fmtTime,
  oneLine,
  severityBucket,
  severityDot,
  severityLabel,
  severityVariant,
  SEVERITY_TIERS,
  statusKind,
  statusLabel,
} from '@/lib/format'
import { useConsoleLocation, useDebounced, useLoad } from '@/lib/hooks'
import { navigate } from '@/lib/navigation'
import type { ProjectInfo, VulnEntry, VulnReview } from '@/lib/types'

/** Select sentinel: Radix forbids an empty value, "" means "no filter". */
const ALL_PROJECTS = '__all'

/**
 * Severity chips are a reading aid over the already-loaded page, not a second
 * query: the list endpoint already returns every row. There is no verification
 * status to filter on (a fact has no verdict state; independent reviews are
 * records), so the only state chip is withdrawal.
 */
const UNLABELLED = 'unlabelled'

/**
 * How long the page keeps refreshing after a review batch was queued. Reviews are
 * real model runs and take minutes; the server has no "how many are left" read,
 * so the page cannot know when the project is done — it refreshes for a bounded
 * window and then says so instead of guessing.
 */
const BATCH_POLL_MS = 20_000
const BATCH_POLL_LIMIT = 30

/**
 * The vulnerability library has one backing store (`data/vulns`, D34) and two
 * readers:
 *
 * - `/g/?view=vulns` — the instance library, filterable by project. The filter
 *   lives in the URL (`?project=<id>`) so it is linkable.
 * - `/p/<id>/?view=vulns` — the project page, which is the same library locked
 *   to that project. It is a filtered read, not a per-project copy: the library
 *   stays outside the project, so deleting the project leaves its entries in the
 *   global library as `orphaned`, visible only from the instance page.
 *
 * A row is a summary, not the whole conclusion. The list response already
 * carries the full doc (repro command, request/response packets), the evidence
 * copies and the latest verifier verdict, so the detail sheet needs no extra
 * request — "what the row says" and "what the detail says" can never disagree.
 * The open row is named in the URL (`?vuln=<library id>`): the view stays
 * linkable and headless verification can open one directly.
 */
export function Vulns({
  projects = [],
  lockedProject = '',
}: {
  projects?: ProjectInfo[]
  lockedProject?: string
}) {
  const locked = lockedProject !== ''
  const [q, setQ] = useState('')
  const query = useDebounced(q, 250)
  const [severity, setSeverity] = useState('')
  const location = useConsoleLocation()
  const params = new URLSearchParams(location.search)
  const project = params.get('project') ?? ''
  const scope = locked ? lockedProject : project
  const list = useLoad(
    () => api.vulns({ q: query, project: scope || undefined, limit: 200 }),
    [query, scope],
  )
  const rows = list.data?.vulns ?? []
  const total = list.data?.total ?? 0
  const matched = list.data?.matched ?? rows.length
  // 已载入的只有这一页（limit 200，且受搜索/项目筛选限制），所以页内计数不能冒充全库，
  // 也不能拿来判断「项目里还有没有该核验的」——批量复核是项目级的，见下面 verifyAll。
  // Severity is the only reading aid over one loaded page; the server still owns
  // the row order — nothing here re-sorts by level.
  const level = (v: VulnEntry) => severityBucket(v.severity)
  const visible = rows.filter(
    (v) => !severity || (severity === UNLABELLED ? !level(v) : level(v) === severity),
  )
  const severityCount = (value: string) =>
    rows.filter((v) => (value === UNLABELLED ? !level(v) : level(v) === value)).length
  // No row carries a level yet (nothing declared one, or the field is not in this
  // deployment): show no severity controls rather than four empty chips.
  const labelled = rows.some((v) => Boolean(v.severity))

  // 详情用库内 id 记录「打开的是哪一条」，再从最新的 rows 派生：批量/复核轮询刷新
  // 后，面板会自己换成新的复核结论，而不是停在打开那一刻的快照。
  const selectedId = params.get('vuln') ?? ''
  const selected = selectedId ? (rows.find((v) => v.id === selectedId) ?? null) : null

  // 证据副本点开走与「证据」页同一个预览面板：阅读不是下载，也不离开漏洞页。
  // 库内证据只有库内相对路径，没有 ledger 行，所以由路径构造预览来源。
  const [evidencePreview, setEvidencePreview] = useState<PreviewFile | null>(null)

  // 行内复核：点击只是排一次真实的复核 run（结论写成一条核验记录，不改事实），所以按 id
  // 记录请求在途/已接受；已接受的显示「已排队」。
  const [verifyRows, setVerifyRows] = useState<Record<string, 'busy' | 'queued'>>({})
  const [verifyError, setVerifyError] = useState('')
  // 头部「一键复核」只在列表收窄到一个项目时出现：批量接口是项目作用域的，
  // 实例级总库没有 /p/<id> 前缀。
  const [batchNote, setBatchNote] = useState('')
  const [batchBusy, setBatchBusy] = useState(false)
  const [batchActive, setBatchActive] = useState(false)

  // 复核的排队状态属于「当前选中的那个项目」：实例库切换项目筛选时，上一个项目的
  // 「已排入 N 条」提示与轮询不能跟着搬到下一个项目（批量接口是项目作用域的，
  // 提示留在页面上就等于说错了项目）。
  useEffect(() => {
    setBatchNote('')
    setBatchActive(false)
    setVerifyRows({})
    setVerifyError('')
  }, [scope])

  // 批量/单条复核跑的是真实的复核 run，一跑就是几分钟；期间每 20 秒重拉一次列表，
  // 让新的核验记录自己出现。**停轮判据不能看当前页**：这一页只有 200 条，而且被搜索与
  // 项目筛选收窄过，「页里没有可核验行」并不等于「项目里没有可核验行」，用它会正好在筛选
  // 藏掉可核验行时把刷新停掉。所以这里按时间封顶（30 × 20s = 10 分钟），到时停刷新并
  // 明说「还在后台跑，点刷新看」，不假装已经排完。
  useEffect(() => {
    if (!batchActive) return
    let polls = 0
    const timer = window.setInterval(() => {
      polls += 1
      if (polls > BATCH_POLL_LIMIT) {
        window.clearInterval(timer)
        setBatchActive(false)
        setBatchNote('已停止自动刷新：复核仍在后台跑，点「刷新」看最新状态')
        return
      }
      list.reload()
    }, BATCH_POLL_MS)
    return () => window.clearInterval(timer)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [batchActive, scope])

  async function verifyRow(v: VulnEntry) {
    const id = v.id
    if (verifyRows[id] || !v.project_id) return
    setVerifyError('')
    setVerifyRows((cur) => ({ ...cur, [id]: 'busy' }))
    try {
      await api.verifyFactInProject(v.project_id, v.source_id)
      setVerifyRows((cur) => ({ ...cur, [id]: 'queued' }))
      // The verifier run appends a review record when it finishes; poll while it
      // is outstanding instead of promising an immediate change.
      setBatchActive(true)
      list.reload()
    } catch (e) {
      setVerifyRows((cur) => {
        const next = { ...cur }
        delete next[id]
        return next
      })
      setVerifyError(`复核「${v.title}」失败：${e instanceof Error ? e.message : String(e)}`)
    }
  }

  async function verifyAll() {
    if (!scope || batchBusy) return
    setBatchBusy(true)
    setVerifyError('')
    setBatchNote('')
    try {
      // `queued` is the project-level truth: everything the review policy admits,
      // regardless of the search box and of how many rows this page loaded.
      const r = await api.verifyPendingFacts(scope)
      setBatchNote(
        r.queued > 0
          ? `已排入 ${r.queued} 条复核（${r.skipped} 条已在复核中）：按项目整体排入，不受当前搜索与已载入条数限制`
          : `没有排入新的复核（${r.skipped} 条已在复核中）`,
      )
      setBatchActive(r.queued > 0 || r.skipped > 0)
      list.reload()
    } catch (e) {
      setVerifyError(e instanceof Error ? e.message : String(e))
    } finally {
      setBatchBusy(false)
    }
  }

  /** 详情是 URL 的一部分：?vuln=<库内 id> 可分享、可被无头验证直接打开。 */
  function writeVulnParam(id: string) {
    const params = new URLSearchParams(window.location.search)
    // view 必须一起写：从全局 shell 刷新时才能落回漏洞库而不是态势页。
    params.set('view', 'vulns')
    if (id) params.set('vuln', id)
    else params.delete('vuln')
    navigate(`${window.location.pathname}?${params.toString()}`, true)
  }

  function openVuln(v: VulnEntry) {
    writeVulnParam(v.id)
  }

  function closeVuln() {
    writeVulnParam('')
  }

  // 搜索或刷新把打开的那条筛出结果时，Sheet 会自己关掉，但 URL 里还记着一个
  // 已经不存在的 id：复制出去的链接、刷新后的页面都会指向一条打不开的条目。
  // 列表已经给出结果（list.data）且找不到该 id 时，指针一起清掉。
  useEffect(() => {
    if (!selectedId || selected || !list.data) return
    closeVuln()
    // closeVuln 只是写 URL 参数，不依赖本次渲染的其它状态。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedId, selected, list.data])

  function pickProject(next: string) {
    if (locked) return
    // 换筛选后原来打开的那条可能不在结果里，指针不能留在 URL 上。
    const params = new URLSearchParams(window.location.search)
    params.set('view', 'vulns')
    params.delete('vuln')
    if (next) params.set('project', next)
    else params.delete('project')
    navigate(`${window.location.pathname}?${params.toString()}`, true)
  }

  const meta = locked ? (
    <span className="text-[11px] text-ink-3">已入库 <span className="font-mono zrcin-nums">{matched}</span> 条</span>
  ) : (
    <>
      <span className="text-[11px] text-ink-3">全库 <span className="font-mono zrcin-nums">{total}</span> 条</span>
      {matched !== total && (
        <>
          <span aria-hidden="true" className="text-[11px] text-ink-3/40">·</span>
          <span className="text-[11px] text-ink-3">筛选 <span className="font-mono zrcin-nums">{matched}</span> 条</span>
        </>
      )}
    </>
  )

  const canBatch = scope !== ''
  const hasHeaderActions = locked || canBatch

  return (
    <Page
      title={locked ? '漏洞' : '漏洞库'}
      meta={meta}
      actions={
        hasHeaderActions ? (
          <div className="flex flex-wrap items-center gap-2">
            {canBatch && (
              <Button
                size="sm"
                variant="default"
                onClick={() => void verifyAll()}
                disabled={batchBusy}
                title="把本项目所有未撤回结论排入核验——按项目整体，不受当前搜索与已载入条数限制；每条是一次真实的复核 run（消耗 token）"
              >
                <ShieldCheck className="h-3.5 w-3.5" />
                {batchBusy ? '排队中…' : '一键核验'}
              </Button>
            )}
            {locked && (
              <Button asChild size="sm" variant="outline">
                <a href={`/g/?view=vulns&project=${encodeURIComponent(lockedProject)}`}>
                  <ExternalLink className="h-3.5 w-3.5" /> 全局漏洞库
                </a>
              </Button>
            )}
          </div>
        ) : undefined
      }
    >
      {list.error && <DataError error={list.error} onRetry={list.reload} className="mb-3" />}
      {batchNote && <Callout tone="info" className="mb-3">{batchNote}</Callout>}
      {verifyError && <Callout tone="destructive" className="mb-3">{verifyError}</Callout>}

      {/* 筛选工具条：12px、控件 h-8，放不下就换行，绝不横向滚动。 */}
      <div className="mb-3 flex flex-wrap items-center gap-2">
        <SearchField
          className="min-w-[180px] sm:w-[240px]"
          search
          value={q}
          onChange={setQ}
          placeholder="搜索标题 / 摘要"
          ariaLabel="搜索漏洞"
        />
        {!locked && (
          <Select
            value={project || ALL_PROJECTS}
            onValueChange={(v) => pickProject(v === ALL_PROJECTS ? '' : v)}
          >
            <SelectTrigger className="h-8 w-[170px] text-[12px]" aria-label="按项目过滤">
              <SelectValue placeholder="全部项目" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={ALL_PROJECTS}>全部项目</SelectItem>
              {projects.map((p) => (
                <SelectItem key={p.id} value={p.id}>
                  {p.name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        )}
        {labelled && (
          <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label="按等级过滤">
            <span className="text-[11px] text-ink-3" title="等级 chip 的计数同样只统计已载入的这 N 条；行顺序由服务端决定，这里不重排">
              等级 · 已载入 {rows.length} 条内
            </span>
            <Chip active={severity === ''} onClick={() => setSeverity('')}>
              全部
            </Chip>
            {SEVERITY_TIERS.map((tier) => (
              <Chip
                key={tier}
                active={severity === tier}
                onClick={() => setSeverity(severity === tier ? '' : tier)}
                title={`按等级筛选已加载的 ${rows.length} 条（不改服务端顺序）`}
                className="gap-1.5"
              >
                <span className={`h-1.5 w-1.5 shrink-0 rounded-full ${severityDot(tier)}`} />
                {severityLabel(tier)}
                <span className="zrcin-nums font-mono text-[11px] opacity-70">{severityCount(tier)}</span>
              </Chip>
            ))}
            <Chip
              active={severity === UNLABELLED}
              onClick={() => setSeverity(severity === UNLABELLED ? '' : UNLABELLED)}
              title="还没有等级的事实：不是低危，只是没被判定过"
            >
              未标注
              <span className="zrcin-nums font-mono text-[11px] opacity-70">{severityCount(UNLABELLED)}</span>
            </Chip>
          </div>
        )}
        <span role="status" aria-live="polite" className="zrcin-nums ml-auto font-mono text-[11px] text-ink-3">
          显示 {visible.length} / {rows.length}
        </span>
      </div>

      <Panel
        title="漏洞条目"
        extra={
          <span className="zrcin-nums font-mono text-[11px] text-ink-3">
            共 {total} 条{matched !== total ? ` · 当前筛选 ${matched}` : ''}
          </span>
        }
        bodyClassName="p-0"
      >
        {list.loading && (
          <div className="p-4">
            <SkeletonList count={6} />
          </div>
        )}

        {!list.loading && rows.length === 0 && (
          <EmptyState
            icon={Bug}
            title={
              locked ? '本项目还没有入库漏洞' : project ? '这个项目没有入库漏洞' : '库里没有条目'
            }
            description={locked ? undefined : project ? '换一个项目或清空筛选。' : undefined}
          />
        )}

        {!list.loading && rows.length > 0 && visible.length === 0 && (
          <EmptyState
            compact
            icon={Bug}
            title="没有符合等级筛选的条目"
            action={
              <Button size="sm" variant="outline" onClick={() => setSeverity('')}>
                清除筛选
              </Button>
            }
          />
        )}

        {visible.length > 0 && (
          <ul role="list" className="divide-y divide-hairline" aria-label="漏洞条目">
            {visible.map((v, index) => {
              const active = v.id === selectedId
              return (
                <li
                  key={v.id}
                  onClick={() => openVuln(v)}
                  title="点击查看完整详情（摘要、复现、证据、核验记录）"
                  className={cn(
                    'group flex cursor-pointer items-start gap-3 px-2.5 py-2.5 transition-colors',
                    index >= 8 && '[contain-intrinsic-size:auto_5.5rem] [content-visibility:auto]',
                    active
                      ? 'bg-primary/[0.09] zrcin-selected'
                      : 'hover:bg-surface-2',
                  )}
                >
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                      <button
                        type="button"
                        aria-expanded={active}
                        onClick={(e) => {
                          e.stopPropagation()
                          openVuln(v)
                        }}
                        className="zrcin-break max-w-full rounded text-left text-[13px] font-medium leading-5 text-ink hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                      >
                        {v.title}
                      </button>
                      {v.withdrawn && (
                        <Badge size="sm" variant="warning" title="来源事实已被作者或操作员撤回：保留记录与证据，不作为结论">
                          已撤回
                        </Badge>
                      )}
                      {v.severity && (
                        <Badge
                          size="sm"
                          variant={severityVariant(v.severity)}
                          title="等级只用于筛读；列表顺序由服务端决定"
                        >
                          {severityLabel(v.severity)}
                        </Badge>
                      )}
                      {v.review?.verdict === 'needs_evidence' && <ReviewChip review={v.review} />}
                      {v.orphaned && (
                        <Badge
                          size="sm"
                          variant="warning"
                          title="来源项目已删除：条目保留在全局漏洞库，只能从实例页查看"
                        >
                          项目已删
                        </Badge>
                      )}
                      {!locked && v.project && (
                        <Badge size="sm" variant="muted">
                          {v.project}
                        </Badge>
                      )}
                    </div>

                    {v.summary && (
                      // 列表只负责扫读：摘要压成两行，完整内容在详情面板里。
                      <div className="zrcin-break mt-1 line-clamp-2 text-[12px] leading-relaxed text-ink-2">
                        {v.summary}
                      </div>
                    )}
                    {v.review && v.review.verdict !== 'pass' && (
                      // 不打开面板也能看到「为什么没过」，不留下只有「复核未通过」一个词。
                      <div className="zrcin-break mt-1 text-[12px] leading-relaxed text-warning">
                        复核未通过：{oneLine(v.review.notes, 80) || statusLabel(v.review.verdict)}
                      </div>
                    )}
                    {(v.evidence ?? []).length > 0 && (
                      // 列表只露前三个证据：一行一条结论，全部证据和文件路径在详情面板里。
                      // 点击是预览（与「证据」页一致），不是把原始字节丢给新标签页或下载。
                      <div className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1">
                        {v.evidence!.slice(0, 3).map((p) => (
                          <button
                            key={p}
                            type="button"
                            // 行本身可点开详情，证据按钮不能顺带触发它。
                            onClick={(e) => {
                              e.stopPropagation()
                              setEvidencePreview(vulnEvidencePreviewFile(p))
                            }}
                            title="预览证据（不离开漏洞页，不下载）"
                            className="flex min-w-0 items-center gap-1 rounded font-mono text-[11px] text-info hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                          >
                            <Eye className="h-3 w-3 shrink-0" />
                            <span className="truncate">{p.split('/').pop()}</span>
                          </button>
                        ))}
                        {v.evidence!.length > 3 && (
                          <span className="zrcin-nums text-[11px] text-ink-3">
                            还有 {v.evidence!.length - 3} 个（详情里看全部）
                          </span>
                        )}
                      </div>
                    )}
                    {(v.evidence_dropped ?? []).length > 0 && (
                      <div className="zrcin-nums mt-1 text-[11px] text-warning">
                        缺失证据 {v.evidence_dropped!.length} 个（项目删除时已不存在）
                      </div>
                    )}
                  </div>

                  <div className="flex shrink-0 flex-col items-end gap-1.5">
                    <span className="zrcin-nums whitespace-nowrap font-mono text-[11px] leading-4 text-ink-3">
                      {fmtTime(v.created_at)}
                    </span>
                    {!v.orphaned && !v.withdrawn && (
                      <Button
                        size="xs"
                        variant="outline"
                        disabled={verifyRows[v.id] !== undefined}
                        // 行本身可点开详情，行内动作不能顺带触发它。
                        onClick={(e) => {
                          e.stopPropagation()
                          void verifyRow(v)
                        }}
                        title="排一次核验 run：真实模型运行，结论作为一条核验记录追加，不改事实"
                      >
                        <ShieldCheck className="h-3 w-3" />
                        {verifyRows[v.id] === 'queued'
                          ? '已排队'
                          : verifyRows[v.id] === 'busy'
                            ? '排队中…'
                            : '核验'}
                      </Button>
                    )}
                  </div>
                </li>
              )
            })}
          </ul>
        )}
      </Panel>

      <VulnSheet
        vuln={selected}
        verifyState={selected ? verifyRows[selected.id] : undefined}
        verifyError={verifyError}
        onOpenChange={(open) => {
          if (!open) closeVuln()
        }}
        onVerify={() => {
          if (selected) void verifyRow(selected)
        }}
        onPreviewEvidence={(path) => setEvidencePreview(vulnEvidencePreviewFile(path))}
        onVectorSaved={(saved) => {
          // 保存后的整条条目（规范化向量、分数、等级）替换列表里的那一份，
          // 详情与列表看到的就是落库的。
          if (list.data) {
            list.setData({ ...list.data, vulns: list.data.vulns.map((v) => (v.id === saved.id ? saved : v)) })
          }
        }}
      />
      {/* 预览叠在详情之上：关闭预览仍回到同一条漏洞，不读写 ?vuln=。 */}
      <EvidencePreview
        file={evidencePreview}
        onOpenChange={(open) => {
          if (!open) setEvidencePreview(null)
        }}
      />
    </Page>
  )
}

/**
 * 列表行里只给「核验过但没通过（缺证据）」补一个小标：pass/reject 已经写在
 * 详情里的核验记录列表中，行上不再重复状态结论。
 */
function ReviewChip({ review }: { review: VulnReview }) {
  return (
    <Badge
      size="sm"
      variant="warning"
      title={oneLine(review.notes, 160) || statusLabel(review.verdict)}
    >
      复核未通过
    </Badge>
  )
}

/**
 * 一条漏洞的完整详情。面板数据全部来自列表响应本身（list endpoint 已带全量
 * doc/summary），打开不额外发请求，也就不会出现列表与详情两个版本。
 *
 * 阅读顺序：标题 + 状态 → 元信息（mono，两列）→ 复核结果 → 摘要 → 详情/复现
 * （MiniMarkdown）→ 证据（每行 mono + 预览 + 下载）→ 底部动作。分区之间用
 * hairline + 16px，分区内部 8–12px。
 */
function VulnSheet({
  vuln,
  verifyState,
  verifyError,
  onOpenChange,
  onVerify,
  onPreviewEvidence,
  onVectorSaved,
}: {
  vuln: VulnEntry | null
  verifyState?: 'busy' | 'queued'
  verifyError: string
  onOpenChange: (open: boolean) => void
  onVerify: () => void
  onPreviewEvidence: (path: string) => void
  onVectorSaved: (entry: VulnEntry) => void
}) {
  const review = vuln?.review
  const evidence = vuln?.evidence ?? []
  const dropped = vuln?.evidence_dropped ?? []
  // 评分由操作员填写：失焦或回车才保存——向量长、度量名大小写敏感，防抖
  // 会在输入半截时就发出 400；显式保存让错误只出现在输入完成后。非法向量
  // 的原因显示在输入框旁，输入原样保留，不静默清空。
  const [vectorDraft, setVectorDraft] = useState(vuln?.cvss_vector ?? '')
  const [vectorBusy, setVectorBusy] = useState(false)
  const [vectorError, setVectorError] = useState('')
  // 项目还在才给事实图链接：orphaned 条目背后没有项目页可打开。图里的节点 id
  // 带类型前缀（f:<事实 id>），hash 必须照它的选法写，否则打开后不会选中。
  const graphHref =
    vuln && vuln.project_id && !vuln.orphaned
      ? `/p/${encodeURIComponent(vuln.project_id)}/?view=graph#${encodeURIComponent(
          `f:${vuln.source_id}`,
        )}`
      : ''
  const verifyEligible =
    !!vuln && vuln.project_id !== '' && !vuln.orphaned && !vuln.withdrawn
  const showActions = verifyEligible || graphHref !== '' || verifyError !== ''

  // 打开另一条时输入跟着那一条走；服务端返回的规范化向量回填输入框，操作员
  // 看到的就是落库的那份。
  useEffect(() => {
    setVectorDraft(vuln?.cvss_vector ?? '')
    setVectorError('')
  }, [vuln?.id, vuln?.cvss_vector])

  async function saveVector() {
    if (!vuln || vectorBusy) return
    if (vectorDraft === (vuln.cvss_vector ?? '')) return
    setVectorBusy(true)
    setVectorError('')
    try {
      const saved = await api.vulnSetVector(vuln.id, vectorDraft)
      onVectorSaved(saved)
      setVectorDraft(saved.cvss_vector ?? '')
    } catch (e) {
      setVectorError(e instanceof Error ? e.message : String(e))
    } finally {
      setVectorBusy(false)
    }
  }

  return (
    <DetailSheet
      open={!!vuln}
      onOpenChange={onOpenChange}
      header={vuln && (
        <>
          <div className="zrcin-eyebrow">漏洞详情</div>
          <SheetTitle className="zrcin-break text-h3 leading-6 text-ink">{vuln.title}</SheetTitle>
              <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                {vuln.withdrawn && (
                  <Badge size="sm" variant="warning" title="来源事实已被作者或操作员撤回：保留记录与证据，不作为结论">
                    已撤回
                  </Badge>
                )}
                {vuln.severity && (
                  <Badge size="sm" variant={severityVariant(vuln.severity)}>
                    {severityLabel(vuln.severity)}
                  </Badge>
                )}
                {vuln.review?.verdict === 'needs_evidence' && <ReviewChip review={vuln.review} />}
                {vuln.orphaned && (
                  <Badge
                    size="sm"
                    variant="warning"
                    title="来源项目已删除：条目保留在全局漏洞库，只能从实例页查看"
                  >
                    项目已删
                  </Badge>
                )}
                {vuln.project && (
                  <Badge size="sm" variant="muted">
                    {vuln.project}
                  </Badge>
                )}
              </div>
              <div className="zrcin-break flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[11px] leading-4 text-ink-3">
                <span>id {vuln.id}</span>
                <span className="zrcin-nums">入库 {fmtTime(vuln.created_at)}</span>
                <span className="zrcin-nums">更新 {fmtTime(vuln.updated_at)}</span>
              </div>
        </>
      )}
    >
      {vuln && (
        <>

            {/* Radix 的 ScrollArea 用 table 布局撑宽水平滚动；这里只有纵向滚动，
                长路径/长命令行不该把内容顶成一条 15k 宽的窄条，按块级排版。 */}
            <ScrollArea className="min-h-0 flex-1 [&_[data-radix-scroll-area-viewport]>div]:!block">
              <div className="min-w-0 space-y-4 px-5 py-4">
                <section className="space-y-2">
                  <h3 className="zrcin-section-title">元信息</h3>
                  <dl className="grid grid-cols-1 gap-x-4 gap-y-2.5 rounded-lg border border-hairline bg-surface-2/40 p-3 sm:grid-cols-2">
                    <MetaItem label="来源事实 id" mono>
                      {vuln.source_id || '—'}
                    </MetaItem>
                    <MetaItem label="意图" mono={!vuln.intent} title={vuln.intent_id}>
                      {vuln.intent || vuln.intent_id || '—'}
                    </MetaItem>
                    <MetaItem label="置信度">{vuln.declared_confidence || '—'}</MetaItem>
                    <MetaItem
                      label="等级"
                      title="事实上的展示标签（严重/高/中/低），与模板等级是两套；空表示还没判定过，不是低危。"
                    >
                      {vuln.severity ? severityLabel(vuln.severity) : '未标注'}
                    </MetaItem>
                    <MetaItem
                      label="证明方式"
                      title="dynamic＝有真实运行回显（动态验证）；static＝仅静态推断。旧数据缺该字段时按事实默认 dynamic 显示，与事实图一致。"
                    >
                      {`proof:${vuln.proof ?? 'dynamic'}`}
                    </MetaItem>
                  </dl>
                </section>

                <section className="space-y-2">
                  <h3 className="zrcin-section-title">评分</h3>
                  <div className="flex items-center gap-2">
                    <Input
                      value={vectorDraft}
                      onChange={(ev) => setVectorDraft(ev.target.value)}
                      onBlur={() => void saveVector()}
                      onKeyDown={(ev) => {
                        if (ev.key === 'Enter') void saveVector()
                      }}
                      disabled={vectorBusy}
                      placeholder="CVSS:4.0/AV:N/…"
                      aria-label="CVSS 向量"
                      className="zrcin-mono min-w-0 flex-1"
                    />
                    {(vuln.cvss_score ?? 0) > 0 && (
                      <span className="zrcin-nums shrink-0 font-mono text-ui text-ink" title="CVSS 分数">
                        {vuln.cvss_score?.toFixed(1)}
                      </span>
                    )}
                    {vuln.cvss_rating && (
                      <Badge size="sm" variant={severityVariant(vuln.cvss_rating)}>
                        {severityLabel(vuln.cvss_rating)}
                      </Badge>
                    )}
                  </div>
                  {vectorError && (
                    <p role="alert" className="zrcin-break text-caption text-destructive">
                      {vectorError}
                    </p>
                  )}
                </section>

                <section
                  className={cn(
                    'space-y-2 rounded-lg border p-3',
                    review && review.verdict !== 'pass'
                      ? 'border-warning/35 bg-warning/[0.05]'
                      : 'border-hairline bg-surface-2/40',
                  )}
                >
                  <div className="flex flex-wrap items-center gap-2">
                    <h3 className="zrcin-section-title">核验记录</h3>
                    {review && (
                      <StatusIndicator
                        compact
                        status={statusKind(review.verdict)}
                        label={statusLabel(review.verdict)}
                      />
                    )}
                    {review && (
                      <span className="zrcin-nums ml-auto font-mono text-[11px] text-ink-3">
                        {fmtTime(review.created_at)}
                      </span>
                    )}
                  </div>
                  {review ? (
                    <>
                      {review.verifier_run && (
                        <div className="zrcin-break font-mono text-[11px] text-ink-3">
                          复核 run {review.verifier_run}
                        </div>
                      )}
                      {review.notes ? (
                        <MiniMarkdown text={review.notes} />
                      ) : (
                        <p className="text-[12px] leading-relaxed text-ink-2">
                          这次复核没有留下文字理由。
                        </p>
                      )}
                    </>
                  ) : (
                    <p className="zrcin-break text-[12px] leading-relaxed text-ink-2">
                      还没有核验记录。核验会排一次真实的 verifier run（消耗 token）：结论作为一条只读记录追加，事实行本身不变；人工按钮不会代替它。
                    </p>
                  )}
                </section>

                <section className="space-y-2 border-t border-hairline pt-4">
                  <h3 className="zrcin-section-title">摘要</h3>
                  {vuln.summary ? (
                    <p className="zrcin-break whitespace-pre-wrap text-[13px] leading-relaxed text-ink-2">
                      {vuln.summary}
                    </p>
                  ) : (
                    <p className="text-[12px] text-ink-3">这条结论没有摘要。</p>
                  )}
                </section>

                <section className="space-y-2 border-t border-hairline pt-4">
                  <h3 className="zrcin-section-title">详情 / 复现</h3>
                  {vuln.doc ? (
                    <div className="zrcin-inset rounded-lg p-3">
                      <MiniMarkdown text={vuln.doc} />
                    </div>
                  ) : (
                    <p className="text-[12px] leading-relaxed text-ink-3">
                      这条结论没有写入详情（doc 为空）——复现命令和请求/响应包都该在这里。
                    </p>
                  )}
                </section>

                <section className="space-y-2 border-t border-hairline pt-4">
                  <div className="flex items-center gap-2">
                    <h3 className="zrcin-section-title">证据</h3>
                    <span className="zrcin-nums font-mono text-[11px] text-ink-3">{evidence.length}</span>
                  </div>
                  {evidence.length === 0 && (
                    <p className="text-[12px] leading-relaxed text-ink-3">
                      没有证据副本；结论是否可信以复核结论为准。
                    </p>
                  )}
                  {evidence.length > 0 && (
                    <div className="space-y-1.5">
                      {evidence.map((p) => (
                        <div
                          key={p}
                          className="flex items-center gap-1.5 rounded-lg border border-hairline bg-surface-2/40 p-1 pl-2 transition-colors hover:border-ink-3/30"
                        >
                          <button
                            type="button"
                            onClick={() => onPreviewEvidence(p)}
                            title="预览证据（不离开漏洞页，不下载）"
                            className="zrcin-break flex min-w-0 flex-1 items-center gap-1.5 rounded py-1 text-left font-mono text-[11px] leading-4 text-info hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                          >
                            <Eye className="h-3.5 w-3.5 shrink-0" />
                            <span className="min-w-0 truncate">{p}</span>
                          </button>
                          <a
                            href={api.vulnEvidenceDownloadURL(p)}
                            download={p.split('/').pop() || undefined}
                            title="下载证据原件（显式保存）"
                            aria-label={`下载 ${p}`}
                            className="shrink-0 rounded-md p-1.5 text-ink-3 transition-colors hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                          >
                            <Download className="h-3.5 w-3.5" />
                          </a>
                        </div>
                      ))}
                    </div>
                  )}
                  {dropped.length > 0 && (
                    <Callout tone="warning">
                      <span className="zrcin-break">
                        缺失证据 {dropped.length} 个（项目删除时已不存在）：{dropped.join('、')}
                      </span>
                    </Callout>
                  )}
                </section>
              </div>
            </ScrollArea>

            {showActions && (
              <div className="shrink-0 space-y-2 border-t border-hairline px-5 py-3">
                <div className="flex flex-wrap items-center gap-2">
                  {verifyEligible && (
                    <Button
                      size="sm"
                      variant="soft"
                      disabled={verifyState !== undefined}
                      onClick={onVerify}
                      title="排一次核验 run：真实模型运行，结论作为一条核验记录追加，不改事实"
                    >
                      <ShieldCheck className="h-3.5 w-3.5" />
                      {verifyState === 'queued'
                        ? '已排队'
                        : verifyState === 'busy'
                          ? '排队中…'
                          : '核验'}
                    </Button>
                  )}
                  {graphHref !== '' && (
                    <Button asChild size="sm" variant="outline">
                      <a href={graphHref} title="在项目图谱中定位来源事实">
                        <Waypoints className="h-3.5 w-3.5" /> 在事实图中查看
                      </a>
                    </Button>
                  )}
                </div>
                {verifyEligible && (
                  <p className="text-[11px] leading-relaxed text-ink-3">
                    核验是真实模型 run（消耗 token）：跑完后判定、理由和复核 run id 会写进上面的核验记录；事实行本身不变。
                  </p>
                )}
                {verifyError && <Callout tone="destructive">{verifyError}</Callout>}
              </div>
            )}
          </>
        )}
    </DetailSheet>
  )
}

/** 详情面板里的一格元信息（dl > div > dt/dd，HTML5 允许这种包法）。 */
function MetaItem({
  label,
  mono,
  title,
  children,
}: {
  label: string
  mono?: boolean
  title?: string
  children: ReactNode
}) {
  return (
    <div className="min-w-0" title={title}>
      <dt className="text-[11px] font-medium leading-4 text-ink-3">{label}</dt>
      <dd
        className={cn(
          'zrcin-break mt-1 text-[12px] leading-5 text-ink-2',
          mono && 'font-mono text-[11px]',
        )}
      >
        {children}
      </dd>
    </div>
  )
}
