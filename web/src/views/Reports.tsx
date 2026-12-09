import { useEffect, useRef, useState } from 'react'
import { ArrowUpRight, CheckCircle2, Download, FileText, Plus, Send, XCircle } from 'lucide-react'
import {
  Badge,
  Button,
  Callout,
  EmptyState,
  ScrollArea,
  SheetTitle,
  SkeletonList,
  StatusIndicator,
} from '@cyber/ui'
import { DetailSheet } from '@/components/DetailSheet'
import { MiniMarkdown } from '@/components/MiniMarkdown'
import { Page, Panel } from '@/components/Page'
import { ApiError, api, projectID } from '@/lib/api'
import { fmtInt, fmtTime, severityLabel, severityVariant, statusKind, statusLabel } from '@/lib/format'
import { useLoad, usePoll, useConsoleLocation } from '@/lib/hooks'
import { navigate } from '@/lib/navigation'
import { evidenceProblems, factHref, precheckVerdict, unreportedView, withReportParam } from '@/lib/report-trace'
import type { EvidenceProblemView } from '@/lib/report-trace'
import { useSessionState } from '@/lib/session-state'
import type { ReportFinding, ReportMeta, ReportPrecheck, ReviewRecord, VulnEntry } from '@/lib/types'

/**
 * The standing caveat on this page. 4.1b narrowed the deliverable to four things
 * per conclusion — description, reproduction, evidence files and the review
 * record — and left the outline, grading and delivery shape deliberately open.
 * Saying that is part of the product: an operator must not read a list of report
 * rows as a finished report format.
 */
export const UNFINISHED_REPORT_NOTE =
  '报告功能未完善：当前仅输出每条漏洞的描述、复现方式、证据文件与核验记录，章节体例、严重度与交付形态仍在收窄中'

/**
 * Reports are a real executor run: a precheck first counts what would land and
 * whether the evidence behind it is intact. A report is legal either way (D100);
 * the precheck is advisory and the evidence problems are the blocking part.
 *
 * The page is one list: every row is a generated report (id, what it found, when,
 * validation checks), and the single primary action is "生成报告". The empty
 * state explains the generate flow instead of leaving a blank panel.
 *
 * A preview renders only what a finding row carries (description, reproduction,
 * evidence files, the assertion's review record). It never grades, ranks or
 * invents a missing value; the report itself has no confirmed/candidate state.
 *
 * One open preview is a record too (`?report=<id>`), so the trace's way back
 * lands on the report the operator was reading, not on the bare list.
 */
export function Reports({
  onOpenFact,
}: {
  /** Open one fact's claim/review/evidence panel (the trace's second hop). */
  onOpenFact?: (factID: string) => void
} = {}) {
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
            ? '报告已生成，可在下方查看和下载。'
            : `报告已产出（${statusLabel(completed.status)}），正文不对外提供；下方报告行可看状态与校验结果。`,
        )
      }
    }
  }, [pendingReport, completed, trackedRun])
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState('')
  const location = useConsoleLocation()
  // The reason a precheck read failed. Kept apart from the generic poll error:
  // this one stops generation until the operator chooses retry or proceed.
  const [precheckIssue, setPrecheckIssue] = useState('')
  // Generation-time evidence problems: the same verification the report itself
  // runs, shown before a run is queued so a missing original or altered digest
  // names its evidence id and facts first.
  const [evidenceIssue, setEvidenceIssue] = useState<EvidenceProblemView[]>([])
  const queueLock = useRef(false)

  /** Queue the actual report run (the "生成报告" path, and "仍然生成").
   *  push=true 时走自动入口，落盘后发布到开启自动报告的 IM 通道。 */
  async function queueReport(push = false) {
    if (queueLock.current) return
    queueLock.current = true
    setBusy(true)
    setNote('')
    setFailure('')
    try {
      const { run_id } = await api.createReport(push)
      setNote(push
        ? '已排入生成队列：报告写完后会发布到开启了自动报告的通知通道（如飞书知识库）。'
        : '已排入生成队列：一次独立的报告撰写运行（不占用指挥官/执行者），写完才出现在列表里。')
      setPendingReport(run_id)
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
  // asks for: one verdict type, so the panel and the button cannot disagree.
  const verdict = precheckVerdict(progress.data, progress.error)
  const unreported = unreportedView(progress.data)

  /** Open/close one preview without leaving the view (`report` record param). */
  function showReport(id: string | null, replace = false) {
    const next = withReportParam(window.location.search, id)
    navigate(`${window.location.pathname}${next}`, replace)
  }

  return (
    <Page
      title="报告"
      actions={
        <>
          <Button size="sm" variant="outline" onClick={() => queueReport(true)} disabled={busy || !!generating || !!pendingReport}>
            <Send className="h-3.5 w-3.5" /> 生成并推送
          </Button>
          <Button size="sm" onClick={generate} disabled={busy || !!generating || !!pendingReport}>
            <Plus className="h-3.5 w-3.5" /> {busy ? '提交中…' : generating ? '生成中…' : pendingReport ? '已排队' : '生成报告'}
          </Button>
        </>
      }
    >
      {/* The page never presents the current entries as a finished report
          format: the notice is standing (not dismissible) and repeated in the
          preview header below, so a `?report=` deep link sees it too. */}
      <div data-testid="report-unfinished" className="mb-3">
        <Callout tone="warning">{UNFINISHED_REPORT_NOTE}</Callout>
      </div>
      {(generating || pendingReport) && (
        <Callout className="mb-3">
          <span role="status">{generating ? '报告生成中，完成后会自动出现在下方。' : '已排队，正在等待报告运行。'}</span>
          <a className="ml-2 underline underline-offset-2" href="?view=runs">查看运行进度</a>
        </Callout>
      )}
      {pendingReport && !generating && progress.data && !progress.error && !runs.error && !list.error && (
        <p className="mb-3 text-[12px] leading-relaxed text-ink-2">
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

      {evidenceIssue.length > 0 && (
        <Callout tone="destructive" className="mb-3" data-testid="evidence-precheck">
          <div className="font-medium">证据不完整，报告不能生成</div>
          <p className="mt-1 text-[12px] leading-relaxed">
            生成前的完整校验找到 {evidenceIssue.length} 处证据问题。最终生成会因同样原因拒绝；补回原件，或撤回对应事实后再生成。
          </p>
          <ul className="mt-2 space-y-1.5 text-[12px] leading-5">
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
          <p className="mt-1 text-[12px] leading-relaxed">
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
        title="预检"
        className="mb-3"
        extra={
          <span className="text-[11px] text-ink-3">
            {verdict.kind === 'ok' ? '生成前先看这次会写进什么' : verdict.kind === 'running' ? '报告生成中' : verdict.kind === 'unavailable' ? '不可用' : '读取中'}
          </span>
        }
      >
        {verdict.kind === 'loading' && (
          <div className="text-[12px] text-ink-3" role="status">正在读取预检…</div>
        )}
        {verdict.kind === 'unavailable' && (
          <div className="space-y-2" data-testid="precheck-panel-unavailable">
            <Callout tone="warning">
              <div className="font-medium">预检不可用</div>
              <p className="mt-1 text-[12px] leading-relaxed">
                {verdict.reason}。下面的报告列表仍可查看；生成报告前会再读一次，读不到就停在「预检不可用」。
              </p>
            </Callout>
            <Button size="xs" variant="outline" disabled={progress.refreshing} onClick={progress.reload}>
              重试预检
            </Button>
          </div>
        )}
        {verdict.kind === 'running' && (
          <p className="text-[12px] leading-relaxed text-ink-2" role="status">
            报告正在生成，完成前预检只给上一次的计数；列表会自动更新。
          </p>
        )}
        {verdict.kind === 'ok' && (
          <div className="space-y-2.5">
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-[12px]">
              <span className="inline-flex items-baseline gap-1.5">
                <span className="text-ink-3">可入报告</span>
                <b className="zrcin-nums font-mono font-semibold text-ink">{fmtInt(verdict.precheck.reportable)}</b>
              </span>
              {(verdict.precheck.withdrawn ?? 0) > 0 && (
                <span className="inline-flex items-baseline gap-1.5">
                  <span className="text-ink-3">已撤回</span>
                  <b className="zrcin-nums font-mono font-semibold text-ink">{fmtInt(verdict.precheck.withdrawn ?? 0)}</b>
                </span>
              )}
            </div>

            {!unreported.present ? (
              <p className="text-[12px] leading-relaxed text-ink-3" data-testid="unreported-absent">
                服务端没有返回「未进过报告的事实」清单（旧版本接口）。这里不写 0——没有数过的事不能说成没有。
              </p>
            ) : unreported.total === 0 ? (
              <p className="text-[12px] leading-relaxed text-ink-3" data-testid="unreported-empty">
                活跃的结论都进过一份通过校验的报告。
              </p>
            ) : (
              <details className="group rounded-lg border border-hairline" data-testid="unreported-list">
                <summary className="flex cursor-pointer list-none items-center gap-2 rounded-lg px-3 py-2 text-[12px] text-ink-2 transition-colors hover:bg-surface-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 [&::-webkit-details-marker]:hidden">
                  <span className="font-medium">未进过报告的事实</span>
                  <span className="zrcin-nums font-mono text-[11px] text-ink-3">{fmtInt(unreported.total)} 条</span>
                  <span className="ml-auto text-[11px] text-ink-3 group-open:hidden">展开清单</span>
                  <span className="ml-auto hidden text-[11px] text-ink-3 group-open:inline">收起清单</span>
                </summary>
                <div className="space-y-1.5 border-t border-hairline px-3 py-2">
                  <ul className="space-y-1" aria-label="未进过报告的事实">
                    {unreported.items.map((item) => (
                      <li key={item.fact} className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5 text-[12px] leading-5">
                        <FactRef id={item.fact} onOpenFact={onOpenFact} />
                        <span className="zrcin-break min-w-0 flex-1 text-ink-2">{item.title || '（没有标题）'}</span>
                        {item.previous.length > 0 && (
                          <span className="basis-full text-[11px] leading-relaxed text-ink-3">
                            历史报告 {item.previous.map((p) => (p.claimVersion ? `${p.report}（v${p.claimVersion}）` : `${p.report}（版本未知）`)).join('、')}
                            引用过旧断言；当前断言尚未收录。
                          </span>
                        )}
                      </li>
                    ))}
                  </ul>
                  {unreported.hidden > 0 && (
                    <p className="text-[11px] leading-relaxed text-ink-3">
                      另有 {fmtInt(unreported.hidden)} 条未列出：接口一次最多返回 {fmtInt(unreported.limit)} 条，上面的数字是全部。
                    </p>
                  )}
                  {unreported.note && <p className="text-[11px] leading-relaxed text-ink-3">{unreported.note}</p>}
                </div>
              </details>
            )}

            {unreported.unreadable.length > 0 && (
              <p className="text-[11px] leading-relaxed text-ink-3" data-testid="precheck-unreadable">
                <span className="text-warning">读不出来的报告 {unreported.unreadable.length} 份</span>
                （{unreported.unreadable.join('、')}）：里面引用过哪些事实无法判断，所以上面的差额没有把它们当成「没引用」。
              </p>
            )}
            {unreported.uncounted.length > 0 && (
              <p className="text-[11px] leading-relaxed text-ink-3" data-testid="precheck-uncounted">
                <span className="text-warning">未通过自身校验的报告 {unreported.uncounted.length} 份</span>
                （{unreported.uncounted.join('、')}）：它们的引用不计入差额——没通过校验的报告不算已交付。
              </p>
            )}
            {unreported.unknownVersionReports.length > 0 && (
              <p className="text-[11px] leading-relaxed text-ink-3" data-testid="precheck-unknown-version">
                <span className="text-warning">版本未知的报告 {unreported.unknownVersionReports.length} 份</span>
                （{unreported.unknownVersionReports.join('、')}）：写入时还没记录断言版本，不能算作当前断言的覆盖；需要重新生成报告才会按版本收录。
              </p>
            )}
          </div>
        )}
      </Panel>

      <Panel
        title="报告列表"
        extra={
          <span role="status" aria-live="polite" className="zrcin-nums font-mono text-[11px] text-ink-3">{rows.length} 份</span>
        }
        bodyClassName="p-0"
      >
        {list.loading && (
          <div className="p-4">
            <SkeletonList count={4} />
          </div>
        )}

        {!list.loading && !list.error && !generating && !pendingReport && rows.length === 0 && (
          <EmptyState
            icon={FileText}
            title="还没有报告"
          />
        )}

        {rows.length > 0 && (
          <ul role="list" className="divide-y divide-hairline" aria-label="报告列表">
            {rows.map((r, index) => (
              <li
                key={r.id}
                className={
                  'flex flex-wrap items-start gap-x-3 gap-y-2 px-2.5 py-2.5 transition-colors ' +
                  (index >= 6 ? '[contain-intrinsic-size:auto_6rem] [content-visibility:auto] ' : '') +
                  (openedID === r.id
                    ? 'bg-primary/[0.09] zrcin-selected'
                    : 'hover:bg-surface-2')
                }
              >
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <button
                      type="button"
                      onClick={() => showReport(r.id)}
                      title="打开报告预览"
                      aria-expanded={openedID === r.id}
                      className="zrcin-break rounded font-mono text-[13px] font-medium leading-5 text-ink hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                    >
                      {r.id}
                    </button>
                    <Badge size="sm" variant="secondary">
                      <span className="zrcin-nums font-mono">{r.findings}</span> 条结论
                    </Badge>
                    {r.status === 'stale' && (
                      <Badge size="sm" variant="warning" title={changedFactsTitle(r)}>
                        账本变更后过期
                      </Badge>
                    )}
                  </div>
                  {r.checks && r.checks.length > 0 && (
                    <div className="mt-1.5 flex flex-wrap gap-x-3 gap-y-1">
                      {r.checks.map((c, i) => (
                        <span
                          key={i}
                          title={c.detail}
                          className={`flex items-center gap-1 text-[11px] leading-4 ${c.ok ? 'text-success' : 'text-destructive'}`}
                        >
                          {c.ok ? <CheckCircle2 className="h-3 w-3" /> : <XCircle className="h-3 w-3" />}
                          {c.rule === 'evidence_quotes' && c.quotes_total !== undefined
                            ? `引用核验：${c.quotes_total} 段，${c.quotes_unmatched ?? 0} 段未在证据中定位`
                            : c.rule}
                        </span>
                      ))}
                    </div>
                  )}
                </div>
                <div className="flex shrink-0 flex-col items-end gap-1.5">
                  <StatusIndicator compact status={statusKind(r.status)} label={statusLabel(r.status)} />
                  <span className="zrcin-nums whitespace-nowrap font-mono text-[11px] leading-4 text-ink-3">
                    {fmtTime(r.created_at)}
                    {r.finished_at ? ` → ${fmtTime(r.finished_at)}` : ''}
                  </span>
                  {r.status === 'ready' ? (
                    <>
                      <a
                        className="flex items-center gap-1 text-[12px] text-ink-2 transition-colors hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                        href={api.reportFileURL(r.id, 'index.md')}
                        target="_blank"
                        rel="noreferrer"
                        title="下载报告正文 index.md"
                      >
                        <Download className="h-3 w-3" /> index.md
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
                  ) : r.status === 'draft' ? (
                    // checks.json is written when the run finishes, so a draft
                    // has nothing to open yet — a link here would 404.
                    <span className="text-[12px] text-ink-3">正文待生成</span>
                  ) : (
                    <a
                      className="flex items-center gap-1 text-[12px] text-ink-2 transition-colors hover:text-primary focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                      href={api.reportFileURL(r.id, 'checks.json')}
                      target="_blank"
                      rel="noreferrer"
                      title="正文不对外提供，只能看校验结果"
                    >
                      <FileText className="h-3 w-3" /> checks.json
                    </a>
                  )}
                </div>
              </li>
            ))}
          </ul>
        )}
      </Panel>

      {openedMissing && (
        <Callout tone="warning" className="mb-3" data-testid="report-not-found">
          <div className="font-medium">没有找到这份报告</div>
          <p className="mt-1 text-[12px] leading-relaxed">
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
        onOpenChange={(o) => !o && showReport(null, true)}
        onOpenFact={onOpenFact}
      />
    </Page>
  )
}

/** stale 徽标的悬停文字：报告引用里断言版本已变的结论，报告版本对账本版本。
 *  没有明细（服务端没算出条目）时返回 undefined，徽标保持无悬停。 */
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
      className="inline-flex shrink-0 items-center gap-0.5 rounded font-mono text-[11px] text-ink-3 underline-offset-2 transition-colors hover:text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
    >
      {id}
      <ArrowUpRight className="h-3 w-3" />
    </a>
  )
}

/**
 * A report body either arrives as markdown or as the server's reason for
 * withholding it. 409 is the delivery gate (still generating, checks failed,
 * ledger moved since generation) — reading it as a transport failure would hide
 * the gate, so the two outcomes stay distinct here.
 */
type ReportBody = { text: string; refused?: undefined } | { text?: undefined; refused: string }

function ReportSheet({
  report,
  onOpenChange,
  onOpenFact,
}: {
  report: ReportMeta | null
  onOpenChange: (v: boolean) => void
  onOpenFact?: (id: string) => void
}) {
  return (
    <DetailSheet
      open={!!report}
      onOpenChange={onOpenChange}
      size="2xl"
      header={
        <>
          <div className="zrcin-eyebrow">报告预览</div>
          <SheetTitle className="zrcin-break font-mono text-h4 leading-6">{report?.id}</SheetTitle>
          {/* The same caveat as the page header: a `?report=` deep link opens
              straight into this sheet, so the notice has to travel with it. */}
          <div data-testid="report-unfinished-preview" className="text-left">
            <Callout tone="warning">{UNFINISHED_REPORT_NOTE}</Callout>
          </div>
          {report && (
            <>
              <div className="flex flex-wrap items-center gap-2">
                <StatusIndicator compact status={statusKind(report.status)} label={statusLabel(report.status)} />
                <Badge size="sm" variant="secondary">
                  <span className="zrcin-nums font-mono">{report.findings}</span> 条结论
                </Badge>
              </div>
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1 font-mono text-[11px] leading-4 text-ink-3">
                <span className="zrcin-nums">生成 {fmtTime(report.created_at)}</span>
                {report.finished_at && <span className="zrcin-nums">完成 {fmtTime(report.finished_at)}</span>}
                {report.status === 'ready' ? (
                  <a
                    className="inline-flex items-center gap-1 text-ink-2 hover:text-primary"
                    href={api.reportFileURL(report.id, 'index.md')}
                    target="_blank"
                    rel="noreferrer"
                  >
                    <Download className="h-3 w-3" /> 下载 index.md
                  </a>
                ) : report.status === 'draft' ? (
                  <span>正文待生成</span>
                ) : (
                  <a
                    className="inline-flex items-center gap-1 text-ink-2 hover:text-primary"
                    href={api.reportFileURL(report.id, 'checks.json')}
                    target="_blank"
                    rel="noreferrer"
                  >
                    <FileText className="h-3 w-3" /> checks.json
                  </a>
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
          onOpenFact={onOpenFact}
        />
      )}
    </DetailSheet>
  )
}

function ReportSheetBody({ report, onOpenFact }: { report: ReportMeta; onOpenFact?: (id: string) => void }) {
  const doc = useLoad<ReportBody>(async () => {
    try {
      return { text: await api.reportFileText(report.id, 'index.md') }
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) return { refused: e.message }
      throw e
    }
  }, [report.id, report.status])
  const failedChecks = (report.checks ?? []).filter((c) => !c.ok)
  // Only a ready report has findings.json readable.
  const findings = useLoad<ReportFinding[]>(
    () => report.status === 'ready' ? api.reportFindings(report.id) : Promise.resolve([]),
    [report.id, report.status],
  )
  // 评分是漏洞库条目的操作员手工字段（docs/4zreport.md「评分」）：结论明细按
  // 来源事实 id 对到条目的 source_id，读侧 join 显示同一份分数与等级——只显
  // 示，不进 findings.json、不进报告模板、不进账本。读取失败不影响结论明细
  // 本身，只是不显示评分；同 Vulns 页一样按项目取一页（limit 200）。地址里
  // 没有项目时不取：project 缺省的查询是整库，同 id 的条目可能来自别的项目。
  const project = projectID()
  const vulns = useLoad<VulnEntry[]>(
    () => report.status === 'ready' && project
      ? api.vulns({ project, limit: 200 }).then((r) => r.vulns)
      : Promise.resolve([]),
    [report.id, report.status, project],
  )
  const vulnScore = new Map<string, { score: number; rating?: string }>()
  for (const v of vulns.data ?? []) {
    if ((v.cvss_score ?? 0) > 0 && v.source_id) {
      vulnScore.set(v.source_id, { score: v.cvss_score as number, rating: v.cvss_rating })
    }
  }

  return (
    <ScrollArea className="min-h-0 flex-1">
      <div className="px-5 py-4">
        {doc.loading && <SkeletonList count={6} />}
        {doc.error && (
          <Callout tone="destructive">
            {doc.error}
            <Button size="xs" variant="outline" className="ml-2" onClick={doc.reload}>
              重试
            </Button>
          </Callout>
        )}
        {doc.data?.refused && (
          <div className="space-y-3">
            <Callout tone="warning">
              <div className="font-medium">正文不对外提供</div>
              <p className="mt-1 leading-relaxed">{doc.data.refused}</p>
            </Callout>
            {failedChecks.length > 0 && (
              <div>
                <div className="zrcin-eyebrow mb-1.5">未通过的校验</div>
                <ul className="space-y-1">
                  {failedChecks.map((c, i) => (
                    <li key={i} className="flex items-start gap-1.5 text-[12px] leading-5">
                      <XCircle className="mt-0.5 h-3 w-3 shrink-0 text-destructive" />
                      <span className="font-mono text-ink">{c.rule}</span>
                      {c.detail && <span className="text-ink-3">{c.detail}</span>}
                    </li>
                  ))}
                </ul>
              </div>
            )}
            {report.status !== 'draft' && (
              <a
                className="inline-flex items-center gap-1 text-[12px] text-ink-2 hover:text-primary"
                href={api.reportFileURL(report.id, 'checks.json')}
                target="_blank"
                rel="noreferrer"
              >
                <FileText className="h-3 w-3" /> 查看完整校验结果 checks.json
              </a>
            )}
          </div>
        )}
        {doc.data?.text && (
          <div className="space-y-4">
            {report.status === 'ready' && (findings.data?.length ?? 0) > 0 && (
              <section className="space-y-2" aria-label="报告条目">
                <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                  <h3 className="zrcin-section-title">条目</h3>
                  <span className="zrcin-nums font-mono text-[11px] text-ink-3">{findings.data?.length ?? 0} 条</span>
                  <span className="text-[11px] text-ink-3">描述 · 复现方式 · 证据文件 · 核验记录</span>
                </div>
                <ul className="space-y-2">
                  {(findings.data ?? []).map((finding, index) => (
                    <ReportFindingItem
                      key={finding.fact || index}
                      finding={finding}
                      reportID={report.id}
                      cvss={finding.fact ? vulnScore.get(finding.fact) : undefined}
                      onOpenFact={onOpenFact}
                    />
                  ))}
                </ul>
                {findings.error && (
                  <p className="text-[11px] leading-relaxed text-ink-3">
                    条目明细读取失败（{findings.error}）；正文仍按上面显示。
                  </p>
                )}
              </section>
            )}
            <MiniMarkdown text={doc.data.text} />
          </div>
        )}
      </div>
    </ScrollArea>
  )
}

/**
 * One report row, rendered as the narrowed deliverable: description, how to
 * reproduce it, the evidence files the report copied, and the assertion's review
 * record. No grade of its own — the only score is the source fact's library
 * entry (operator-maintained, joined read-side by `cvss`), shown with the same
 * rendering the library detail uses. A finding without an entry or a vector
 * shows nothing, never a placeholder.
 */
function ReportFindingItem({
  finding,
  reportID,
  cvss,
  onOpenFact,
}: {
  finding: ReportFinding
  reportID: string
  /** 漏洞库条目的评分（按 finding.fact 对 source_id 读侧 join），无条目或缺向量时缺省。 */
  cvss?: { score: number; rating?: string }
  onOpenFact?: (id: string) => void
}) {
  const evidence = finding.evidence ?? []
  const review = finding.review
  return (
    <li className="rounded-lg border border-hairline px-3 py-2.5" data-testid="report-finding">
      <div className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
        <span className="zrcin-break min-w-0 flex-1 text-ui font-medium leading-5 text-ink">
          {finding.title || finding.fact || '（没有标题）'}
        </span>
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
        <span className="shrink-0 text-[11px] text-ink-3">
          {finding.fact_claim_version ? `断言 v${finding.fact_claim_version}` : '断言版本未知'}
        </span>
      </div>
      <dl className="mt-1.5 space-y-1 text-[12px] leading-5">
        <div className="flex flex-wrap gap-x-2">
          <dt className="shrink-0 text-ink-3">描述</dt>
          <dd className="zrcin-break min-w-0 flex-1 text-ink-2">{finding.description || '（未写描述）'}</dd>
        </div>
        <div className="flex flex-wrap gap-x-2">
          <dt className="shrink-0 text-ink-3">复现方式</dt>
          <dd className="zrcin-break min-w-0 flex-1 text-ink-2">{finding.reproduction || '（未写复现方式）'}</dd>
        </div>
        <div className="flex flex-wrap items-baseline gap-x-2">
          <dt className="shrink-0 text-ink-3">证据文件</dt>
          <dd className="min-w-0 flex-1">
            {evidence.length === 0 ? (
              <span className="text-ink-3">（没有引用证据文件）</span>
            ) : (
              <span className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                {evidence.map((path) => (
                  <a
                    key={path}
                    className="zrcin-break inline-flex items-center gap-1 font-mono text-[11px] text-ink-2 underline-offset-2 hover:text-primary hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                    href={api.reportFileURL(reportID, path)}
                    target="_blank"
                    rel="noreferrer"
                    title={path}
                  >
                    <FileText className="h-3 w-3" /> {evidenceFileName(path)}
                  </a>
                ))}
              </span>
            )}
          </dd>
        </div>
        <div className="flex flex-wrap items-baseline gap-x-2">
          <dt className="shrink-0 text-ink-3">核验记录</dt>
          <dd className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-2 gap-y-1">
            {review ? (
              <>
                <StatusIndicator compact status={statusKind(review.verdict)} label={reviewVerdictWord(review)} />
                <span className="zrcin-nums font-mono text-[11px] text-ink-3">{fmtTime(review.at)}</span>
                <span className="text-[11px] text-ink-3">
                  {review.claim_version ? `断言 v${review.claim_version}` : '断言版本未记录'}
                </span>
                {review.verifier_run && (
                  <span className="zrcin-break font-mono text-[11px] text-ink-3">运行 {review.verifier_run}</span>
                )}
                {review.by && <span className="text-[11px] text-ink-3">由 {review.by}</span>}
                {review.notes && (
                  <span className="zrcin-break basis-full text-[11px] leading-relaxed text-ink-3">{review.notes}</span>
                )}
              </>
            ) : (
              <span className="text-ink-3">尚无核验记录</span>
            )}
          </dd>
        </div>
      </dl>
    </li>
  )
}

/** The verdict stays a word (`pass` / `needs_evidence` / `reject`): the badge
 *  adds the operator-facing translation but never replaces the recorded value. */
function reviewVerdictWord(review: ReviewRecord): string {
  return `${review.verdict}（${statusLabel(review.verdict)}）`
}

/** Evidence paths are report-relative (`evidence/<id>-<name>`); the link keeps
 *  the whole path in `title` while the label shows the file name. */
function evidenceFileName(path: string): string {
  return path.split('/').filter(Boolean).pop() ?? path
}
