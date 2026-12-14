import { useContext, useEffect, useRef, useState } from 'react'
import { ArrowUpRight, Bot, CheckCircle2, Download, FileText, Plus, Send, XCircle } from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  EmptyState,
  Popover,
  PopoverContent,
  PopoverTrigger,
  ScrollArea,
  SheetTitle,
  SkeletonList,
  StatusIndicator,
  Switch,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
} from '@cyber/ui'
import { cn } from '@cyber/theme'
import { DetailSection, VulnProfileSections } from '@/components/VulnSections'
import { DetailSheet } from '@/components/DetailSheet'
import { EvidencePreview } from '@/components/EvidencePreview'
import { MiniMarkdown } from '@/components/MiniMarkdown'
import { ReportAgentPanel } from '@/components/ReportAgentPanel'
import { ReportStructureCard } from '@/components/ReportStructureCard'
import { Page, Panel, ProjectChromeContext } from '@/components/Page'
import { ApiError, api, projectID } from '@/lib/api'
import { reportEvidencePreviewFile, type PreviewFile } from '@/lib/evidence-preview'
import { fmtDate, fmtInt, fmtTime, severityDot, severityLabel, severityVariant, statusKind, statusLabel } from '@/lib/format'
import { useLoad, usePoll, useConsoleLocation } from '@/lib/hooks'
import { navigate } from '@/lib/navigation'
import { evidenceProblems, factHref, precheckVerdict, unreportedView, withReportParam } from '@/lib/report-trace'
import type { EvidenceProblemView } from '@/lib/report-trace'
import { useSessionState } from '@/lib/session-state'
import type { ReportCheck, ReportFinding, ReportMeta, ReportPrecheck, ReviewRecord, VulnEntry } from '@/lib/types'

/**
 * Reports are a real executor run: a precheck first counts what would land and
 * whether the evidence behind it is intact. A report is legal either way (D100);
 * the precheck is advisory and the evidence problems are the blocking part.
 *
 * The page is one list. A row reads like a line of contents: the report's
 * title (Meta.Title, composed for display on reports written before the field
 * existed), then one meta line — id, conclusion count split by severity where
 * the report recorded it, the validation outcome as one clickable sentence,
 * time and the downloads. The single primary action is "生成报告"; the precheck
 * is one header counter whose popover carries the detail.
 *
 * The preview rebuilds the deliverable as a readable document: 概况 (the
 * severity tally), then each finding as a block — the ten-section write-up
 * when the row carries one, the four-section layout for older rows — with
 * requests as language-labelled code blocks and every evidence citation
 * opening the shared EvidencePreview. Checks live on their own tab. It never
 * grades, ranks or invents a missing value.
 *
 * One open preview is a record too (`?report=<id>`), so the trace's way back
 * lands on the report the operator was reading, not on the bare list.
 */

/** The preview's two panes: the rebuilt document and the validation detail. */
type ReportTab = 'body' | 'checks'

export function Reports({
  onOpenFact,
}: {
  /** Open one fact's claim/review/evidence panel (the trace's second hop). */
  onOpenFact?: (factID: string) => void
} = {}) {
  const chrome = useContext(ProjectChromeContext)
  // 旧报告没有 Meta.Title 时在界面拼显示标题；项目名与页头眉题同源，不另发请求。
  const projectName = chrome?.projectName || undefined
  const list = usePoll(api.reports, 4000)
  const progress = usePoll(api.reportPrecheck, 4000)
  const runs = usePoll(api.runs, 4000)
  const [pendingReport, setPendingReport] = useSessionState('report.pending.v2', '')
  const [failure, setFailure] = useState('')
  const reportRuns = (runs.data ?? []).filter(r => r.purpose === 'report')
  const trackedRun = pendingReport ? reportRuns.find(r => r.id === pendingReport) : undefined
  const completed = pendingReport ? (list.data ?? []).find(r => r.run_id === pendingReport && r.status !== 'draft') : undefined
  const generating = progress.data?.running || (list.data ?? []).some(r => r.status === 'draft') || reportRuns.some(r => r.status === 'running')
  useEffect(() => {
    if (!pendingReport) return
    if (completed || trackedRun?.status === 'failed' || trackedRun?.status === 'canceled') {
      setPendingReport('')
      list.reload()
      if (trackedRun?.status === 'failed' || trackedRun?.status === 'canceled') {
        setFailure('报告生成失败，请查看运行记录中的失败原因，修复后重新生成。')
      } else if (completed) {
        // A produced report is not the same as a deliverable one: only `ready`
        // has a body to view or download. Say which state it landed in instead
        // of calling every non-ready outcome a generation failure.
        setNote(
          completed.status === 'ready'
            ? '报告已生成，正文已在左侧打开；可下载或查看校验结果。'
            : `报告已产出（${statusLabel(completed.status)}），正文不对外提供；下方报告行可看状态与校验结果。`,
        )
        // 不跳会话：就地打开刚写完的那份报告预览，让人立刻看到结果。
        if (completed.status === 'ready') showReport(completed.id)
      }
    }
  }, [pendingReport, completed, trackedRun])
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState('')
  // 生成前的写侧要求：随 createReport 提交并落进 report.json 留痕；不是事实来源，
  // 不改可写结论与校验。输入在生成期间锁定，避免让人以为能中途插话。
  const [instructions, setInstructions] = useState('')
  // 自动报告是项目清单里的开关，不是通知通道的配置。null = 还没读到：开关锁住
  // 并说出读失败，不用「关闭」冒充一个没读到的值。
  const [autoReport, setAutoReport] = useState<boolean | null>(null)
  const [autoBusy, setAutoBusy] = useState(false)
  const [autoError, setAutoError] = useState('')
  useEffect(() => {
    let live = true
    api.reportSettings()
      .then((s) => { if (live) setAutoReport(s.auto_report) })
      .catch((e) => { if (live) setAutoError(`读取自动报告开关失败：${e instanceof Error ? e.message : String(e)}`) })
    return () => { live = false }
  }, [])
  /** 翻转自动报告开关。只影响之后的触发点（下一次漏洞入库 / 目标达成），
   *  已经排队的运行不受影响。 */
  async function toggleAutoReport(on: boolean) {
    setAutoBusy(true)
    setAutoError('')
    try {
      const s = await api.setReportSettings(on)
      setAutoReport(s.auto_report)
    } catch (e) {
      setAutoError(`保存失败：${e instanceof Error ? e.message : String(e)}`)
    } finally {
      setAutoBusy(false)
    }
  }
  // 右侧 Agent 面板：生成时自动展开，可手动收起。runID 决定订阅哪条事件流。
  const [agentOpen, setAgentOpen] = useState(false)
  const location = useConsoleLocation()
  // The reason a precheck read failed. Kept apart from the generic poll error:
  // this one stops generation until the operator chooses retry or proceed.
  const [precheckIssue, setPrecheckIssue] = useState('')
  // Generation-time evidence problems: the same verification the report itself
  // runs, shown before a run is queued so a missing original or altered digest
  // names its evidence id and facts first.
  const [evidenceIssue, setEvidenceIssue] = useState<EvidenceProblemView[]>([])
  const queueLock = useRef(false)
  // Which pane the open preview shows. Not URL state: the record is the report
  // id; the tab is view state and resets when another report opens.
  const [sheetTab, setSheetTab] = useState<ReportTab>('body')

  /** Queue the actual report run (the "生成报告" path, and "仍然生成").
   *  push=true 时走自动入口，落盘后发布到开启自动报告的 IM 通道。 */
  async function queueReport(push = false) {
    if (queueLock.current) return
    queueLock.current = true
    setBusy(true)
    setNote('')
    setFailure('')
    try {
      const { run_id } = await api.createReport(push, instructions)
      setNote(push
        ? '已排入生成队列：报告写完后会发布到能接收报告的通知通道（如飞书知识库）。'
        : '已排入生成队列：一次独立的报告撰写运行（不占用commander/executor），写完才出现在列表里。')
      setPendingReport(run_id)
      setAgentOpen(true)
      list.reload()
      progress.reload()
      runs.reload()
    } catch (e) {
      setFailure(`提交失败：${e instanceof Error ? e.message : String(e)}。请检查连接后重试。`)
    } finally {
      queueLock.current = false
      setBusy(false)
    }
  }

  async function generate() {
    if (busy || generating || pendingReport) return
    setBusy(true)
    setNote('')
    setPrecheckIssue('')
    setEvidenceIssue([])
    try {
      let precheck: ReportPrecheck | undefined
      let readError = ''
      try {
        // The generation path asks for the full check; the 4 s poll above stays
        // on the light count so a large evidence set is not re-hashed forever.
        precheck = await api.reportPrecheckEvidence()
      } catch (e) {
        readError = e instanceof Error ? e.message : String(e)
      }
      // Three states, not two: 预检不可用 must be shown and decided by the
      // operator. Generating on a failed read would hide the very check that
      // says which conclusions cannot land (and which facts no report cites).
      const verdict = precheckVerdict(precheck, readError)
      if (verdict.kind === 'unavailable') {
        setPrecheckIssue(verdict.reason)
        return
      }
      if (verdict.kind === 'loading') {
        setPrecheckIssue('预检没有返回结果')
        return
      }
      if (verdict.kind === 'running') {
        setNote('报告正在生成，将自动更新列表。')
        progress.reload()
        return
      }
      // Evidence problems are blocking facts about the deliverable, not advice:
      // the final generation would refuse for the same reason, so stop here and
      // name the evidence and the conclusions it supports.
      const problems = evidenceProblems(verdict.precheck)
      if (problems.length > 0) {
        setEvidenceIssue(problems)
        return
      }
      await queueReport()
    } finally {
      queueLock.current = false
      setBusy(false)
    }
  }

  const rows = list.data ?? []
  // The open preview is a record (`?report=`), not local state: Back from a
  // finding's fact has to land on the same report, and a copied URL has to open
  // it. An id the current read does not know is reported, never swapped for the
  // first row.
  const openedID = new URLSearchParams(location.search).get('report') ?? ''
  const opened = openedID ? rows.find((row) => row.id === openedID) : undefined
  const openedMissing =
    Boolean(openedID) && !opened && !list.loading && !list.error
  // The polled precheck is the page's read of the same answer the generate path
  // asks for: one verdict type, so the header counter and the button cannot disagree.
  const verdict = precheckVerdict(progress.data, progress.error)
  const unreported = unreportedView(progress.data)

  /** Open/close one preview without leaving the view (`report` record param). */
  function showReport(id: string | null, replace = false, tab: ReportTab = 'body') {
    setSheetTab(tab)
    const next = withReportParam(window.location.search, id)
    navigate(`${window.location.pathname}${next}`, replace)
  }

  return (
    <Page
      title="报告"
      className="@container"
      meta={
        <PrecheckMeta
          verdict={verdict}
          unreported={unreported}
          onRetry={() => progress.reload()}
          onOpenFact={onOpenFact}
        />
      }
      actions={
        <>
          <Button size="sm" variant="outline" onClick={() => queueReport(true)} disabled={busy || !!generating || !!pendingReport}>
            <Send className="h-3.5 w-3.5" /> 生成并推送
          </Button>
          <Button size="sm" onClick={generate} disabled={busy || !!generating || !!pendingReport}>
            <Plus className="h-3.5 w-3.5" /> {busy ? '提交中…' : generating ? '生成中…' : pendingReport ? '已排队' : rows.length > 0 ? '重新生成报告' : '生成报告'}
          </Button>
        </>
      }
    >
      {/* 两栏：左侧预检/列表/体例，右侧报告 Agent 的实时过程。生成不再跳会话。 */}
      <div className="flex min-h-0 flex-col gap-3 @3xl:flex-row @3xl:gap-4">
      <div className="min-w-0 flex-1 space-y-3">
      {(generating || pendingReport) && (
        <Callout className="mb-3">
          <span role="status">{generating ? '报告生成中，右侧显示撰写过程；完成后正文会在这里自动打开。' : '已排队，正在等待报告运行。'}</span>
        </Callout>
      )}
      {pendingReport && !generating && progress.data && !progress.error && !runs.error && !list.error && (
        <p className="mb-3 text-caption leading-relaxed text-ink-2">
          若等待没有进展，可先查看运行记录。
          <Button size="xs" variant="ghost" onClick={() => { setPendingReport(''); setNote('已结束等待；如需重新生成，请先核对运行记录。') }}>
            已核对，结束等待
          </Button>
        </p>
      )}
      {failure && <Callout tone="destructive" className="mb-3">{failure}</Callout>}
      {(list.error || progress.error || runs.error) && (
        <Callout tone="warning" className="mb-3">
          状态更新失败，当前显示上次读取的数据。
          <Button size="xs" variant="outline" disabled={list.refreshing || progress.refreshing || runs.refreshing} onClick={() => { list.reload(); progress.reload(); runs.reload() }}>
            重试更新
          </Button>
        </Callout>
      )}
      {note && <Callout tone="info" className="mb-3">{note}</Callout>}

      {/* 生成设置一张卡：先决定「要不要自动写」，再写本次的要求。
          自动出稿是项目级开关（清单字段），通知通道只提供目的地与级别门槛；
          生成前的附加要求是写侧偏好，原样留痕进 report.json。生成中锁定输入，
          不明示可中途插话——报告运行没有注入通道，点了也不会生效。 */}
      <div className="rounded-lg border border-hairline bg-surface-2/30 px-3 py-2.5">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
          <label htmlFor="report-auto" className="flex items-center gap-2 text-ui text-ink-2">
            <Switch
              id="report-auto"
              checked={autoReport === true}
              disabled={autoReport === null || autoBusy}
              onCheckedChange={(on) => void toggleAutoReport(on)}
              aria-label="自动生成报告"
            />
            自动生成报告
          </label>
          <span className="text-meta text-ink-3">
            {autoReport === null && !autoError
              ? '读取中…'
              : '漏洞入库（达到通知通道的级别门槛）与目标达成时自己出稿并推送；关闭时只手动生成。'}
          </span>
        </div>
        {autoError && <p role="alert" className="mt-1 text-caption text-destructive">{autoError}</p>}
        <div className="mt-2.5 border-t border-hairline pt-2.5">
          <label htmlFor="report-instructions" className="zrcin-eyebrow block text-ink-3">
            给报告 Agent 的要求（生成前填写）
          </label>
          <textarea
            id="report-instructions"
            value={instructions}
            disabled={busy || !!generating || !!pendingReport}
            maxLength={4000}
            rows={2}
            placeholder="例如：复现步骤按时间排序；把凭据类结论放在正文最前。只调整写法与侧重，不改变可写事实与校验。"
            onChange={(e) => setInstructions(e.target.value)}
            className="zrcin-break mt-1.5 w-full resize-y rounded-md border border-hairline bg-card px-2.5 py-1.5 text-caption leading-relaxed text-ink placeholder:text-ink-3 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 disabled:opacity-60"
          />
          <p className="zrcin-nums mt-1 font-mono text-meta text-ink-3">
            {instructions.length}/4000 · 只调整写法与侧重，不改可写事实、体例与校验
          </p>
        </div>
      </div>

      {evidenceIssue.length > 0 && (
        <Callout tone="destructive" className="mb-3" data-testid="evidence-precheck">
          <div className="font-medium">证据不完整，报告不能生成</div>
          <p className="mt-1 text-caption leading-relaxed">
            生成前的完整校验找到 {evidenceIssue.length} 处证据问题。最终生成会因同样原因拒绝；补回原件，或撤回对应事实后再生成。
          </p>
          <ul className="mt-2 space-y-1.5 text-caption leading-5">
            {evidenceIssue.map((issue) => (
              <li key={`${issue.kind}:${issue.id}`} className="zrcin-break">
                <span className="font-mono text-ink">{issue.id}</span>
                <span className="text-ink-2"> · {issue.label}</span>
                {issue.uri && issue.uri !== issue.id && <span className="text-ink-3"> · {issue.uri}</span>}
                {issue.facts.length > 0 && (
                  <span className="text-ink-2">
                    {' '}· 关联事实：
                    {issue.facts.map((id, index) => (
                      <span key={id}>
                        {index > 0 ? '、' : ''}
                        <FactRef id={id} onOpenFact={onOpenFact} />
                      </span>
                    ))}
                  </span>
                )}
              </li>
            ))}
          </ul>
        </Callout>
      )}

      {/* A failed precheck read is a decision point, not a silent fallback: the
          operator either retries the check or says "generate anyway". */}
      {precheckIssue && (
        <Callout tone="warning" className="mb-3" data-testid="precheck-unavailable">
          <div className="font-medium">预检不可用</div>
          <p className="mt-1 text-caption leading-relaxed">
            没读到这次的预检（{precheckIssue}）。因此不知道哪些结论会进报告、证据是否完整。
            生成前可以重试；也可以明知缺这份检查继续。
          </p>
          <div className="mt-2 flex flex-wrap gap-2">
            <Button size="xs" variant="outline" disabled={busy} onClick={() => void generate()}>
              重试预检
            </Button>
            <Button
              size="xs"
              variant="outline"
              disabled={busy}
              title="不读预检直接排队一次报告运行；证据完整性仍由生成流程自己校验"
              onClick={() => { setPrecheckIssue(''); void queueReport() }}
            >
              仍要生成
            </Button>
          </div>
        </Callout>
      )}

      <Panel
        title="报告列表"
        extra={
          <span role="status" aria-live="polite" className="zrcin-nums font-mono text-meta text-ink-3">{rows.length} 份</span>
        }
        bodyClassName="p-0"
      >
        {list.loading && (
          <div className="p-4">
            <SkeletonList count={4} />
          </div>
        )}

        {!list.loading && !list.error && !generating && !pendingReport && rows.length === 0 && (
          <div className="flex flex-col items-center gap-3 py-3">
            <EmptyState
              icon={FileText}
              title="尚无报告"
            />
            <Button size="sm" onClick={generate} disabled={busy || !!generating || !!pendingReport}>
              <Plus className="h-3.5 w-3.5" /> 从当前证据生成首份报告
            </Button>
          </div>
        )}

        {rows.length > 0 && (
          <ul role="list" className="divide-y divide-hairline" aria-label="报告列表">
            {rows.map((r, index) => (
              <li
                key={r.id}
                className={
                  'flex flex-col gap-y-1.5 px-2.5 py-2.5 transition-colors ' +
                  (index >= 6 ? '[contain-intrinsic-size:auto_6rem] [content-visibility:auto] ' : '') +
                  (openedID === r.id
                    ? 'bg-primary/[0.09] zrcin-selected'
                    : 'hover:bg-surface-2')
                }
              >
                {/* 第一行：标题 + 状态。状态只留这一处；stale 的悬停明细在状态灯上。 */}
                <div className="flex min-w-0 items-center justify-between gap-3">
                  <button
                    type="button"
                    onClick={() => showReport(r.id)}
                    title="打开报告预览"
                    aria-expanded={openedID === r.id}
                    className="zrcin-break min-w-0 truncate rounded text-left text-body font-medium leading-6 text-ink transition-colors hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                  >
                    {reportDisplayTitle(r, projectName)}
                  </button>
                  <span className="shrink-0" title={changedFactsTitle(r)}>
                    <StatusIndicator compact status={statusKind(r.status)} label={statusLabel(r.status)} />
                  </span>
                </div>
                {/* 第二行：编号 · 结论数 · 等级计数 · 校验一句，右侧时间与下载。 */}
                <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                  <span className="zrcin-nums whitespace-nowrap font-mono text-meta leading-4 text-ink-3">{r.id}</span>
                  <span aria-hidden="true" className="text-ink-3/45">·</span>
                  <span className="whitespace-nowrap text-meta leading-4 text-ink-2">
                    <span className="zrcin-nums font-mono">{r.findings}</span> 条结论
                  </span>
                  {severityCountList(r.severity_counts).map(([key, count]) => (
                    <span key={key} className="flex items-center whitespace-nowrap text-meta leading-4 text-ink-2">
                      <span aria-hidden="true" className={cn('mr-1 size-2 rounded-full', severityDot(key))} />
                      {`${key === '' ? '未标注' : severityLabel(key) || key} `}
                      <span className="zrcin-nums font-mono">{count}</span>
                    </span>
                  ))}
                  <ChecksSentence checks={r.checks} onOpen={() => showReport(r.id, false, 'checks')} />
                  <span className="ml-auto flex items-center gap-x-3 whitespace-nowrap">
                    <span className="zrcin-nums font-mono text-meta leading-4 text-ink-3">
                      {fmtTime(r.created_at)}
                    </span>
                    {r.status === 'ready' && (
                      <>
                        <a
                          className="flex items-center gap-1 text-caption text-ink-2 transition-colors hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                          href={api.reportFileURL(r.id, 'index.md')}
                          target="_blank"
                          rel="noreferrer"
                          title="下载报告正文 index.md"
                        >
                          <Download className="h-3 w-3" /> 下载
                        </a>
                        {r.has_replay && (
                          <a
                            className="flex items-center gap-1 text-caption text-ink-2 transition-colors hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                            href={api.reportReplayURL(r.id)}
                            target="_blank"
                            rel="noreferrer"
                            title="下载复现包 replay.zip"
                          >
                            <Download className="h-3 w-3" /> 复现包
                          </a>
                        )}
                      </>
                    )}
                    {r.status === 'draft' && (
                      // checks.json is written when the run finishes, so a draft
                      // has nothing to open yet — a link here would 404.
                      <span className="text-caption text-ink-3">正文待生成</span>
                    )}
                  </span>
                </div>
              </li>
            ))}
          </ul>
        )}
      </Panel>

        <ReportStructureCard />
      </div>{/* /左栏 */}

      {/* 右栏：报告 Agent 的实时过程。生成时由 queueReport 自动展开，可收起。
          收起时宽屏不保留固定列宽，只留一条展开入口。 */}
      <aside className={cn('min-w-0', agentOpen && '@3xl:w-[clamp(320px,32%,440px)] @3xl:shrink-0')}>
        {agentOpen ? (
          <div className="h-[32rem] @3xl:h-[calc(100vh-11rem)] @3xl:min-h-[28rem]">
            <ReportAgentPanel
              runID={pendingReport || trackedRun?.id || null}
              statusLabel={pendingReport ? statusLabel(trackedRun?.status ?? 'running') : ''}
              onClose={() => setAgentOpen(false)}
            />
          </div>
        ) : (
          <button
            type="button"
            onClick={() => setAgentOpen(true)}
            className="flex w-full items-center gap-2 rounded-xl border border-dashed border-hairline bg-card/50 px-3.5 py-3 text-left text-caption text-ink-3 transition-colors hover:border-primary/40 hover:text-ink-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
          >
            <Bot className="h-4 w-4 shrink-0" aria-hidden="true" />
            展开报告 Agent 面板，查看撰写过程
          </button>
        )}
      </aside>
      </div>{/* /两栏 */}

      {openedMissing && (
        <Callout tone="warning" className="mb-3" data-testid="report-not-found">
          <div className="font-medium">没有找到这份报告</div>
          <p className="mt-1 text-caption leading-relaxed">
            链接里的 {openedID} 不在当前报告列表：可能已被删除，或属于另一个项目。不会自动打开别人的报告。
          </p>
          <Button size="xs" variant="outline" className="mt-2" onClick={() => showReport(null, true)}>
            回到报告列表
          </Button>
        </Callout>
      )}

      {/* The open sheet follows the list's current status, not the snapshot it
          was opened with: `stale` is recomputed on every read, so a preview left
          open while the ledger moves has to turn into the refusal. */}
      <ReportSheet
        report={opened ?? null}
        tab={sheetTab}
        onTabChange={setSheetTab}
        onOpenChange={(o) => !o && showReport(null, true)}
        onOpenFact={onOpenFact}
      />
    </Page>
  )
}

/** 页头的预检计数：一行，明细在浮层里。读取中与生成中是纯文本；读不到时
 *  点按重试（生成路径的决策点仍是页内的「预检不可用」横幅）。 */
function PrecheckMeta({
  verdict,
  unreported,
  onRetry,
  onOpenFact,
}: {
  verdict: ReturnType<typeof precheckVerdict>
  unreported: ReturnType<typeof unreportedView>
  onRetry: () => void
  onOpenFact?: (id: string) => void
}) {
  if (verdict.kind === 'loading') {
    return <span className="text-meta text-ink-3" role="status">预检读取中…</span>
  }
  if (verdict.kind === 'running') {
    return <span className="text-meta text-ink-3" role="status">报告生成中</span>
  }
  if (verdict.kind === 'unavailable') {
    return (
      <button
        type="button"
        onClick={onRetry}
        title={verdict.reason}
        className="rounded px-1 py-0.5 text-meta text-warning transition-colors hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
      >
        预检不可用，点按重试
      </button>
    )
  }
  return (
    <Popover>
      <PopoverTrigger asChild>
        <button
          type="button"
          data-testid="precheck-meta"
          title="生成前先数一遍：这次会写进什么，哪些结论还没进过报告"
          className="inline-flex items-baseline gap-1 whitespace-nowrap rounded px-1 py-0.5 text-meta text-ink-3 transition-colors hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
        >
          可入报告
          <b className="zrcin-nums font-mono text-ui font-semibold text-ink">{fmtInt(verdict.precheck.reportable)}</b>
          条
        </button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-96">
        <div className="max-h-[min(60vh,32rem)] overflow-y-auto overscroll-contain [scrollbar-width:thin]">
          <PrecheckDetails precheck={verdict.precheck} unreported={unreported} onOpenFact={onOpenFact} />
        </div>
      </PopoverContent>
    </Popover>
  )
}

/** 浮层里的预检明细：可入报告与已撤回的计数、未进过报告的事实清单，以及
 *  三类点不上数的报告（读不出来、未过自身校验、版本未知）。 */
function PrecheckDetails({
  precheck,
  unreported,
  onOpenFact,
}: {
  precheck: ReportPrecheck
  unreported: ReturnType<typeof unreportedView>
  onOpenFact?: (id: string) => void
}) {
  return (
    <div className="space-y-2.5">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-caption">
        <span className="inline-flex items-baseline gap-1.5">
          <span className="text-ink-3">可入报告</span>
          <b className="zrcin-nums font-mono font-semibold text-ink">{fmtInt(precheck.reportable)}</b>
        </span>
        {(precheck.withdrawn ?? 0) > 0 && (
          <span className="inline-flex items-baseline gap-1.5">
            <span className="text-ink-3">已撤回</span>
            <b className="zrcin-nums font-mono font-semibold text-ink">{fmtInt(precheck.withdrawn ?? 0)}</b>
          </span>
        )}
      </div>

      {!unreported.present ? (
        <p className="text-caption leading-relaxed text-ink-3" data-testid="unreported-absent">
          服务端没有返回「未进过报告的事实」清单（旧版本接口）。这里不写 0——没有数过的事不能说成没有。
        </p>
      ) : unreported.total === 0 ? (
        <p className="text-caption leading-relaxed text-ink-3" data-testid="unreported-empty">
          活跃的结论都进过一份通过校验的报告。
        </p>
      ) : (
        <div className="space-y-1.5" data-testid="unreported-list">
          <div className="flex items-center gap-2">
            <span className="text-caption font-medium text-ink-2">未进过报告的事实</span>
            <span className="zrcin-nums font-mono text-meta text-ink-3">{fmtInt(unreported.total)} 条</span>
          </div>
          <ul className="space-y-1" aria-label="未进过报告的事实">
            {unreported.items.map((item) => (
              <li key={item.fact} className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5 text-caption leading-5">
                <FactRef id={item.fact} onOpenFact={onOpenFact} />
                <span className="zrcin-break min-w-0 flex-1 text-ink-2">{item.title || '（没有标题）'}</span>
                {item.previous.length > 0 && (
                  <span className="basis-full text-meta leading-relaxed text-ink-3">
                    历史报告 {item.previous.map((p) => (p.claimVersion ? `${p.report}（v${p.claimVersion}）` : `${p.report}（版本未知）`)).join('、')}
                    引用过旧断言；当前断言尚未收录。
                  </span>
                )}
              </li>
            ))}
          </ul>
          {unreported.hidden > 0 && (
            <p className="text-meta leading-relaxed text-ink-3">
              另有 {fmtInt(unreported.hidden)} 条未列出：接口一次最多返回 {fmtInt(unreported.limit)} 条，上面的数字是全部。
            </p>
          )}
          {unreported.note && <p className="text-meta leading-relaxed text-ink-3">{unreported.note}</p>}
        </div>
      )}

      {unreported.unreadable.length > 0 && (
        <p className="text-meta leading-relaxed text-ink-3" data-testid="precheck-unreadable">
          <span className="text-warning">读不出来的报告 {unreported.unreadable.length} 份</span>
          （{unreported.unreadable.join('、')}）：里面引用过哪些事实无法判断，所以上面的差额没有把它们当成「没引用」。
        </p>
      )}
      {unreported.uncounted.length > 0 && (
        <p className="text-meta leading-relaxed text-ink-3" data-testid="precheck-uncounted">
          <span className="text-warning">未通过自身校验的报告 {unreported.uncounted.length} 份</span>
          （{unreported.uncounted.join('、')}）：它们的引用不计入差额——没通过校验的报告不算已交付。
        </p>
      )}
      {unreported.unknownVersionReports.length > 0 && (
        <p className="text-meta leading-relaxed text-ink-3" data-testid="precheck-unknown-version">
          <span className="text-warning">版本未知的报告 {unreported.unknownVersionReports.length} 份</span>
          （{unreported.unknownVersionReports.join('、')}）：写入时还没记录断言版本，不能算作当前断言的覆盖；需要重新生成报告才会按版本收录。
        </p>
      )}
    </div>
  )
}

/** 等级计数的显示顺序：固定的等级档在前，其余原值（含未标注的空串）按
 *  字母序跟在后；只显示非零桶，计数不改写、不归并。 */
const SEVERITY_ORDER = ['critical', 'high', 'medium', 'low', 'info']

function severityCountList(counts?: Record<string, number>): Array<[string, number]> {
  if (!counts) return []
  const keys = Object.keys(counts).filter((k) => (counts[k] ?? 0) > 0)
  const known = SEVERITY_ORDER.filter((k) => keys.includes(k))
  const empty = keys.includes('') ? [''] : []
  const rest = keys.filter((k) => !SEVERITY_ORDER.includes(k) && k !== '').sort()
  return [...known, ...rest, ...empty].map((k) => [k, counts[k]] as [string, number])
}

/** 校验收成的一句：数字全部来自 Check 的结构化字段，不解析 detail。 */
interface ChecksSummary {
  total: number
  failed: number
  quotes?: { total: number; unmatched: number }
}

function checksSummary(checks?: ReportCheck[]): ChecksSummary | null {
  if (!checks?.length) return null
  const failed = checks.filter((c) => !c.ok).length
  const q = checks.find((c) => c.rule === 'evidence_quotes')
  const quotes =
    q && typeof q.quotes_total === 'number'
      ? { total: q.quotes_total, unmatched: q.quotes_unmatched ?? 0 }
      : undefined
  return { total: checks.length, failed, quotes }
}

function ChecksSentence({ checks, onOpen }: { checks?: ReportCheck[]; onOpen: () => void }) {
  const summary = checksSummary(checks)
  if (!summary) return null
  const label = summary.failed > 0 ? `${summary.failed} 项未过` : `校验 ${summary.total} 项全过`
  return (
    <button
      type="button"
      onClick={onOpen}
      title="打开校验明细"
      className={cn(
        'rounded text-meta leading-4 transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50',
        summary.failed > 0 ? 'text-destructive hover:text-destructive/80' : 'text-success hover:text-success/80',
      )}
    >
      {label}
      {summary.quotes && summary.quotes.unmatched > 0 && (
        <span className="ml-2">{`引用核验 ${summary.quotes.total} 段 ${summary.quotes.unmatched} 未定位`}</span>
      )}
    </button>
  )
}

/** 行标题：Meta.Title；旧报告没有时按项目名与生成日期在界面拼显示标题
 *  （只是显示，不写回数据），项目名与页头眉题同源。 */
function reportDisplayTitle(r: ReportMeta, projectName?: string): string {
  if (r.title) return r.title
  return `${projectName ? `${projectName} ` : ''}渗透测试报告（${fmtDate(r.created_at)}）`
}

/** stale 状态灯的悬停文字：报告引用里断言版本已变的结论，报告版本对账本
 *  版本。没有明细（服务端没算出条目）时返回 undefined，状态灯保持无悬停。 */
function changedFactsTitle(r: ReportMeta): string | undefined {
  if (!r.changed_facts?.length) return undefined
  const lines = r.changed_facts.map((c) =>
    c.removed
      ? `${c.title || c.fact}：账本中已不存在`
      : `${c.title || c.fact}：报告 v${c.report_version} / 账本 v${c.ledger_version}`,
  )
  if (r.changed_facts_truncated) lines.push('仅列出前 20 条')
  return lines.join('\n')
}

/**
 * One fact id, and the only way the report reaches the ledger: the link carries
 * a real address (`?view=graph&fact=`), and the in-app handler makes it instant.
 * A middle click or a copied URL still works when no handler is wired.
 */
function FactRef({ id, onOpenFact }: { id: string; onOpenFact?: (id: string) => void }) {
  return (
    <a
      href={factHref(id)}
      onClick={(event) => {
        if (!onOpenFact) return
        event.preventDefault()
        onOpenFact(id)
      }}
      title={`打开事实 ${id} 的断言版本、复核与原始证据`}
      className="inline-flex shrink-0 items-center gap-0.5 rounded font-mono text-meta text-ink-3 underline-offset-2 transition-colors hover:text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
    >
      {id}
      <ArrowUpRight className="h-3 w-3" />
    </a>
  )
}

/**
 * A report's rows either arrive as the structured findings.json or as the
 * server's reason for withholding them. 409 is the delivery gate (still
 * generating, checks failed, ledger moved since generation) — reading it as a
 * transport failure would hide the gate, so the two outcomes stay distinct.
 */
type FindingsBody = ReportFinding[] | { refused: string }

/** 报告预览：顶部固定标题与下载，下面两个页签。抽屉用 4xl——正文加左目录
 *  两栏需要比详情抽屉（3xl）更宽的阅读面（UI DESIGN.md §6 的例外登记）。 */
function ReportSheet({
  report,
  tab,
  onTabChange,
  onOpenChange,
  onOpenFact,
}: {
  report: ReportMeta | null
  tab: ReportTab
  onTabChange: (tab: ReportTab) => void
  onOpenChange: (v: boolean) => void
  onOpenFact?: (id: string) => void
}) {
  const chrome = useContext(ProjectChromeContext)
  return (
    <DetailSheet
      open={!!report}
      onOpenChange={onOpenChange}
      size="4xl"
      header={
        <>
          <div className="zrcin-eyebrow">报告预览</div>
          <SheetTitle className="zrcin-break text-h3 leading-7 text-ink">
            {report ? reportDisplayTitle(report, chrome?.projectName || undefined) : ''}
          </SheetTitle>
          {report && (
            <>
              <div className="flex flex-wrap items-center gap-2">
                <span title={changedFactsTitle(report)}>
                  <StatusIndicator compact status={statusKind(report.status)} label={statusLabel(report.status)} />
                </span>
                <Badge size="sm" variant="secondary">
                  <span className="zrcin-nums font-mono">{report.findings}</span> 条结论
                </Badge>
              </div>
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-meta leading-4 text-ink-3">
                <span className="zrcin-nums">生成 {fmtTime(report.created_at)}</span>
                {report.finished_at && <span className="zrcin-nums">完成 {fmtTime(report.finished_at)}</span>}
                {report.status === 'ready' && (
                  <>
                    <a
                      className="inline-flex items-center gap-1 text-ink-2 hover:text-primary"
                      href={api.reportFileURL(report.id, 'index.md')}
                      target="_blank"
                      rel="noreferrer"
                    >
                      <Download className="h-3 w-3" /> 下载 index.md
                    </a>
                    {report.has_replay && (
                      <a
                        className="inline-flex items-center gap-1 text-ink-2 hover:text-primary"
                        href={api.reportReplayURL(report.id)}
                        target="_blank"
                        rel="noreferrer"
                      >
                        <Download className="h-3 w-3" /> 复现包
                      </a>
                    )}
                  </>
                )}
              </div>
            </>
          )}
        </>
      }
    >
      {/* Discard cached content as soon as the report or its status changes. */}
      {report && (
        <ReportSheetBody
          key={`${report.id}:${report.status}`}
          report={report}
          tab={tab}
          onTabChange={onTabChange}
          onOpenFact={onOpenFact}
        />
      )}
    </DetailSheet>
  )
}

function ReportSheetBody({
  report,
  tab,
  onTabChange,
  onOpenFact,
}: {
  report: ReportMeta
  tab: ReportTab
  onTabChange: (tab: ReportTab) => void
  onOpenFact?: (id: string) => void
}) {
  // findings.json is the preview's only source: the same deliverable file the
  // operator can download, gated by the same 409 the server returns. There is
  // no second summary to disagree with it.
  const findings = useLoad<FindingsBody>(async () => {
    try {
      return await api.reportFindings(report.id)
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) return { refused: e.message }
      throw e
    }
  }, [report.id, report.status])
  // 评分是漏洞库条目的操作员手工字段（docs/4zreport.md「评分」）：结论明细按
  // 来源事实 id 对到条目的 source_id，读侧 join 显示同一份分数与等级——只显
  // 示，不进 findings.json、不进报告模板、不进账本。读取失败不影响结论明细
  // 本身，只是不显示评分；同 Vulns 页一样按项目取一页（limit 200）。地址里
  // 没有项目时不取：project 缺省的查询是整库，同 id 的条目可能来自别的项目；
  // 正文被交付门拦下时也没有可 join 的条目，同样不取。
  const project = projectID()
  const findingsLoaded = Array.isArray(findings.data)
  const vulns = useLoad<VulnEntry[]>(
    () => project && findingsLoaded
      ? api.vulns({ project, limit: 200 }).then((r) => r.vulns)
      : Promise.resolve([]),
    [report.id, project, findingsLoaded],
  )
  const vulnScore = new Map<string, { score: number; rating?: string }>()
  for (const v of vulns.data ?? []) {
    if ((v.cvss_score ?? 0) > 0 && v.source_id) {
      vulnScore.set(v.source_id, { score: v.cvss_score as number, rating: v.cvss_rating })
    }
  }

  // 证据预览与目录跳转都是抽屉内的现场状态。
  const [evidence, setEvidence] = useState<PreviewFile | null>(null)
  const sectionRefs = useRef(new Map<string, HTMLElement>())
  const registerSection = (key: string) => (el: HTMLElement | null) => {
    if (el) sectionRefs.current.set(key, el)
    else sectionRefs.current.delete(key)
  }
  const jumpTo = (key: string) => sectionRefs.current.get(key)?.scrollIntoView({ block: 'start' })

  const rows = findingsLoaded ? (findings.data as ReportFinding[]) : []
  const refused = findings.data && !findingsLoaded ? (findings.data as { refused: string }).refused : undefined
  // 目录来自条目清单，不解析正文标题：概况 + 每条漏洞。
  const tocEntries = [
    { key: 'overview', label: '概况' },
    ...rows.map((f, i) => ({ key: `finding-${f.fact || i}`, label: f.title || f.fact || `第 ${i + 1} 条` })),
  ]

  // 正文里的链接按目标分流：http(s) 开新页；报告内相对路径（evidence/…）开
  // 证据预览。未匹配的路径预览会如实报 404，不猜。
  const openEvidencePath = (path: string) => setEvidence(reportEvidencePreviewFile(report.id, path))
  const handleLink = (href: string) => {
    if (/^https?:/i.test(href)) window.open(href, '_blank', 'noopener')
    else openEvidencePath(href)
  }

  const checks = report.checks ?? []
  // 未过的排前面，组内保持原顺序。
  const orderedChecks = [...checks.filter((c) => !c.ok), ...checks.filter((c) => c.ok)]

  return (
    <>
      <Tabs value={tab} onValueChange={(v) => onTabChange(v as ReportTab)} className="flex min-h-0 flex-1 flex-col">
        <div className="shrink-0 px-5 pt-3">
          <TabsList>
            <TabsTrigger value="body" data-testid="report-tab-body">正文</TabsTrigger>
            <TabsTrigger value="checks" data-testid="report-tab-checks">校验明细</TabsTrigger>
          </TabsList>
        </div>

        <TabsContent value="body" className="mt-0 min-h-0 flex-1">
          <ScrollArea className="h-full min-h-0">
            <div className="@container px-5 py-4">
              <div className="flex min-w-0 flex-col gap-4 @3xl:flex-row @3xl:gap-6">
                {/* 目录：窄容器退到正文顶部的一排入口，宽容器是左列窄栏。 */}
                <nav
                  data-testid="report-toc"
                  aria-label="报告目录"
                  className="flex shrink-0 flex-row flex-wrap items-start gap-1.5 self-start @3xl:w-52 @3xl:flex-col @3xl:gap-1 @3xl:sticky @3xl:top-0"
                >
                  {tocEntries.map((entry) => (
                    <button
                      key={entry.key}
                      type="button"
                      onClick={() => jumpTo(entry.key)}
                      className="zrcin-break max-w-full truncate rounded border border-hairline bg-surface-2/60 px-2 py-1 text-left text-meta leading-4 text-ink-2 transition-colors hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 @3xl:border-0 @3xl:bg-transparent @3xl:px-0 @3xl:py-0.5"
                    >
                      {entry.label}
                    </button>
                  ))}
                </nav>

                <article className="min-w-0 flex-1">
                  {findings.loading && <SkeletonList count={6} />}
                  {findings.error && (
                    <Callout tone="destructive">
                      {findings.error}
                      <Button size="xs" variant="outline" className="ml-2" onClick={findings.reload}>
                        重试
                      </Button>
                    </Callout>
                  )}
                  {refused && (
                    <Callout tone="warning">
                      <div className="font-medium">正文不对外提供</div>
                      <p className="mt-1 leading-relaxed">{refused}</p>
                    </Callout>
                  )}
                  {findingsLoaded && (
                    <div className="space-y-4">
                      <section ref={registerSection('overview')} className="space-y-2">
                        <div role="heading" aria-level={2} className="text-h4 font-semibold leading-6 text-ink">概况</div>
                        <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
                          {severityCountList(report.severity_counts).map(([key, count]) => (
                            <span key={key} className="flex items-center text-caption text-ink-2">
                              <span aria-hidden="true" className={cn('mr-1.5 size-2 rounded-full', severityDot(key))} />
                              {`${key === '' ? '未标注' : severityLabel(key) || key} `}
                              <span className="zrcin-nums font-mono text-ink">{count}</span>
                            </span>
                          ))}
                          {report.findings > 0 && (
                            <span className="text-caption text-ink-2">
                              共 <span className="zrcin-nums font-mono text-ink">{report.findings}</span> 条结论
                            </span>
                          )}
                        </div>
                      </section>

                      {rows.map((finding, index) => (
                        <ReportFindingBlock
                          key={finding.fact || index}
                          finding={finding}
                          reportID={report.id}
                          cvss={finding.fact ? vulnScore.get(finding.fact) : undefined}
                          registerRef={registerSection(`finding-${finding.fact || index}`)}
                          onPreviewEvidence={openEvidencePath}
                          onLink={handleLink}
                          onOpenFact={onOpenFact}
                        />
                      ))}
                      {rows.length === 0 && (
                        <EmptyState
                          compact
                          icon={FileText}
                          title="这份报告没有结论条目"
                          description="正文与校验以列表行的状态与校验结果为准。"
                        />
                      )}
                    </div>
                  )}
                </article>
              </div>
            </div>
          </ScrollArea>
        </TabsContent>

        <TabsContent value="checks" className="mt-0 min-h-0 flex-1">
          <ScrollArea className="h-full min-h-0">
            <div className="px-5 py-4" data-testid="report-checks-pane">
              {checks.length === 0 ? (
                <EmptyState
                  compact
                  icon={FileText}
                  title="还没有校验结果"
                  description="报告运行结束后，这里列出每条校验的结果、原因与计数。"
                />
              ) : (
                <ul className="space-y-2">
                  {orderedChecks.map((c, i) => (
                    <CheckRow key={i} check={c} />
                  ))}
                </ul>
              )}
            </div>
          </ScrollArea>
        </TabsContent>
      </Tabs>

      <EvidencePreview file={evidence} onOpenChange={(o) => !o && setEvidence(null)} />
    </>
  )
}

/** 一条校验规则一行：结果、原因、结构化计数（数字来自字段，不解析 detail）。 */
function CheckRow({ check }: { check: ReportCheck }) {
  const counts = checkCountsLine(check)
  return (
    <li
      data-testid="report-check"
      className={cn(
        'space-y-1 rounded-lg border px-3 py-2',
        check.ok ? 'border-hairline' : 'border-destructive/30 bg-destructive/[0.04]',
      )}
    >
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        {check.ok
          ? <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-success" aria-hidden="true" />
          : <XCircle className="h-3.5 w-3.5 shrink-0 text-destructive" aria-hidden="true" />}
        <span className="font-mono text-ui text-ink">{check.rule}</span>
        <Badge size="sm" variant={check.ok ? 'success' : 'danger'}>
          {check.ok ? '通过' : '未过'}
        </Badge>
      </div>
      {check.detail && <p className="zrcin-break text-caption leading-relaxed text-ink-2">{check.detail}</p>}
      {counts && <p className="zrcin-nums font-mono text-meta leading-4 text-ink-3">{counts}</p>}
    </li>
  )
}

/** 结构化计数的一行文案：只由字段拼，规则没有计数时整行不渲染。 */
function checkCountsLine(check: ReportCheck): string | undefined {
  if (check.rule === 'evidence_quotes' && typeof check.quotes_total === 'number') {
    return `引用核验 ${check.quotes_total} 段 ${check.quotes_unmatched ?? 0} 未定位`
  }
  if (check.rule === 'steps_consistent' && typeof check.steps_total === 'number') {
    return `复现步骤 ${check.steps_total} 个，${check.steps_missing_title ?? 0} 个缺标题，${check.steps_unresolved ?? 0} 个引用未解析`
  }
  if (check.rule === 'counts_consistent' && (check.counts_expected || check.counts_actual)) {
    return `概况计数 report.json {${countsShort(check.counts_expected)}}｜findings {${countsShort(check.counts_actual)}}`
  }
  return undefined
}

function countsShort(counts?: Record<string, number>): string {
  if (!counts) return '无'
  return Object.keys(counts).sort()
    .map((k) => `${k === '' ? '未标注' : k} ${counts[k]}`)
    .join(', ')
}

/**
 * One finding as a document block. A row carrying the ten-section write-up
 * (`vuln` key) renders through the shared profile sections — the same呈现 as
 * the vulnerability detail drawer, with the description slot fed from the row
 * and step citations opening the report's own evidence copies. A row without
 * it (the old四项体例) renders description/reproduction as the document it is:
 * no empty skeleton sections, no forcing.
 */
function ReportFindingBlock({
  finding,
  reportID,
  cvss,
  registerRef,
  onPreviewEvidence,
  onLink,
  onOpenFact,
}: {
  finding: ReportFinding
  reportID: string
  /** 漏洞库条目的评分（按 finding.fact 对 source_id 读侧 join），无条目或缺向量时缺省。 */
  cvss?: { score: number; rating?: string }
  registerRef: (el: HTMLElement | null) => void
  onPreviewEvidence: (path: string) => void
  onLink: (href: string) => void
  onOpenFact?: (id: string) => void
}) {
  const review = finding.review
  const hasSteps = (finding.vuln?.steps ?? []).length > 0
  const description = finding.description
    ? <MiniMarkdown text={finding.description} onLink={onLink} />
    : undefined
  const reproduction = finding.reproduction
    ? <MiniMarkdown text={finding.reproduction} onLink={onLink} />
    : undefined
  return (
    <section ref={registerRef} data-testid="report-finding" className="space-y-4 rounded-xl border border-hairline p-4">
      <div className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
        <div role="heading" aria-level={3} className="zrcin-break min-w-0 flex-1 text-body font-semibold leading-6 text-ink">
          {finding.title || finding.fact || '（没有标题）'}
        </div>
        {/* The conclusion's own fact id: without it a finding is a title with no
            ledger row behind it (the trace's ①). */}
        {finding.fact && <FactRef id={finding.fact} onOpenFact={onOpenFact} />}
        {cvss && (
          <>
            {/* 与漏洞库条目详情同一套渲染（views/Vulns.tsx「评分」区），同一份
                服务端算出的分数与等级，不另造样式。 */}
            <span className="zrcin-nums shrink-0 font-mono text-ui text-ink" title="CVSS 分数">
              {cvss.score.toFixed(1)}
            </span>
            {cvss.rating && (
              <Badge size="sm" variant={severityVariant(cvss.rating)}>
                {severityLabel(cvss.rating)}
              </Badge>
            )}
          </>
        )}
        <span className="shrink-0 text-meta text-ink-3">
          {finding.fact_claim_version ? `断言 v${finding.fact_claim_version}` : '断言版本未知'}
        </span>
      </div>

      {finding.vuln ? (
        <>
          <VulnProfileSections
            profile={finding.vuln}
            severity={finding.vuln.severity}
            severityNote={finding.vuln.severity_note}
            impactLine
            description={description}
            renderStepEvidence={(cite) => <EvidenceLink path={cite} reportID={reportID} onOpen={onPreviewEvidence} />}
          />
          {/* 复现步骤的结构化形态就是复现方式；没有步骤时成文才上场。 */}
          {!hasSteps && reproduction && (
            <DetailSection title="复现方式">{reproduction}</DetailSection>
          )}
        </>
      ) : (
        <>
          {description && <DetailSection title="描述">{description}</DetailSection>}
          {reproduction && <DetailSection title="复现方式">{reproduction}</DetailSection>}
        </>
      )}

      <DetailSection title="证据文件">
        {(finding.evidence ?? []).length === 0 ? (
          <span className="text-caption text-ink-3">（没有引用证据文件）</span>
        ) : (
          <span className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
            {(finding.evidence ?? []).map((path) => (
              <EvidenceLink key={path} path={path} reportID={reportID} onOpen={onPreviewEvidence} />
            ))}
          </span>
        )}
      </DetailSection>

      <DetailSection title="核验记录">
        {review ? (
          <div className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
            <StatusIndicator compact status={statusKind(review.verdict)} label={reviewVerdictWord(review)} />
            <span className="zrcin-nums font-mono text-meta text-ink-3">{fmtTime(review.at)}</span>
            <span className="text-meta text-ink-3">
              {review.claim_version ? `断言 v${review.claim_version}` : '断言版本未记录'}
            </span>
            {review.verifier_run && (
              <span className="zrcin-break font-mono text-meta text-ink-3">运行 {review.verifier_run}</span>
            )}
            {review.by && <span className="text-meta text-ink-3">由 {review.by}</span>}
            {review.notes && (
              <span className="zrcin-break basis-full text-caption leading-relaxed text-ink-3">{review.notes}</span>
            )}
          </div>
        ) : (
          <span className="text-caption text-ink-3">尚无核验记录</span>
        )}
      </DetailSection>
    </section>
  )
}

/** 报告内的一份证据副本：点开抽屉里的 EvidencePreview，不离开报告页。 */
function EvidenceLink({
  path,
  reportID,
  onOpen,
}: {
  path: string
  reportID: string
  onOpen: (path: string) => void
}) {
  return (
    <button
      type="button"
      onClick={() => onOpen(path)}
      title="预览证据"
      className="zrcin-break inline-flex min-w-0 items-center gap-1 rounded font-mono text-meta leading-4 text-info transition-colors hover:text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
    >
      <FileText className="h-3 w-3 shrink-0" aria-hidden="true" />
      {evidenceFileName(path)}
    </button>
  )
}

/** The verdict stays a word (`pass` / `needs_evidence` / `reject`): the badge
 *  adds the operator-facing translation but never replaces the recorded value. */
function reviewVerdictWord(review: ReviewRecord): string {
  return `${review.verdict}（${statusLabel(review.verdict)}）`
}

/** Evidence paths are report-relative (`evidence/<id>-<name>`); the label shows
 *  the file name while the preview keeps the whole path as its address. */
function evidenceFileName(path: string): string {
  return path.split('/').filter(Boolean).pop() ?? path
}
