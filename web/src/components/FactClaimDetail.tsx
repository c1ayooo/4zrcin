// Fact detail: assertion identity and review provenance.
//
// A fact row has no verification state: it is present or withdrawn, and each
// independent review is an append-only record that proves one assertion
// version. This component shows both sides side by side and calls out the state
// a single badge would hide — "a pass reviewed an older assertion, the current
// assertion has no record". The records are derived from reviews[] +
// fact.claim_version (lib/claim.ts); no backend field is invented.
//
// Visual role: a supporting detail block, not a page. It uses the quiet half of
// the type ramp (11–12px, ink-2/ink-3) so the fact title above it keeps the
// weight, and every review is one flat hairline row instead of a stack of cards.
import { useMemo } from 'react'
import { RotateCcw } from 'lucide-react'
import { Badge, Button, Callout, StatusIndicator } from '@cyber/ui'
import { fmtTime, statusKind, statusLabel } from '@/lib/format'
import {
  claimReviewSummary,
  claimVersionLabel,
  reviewCoversCurrentClaim,
  reviewVersionLabel,
  sortReviewsNewestFirst,
} from '@/lib/claim'
import type { Fact, FactRetest, FactReview } from '@/lib/types'

export function FactClaimDetail({
  fact,
  reviews = [],
  onPreviewEvidenceByID,
  retest,
  retestBusy = false,
  onRetest,
}: {
  fact: Fact
  reviews?: FactReview[]
  /** 打开一条证据原文的现有预览入口（面板持有证据行与预览状态）；缺省时
   *  命中行不显示入口。 */
  onPreviewEvidenceByID?: (evidenceID: string) => void
  /** 最新一次复测的台账行；缺省 = 还没有复测过。 */
  retest?: FactRetest | null
  retestBusy?: boolean
  onRetest?: () => void
}) {
  const summary = useMemo(() => claimReviewSummary(fact, reviews), [fact, reviews])
  const sortedReviews = useMemo(() => sortReviewsNewestFirst(reviews), [reviews])
  const needsAttention =
    summary.state === 'stale' || summary.state === 'changed' || summary.state === 'unbound'

  return (
    <div className="space-y-2.5" data-fact-claim-detail>
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="zrcin-eyebrow">断言与核验记录</span>
        <Badge
          size="sm"
          variant="secondary"
          title="claim_version：断言内容每次变化 +1；只改标签/来源等展示信息不变版本"
        >
          断言 {claimVersionLabel(summary.version)}
        </Badge>
        <Badge
          size="sm"
          variant={
            summary.state === 'pass'
              ? 'success'
              : summary.state === 'reject'
                ? 'danger'
                : summary.state === 'needs_evidence'
                  ? 'warning'
                  : needsAttention
                    ? 'warning'
                    : 'muted'
          }
        >
          {summary.label}
        </Badge>
      </div>

      {needsAttention ? (
        <Callout tone="warning">{summary.detail}</Callout>
      ) : summary.detail ? (
        <div className="text-[12px] leading-relaxed text-ink-2">{summary.detail}</div>
      ) : null}

      {fact.withdrawn && (
        <Callout tone="warning">
          撤回理由：{fact.retraction_reason || '未记录'}
          {fact.retracted_by ? ` · ${fact.retracted_by}` : ''}
          {fact.retracted_at ? ` · ${fmtTime(fact.retracted_at)}` : ''}
        </Callout>
      )}

      <div className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 text-[12px]">
        <ClaimMeta
          label="声明"
          value={fact.declaration_id || '未记录'}
          mono
          title={fact.declaration_id || '这条事实没有声明身份（旧写入或派生事实）'}
        />
        <ClaimMeta
          label="观察于"
          value={fact.observed_at ? fmtTime(fact.observed_at) : '未记录'}
          title="observed_at：观察发生的时刻，不是入账时刻"
        />
        <ClaimMeta
          label="执行现场"
          value={fact.execution_context_ref || '未记录'}
          mono
          title={fact.execution_context_ref || '没有记录执行现场引用'}
        />
        <ClaimMeta
          label="断言指纹"
          value={fact.claim_hash ? `${fact.claim_hash.slice(0, 12)}…` : '未记录'}
          mono
          title={fact.claim_hash || '没有记录断言指纹'}
        />
      </div>

      <div className="flex flex-wrap items-center gap-2 border-t border-hairline pt-2.5">
        <span className="zrcin-eyebrow">核验记录（{sortedReviews.length}）</span>
        {summary.proved && (
          <span className="font-mono text-[11px] zrcin-nums text-ink-3" title="最近一次通过结论所证明的断言版本">
            最近通过 {reviewVersionLabel(summary.proved.review)}
          </span>
        )}
        {retest && <RetestBadge retest={retest} />}
        {onRetest && (
          <Button
            size="sm"
            variant="outline"
            className="ml-auto"
            disabled={retestBusy || retest?.status === 'in_progress'}
            loading={retestBusy}
            loadingLabel="排队中"
            onClick={onRetest}
          >
            <RotateCcw aria-hidden="true" className="h-3.5 w-3.5" />
            发起复测
          </Button>
        )}
      </div>
      {sortedReviews.length === 0 ? (
        <div className="text-[12px] text-ink-3">没有核验记录</div>
      ) : (
        <div className="space-y-1.5">
          {sortedReviews.map((review) => {
            const covers = reviewCoversCurrentClaim(review, fact)
            return (
              <div
                key={review.id}
                className="rounded-md border border-hairline bg-surface-2/40 px-2.5 py-1.5"
              >
                <div className="flex flex-wrap items-center gap-1.5">
                  <StatusIndicator
                    compact
                    status={statusKind(review.verdict)}
                    label={statusLabel(review.verdict)}
                    className="shrink-0"
                  />
                  <Badge
                    size="sm"
                    variant={covers ? 'primary' : 'muted'}
                    title={covers ? '这条复核证明的就是当前断言' : '这条复核证明的是更早的断言版本'}
                  >
                    证明 {reviewVersionLabel(review)}
                  </Badge>
                  {!covers && (
                    <Badge size="sm" variant="warning">
                      旧断言
                    </Badge>
                  )}
                  <span className="ml-auto font-mono text-[11px] zrcin-nums text-ink-3">
                    {fmtTime(review.created_at)}
                  </span>
                </div>
                {review.notes && (
                  <div className="zrcin-break mt-1 text-[12px] leading-relaxed text-ink-2">
                    {review.notes}
                  </div>
                )}
                {review.verifier_run && (
                  <div className="truncate font-mono text-[11px] text-ink-3" title={review.verifier_run}>
                    复核 run {review.verifier_run}
                  </div>
                )}
                {review.quote_check && review.quote_check.items.length > 0 && (
                  <div role="list" aria-label="引用核验" className="mt-1 space-y-0.5 border-t border-hairline pt-1">
                    {review.quote_check.items.map((item, i) => (
                      <div key={i} role="listitem" className="flex min-w-0 items-center gap-1.5">
                        <code
                          className="zrcin-break min-w-0 flex-1 truncate font-mono text-meta text-ink-2"
                          title={item.quote}
                        >
                          {item.quote}
                        </code>
                        <Badge size="sm" variant={quoteVariant(item.verdict)} title={quoteTitle(item.verdict)}>
                          {quoteLabel(item.verdict)}
                        </Badge>
                        {item.verdict === 'matched' && item.evidence_id && onPreviewEvidenceByID && (
                          <button
                            type="button"
                            onClick={() => onPreviewEvidenceByID(item.evidence_id!)}
                            title="打开命中的证据原文"
                            className="shrink-0 font-mono text-meta text-ink-3 underline-offset-2 transition-colors hover:text-primary hover:underline"
                          >
                            证据
                          </button>
                        )}
                      </div>
                    ))}
                  </div>
                )}
              </div>
            )
          })}
        </div>
      )}
    </div>
  )
}

/** 引用核验结论的语义色与文案：判定结果是语义色，不是装饰（UI DESIGN.md §2）。
 *  未核验（无可比对证据或引用本身不可核验）不是失败，用 muted。 */
function quoteVariant(verdict: string): 'success' | 'danger' | 'muted' {
  switch (verdict) {
    case 'matched':
      return 'success'
    case 'unmatched':
      return 'danger'
    default:
      return 'muted'
  }
}

function quoteLabel(verdict: string): string {
  switch (verdict) {
    case 'matched':
      return '匹配'
    case 'unmatched':
      return '未匹配'
    case 'not_checked':
      return '未核验'
    default:
      return verdict
  }
}

function quoteTitle(verdict: string): string {
  switch (verdict) {
    case 'matched':
      return '逐字定位到证据正文'
    case 'unmatched':
      return '证据里找不到这段原文'
    default:
      return '没有可比对的证据，或引用本身不可核验'
  }
}

function ClaimMeta({
  label,
  value,
  mono = false,
  title,
}: {
  label: string
  value: string
  mono?: boolean
  title?: string
}) {
  return (
    <>
      <span className="text-[11px] leading-5 text-ink-3" title={title}>
        {label}
      </span>
      <span
        className={`zrcin-break min-w-0 text-[12px] leading-5 text-ink-2 ${mono ? 'font-mono' : ''}`}
        title={title}
      >
        {value}
      </span>
    </>
  )
}

/** 复测状态徽标：进行中是过程态（info），仍可复现与已修复是判定（danger/
 *  success），无法确认是缺材料（muted）——与引用核验、核验记录的语义色同源。 */
function RetestBadge({ retest }: { retest: FactRetest }) {
  const meta: Record<string, { variant: 'info' | 'danger' | 'success' | 'muted'; label: string; title: string }> = {
    in_progress: { variant: 'info', label: '复测中', title: '复测运行尚未出结论' },
    reproduced: { variant: 'danger', label: '仍可复现', title: '复测结论：按原样仍可复现' },
    fixed: { variant: 'success', label: '已修复', title: '复测结论：复现失败，指向修复生效' },
    inconclusive: { variant: 'muted', label: '无法确认', title: '复测结论：无法执行或无法判断' },
  }
  const hit = meta[retest.status] ?? { variant: 'muted' as const, label: retest.status, title: retest.status }
  const changed = retest.assertion_changed ? '；发起后断言已变，结论绑定发起时的版本' : ''
  return (
    <Badge size="sm" variant={hit.variant} title={`${hit.title}${changed}`}>
      {hit.label}
    </Badge>
  )
}
