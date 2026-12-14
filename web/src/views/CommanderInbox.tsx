// 决策页的「待你处理」tab。收件箱原来挂在概览页，操作员按「要处理的都在决策里」
// 使用，所以随决策页一起走；读取仍是 shell 的那一次 operator-inbox 轮询，这里只
// 渲染，不另发请求。
//
// 四种状态照旧：有待办、没有待办、读取失败、还没读到。读取失败不能消失——块没了
// 会被读成「没有工作」，这是操作员唯一会得出的错误结论。

import { Callout, SkeletonCard } from '@cyber/ui'
import { CircleAlert, Inbox } from 'lucide-react'
import { Page } from '@/components/Page'
import { OperatorInboxCard } from '@/components/OperatorInboxCard'
import type { AsyncState } from '@/lib/hooks'
import type { OperatorInbox } from '@/lib/types'

export function CommanderInbox({
  inbox,
  onNavigate,
  onLocateGuardrail,
  onOpenIntent,
  onOpenRun,
  onOpenAuthorization,
  onOpenGoal,
}: {
  inbox: AsyncState<OperatorInbox>
  onNavigate: (view: string) => void
  onLocateGuardrail?: (target: { callID: string; sessionID: string }) => void
  onOpenIntent?: (intentID: string) => void
  onOpenRun?: (runID: string) => void
  onOpenAuthorization?: (requestID: string) => void
  onOpenGoal?: (goalID: string) => void
}) {
  const data = inbox.data
  // The card's own row count and the badge's number come from the same read:
  // `summary.total` when the backend sent one, otherwise the legacy `total`.
  const actionable = (data?.summary?.total ?? data?.total ?? 0) > 0 || Boolean(data?.guardrail)

  return (
    <Page title="待你处理">
      <section aria-label="待你处理" data-testid="commander-pending" className="flex flex-col gap-2">
        {inbox.error && (
          <Callout tone="warning" icon={<CircleAlert className="h-4 w-4" />}>
            <span className="text-caption leading-relaxed" data-testid="commander-pending-error">
              待办读取失败：<span className="zrcin-break">{inbox.error}</span>
              {data ? '；下面是上次读到的结果，可能已经过期。' : '；还没有成功读到过待办，这不等于没有待办。'}
            </span>
          </Callout>
        )}
        {data && actionable && (
          <OperatorInboxCard
            inbox={data}
            onNavigate={onNavigate}
            onChanged={inbox.reload}
            onLocateGuardrail={onLocateGuardrail}
            onOpenIntent={onOpenIntent}
            onOpenRun={onOpenRun}
            onOpenAuthorization={onOpenAuthorization}
            onOpenGoal={onOpenGoal}
          />
        )}
        {data && !actionable && !inbox.error && (
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1 rounded-xl border border-hairline bg-surface-2/30 px-4 py-2.5">
            <Inbox className="h-4 w-4 shrink-0 text-ink-3" aria-hidden="true" />
            <span className="text-caption font-medium text-ink-2">待你处理</span>
            <span className="text-caption text-ink-3">
              没有待办：授权请求、交接、失效的验收回执和运行告警都是空的。
            </span>
            <span className="ml-auto text-meta text-ink-3">{guardrailNote(data)}</span>
          </div>
        )}
        {!data && inbox.loading && <SkeletonCard />}
      </section>
    </Page>
  )
}

/** Tool approval is one inbox category, and its unknown states must not read as
 *  "zero pending": 尚未查询 is not 没有待审批, and 不可用 is a configuration
 *  state rather than an error. The label comes from the summary category, the
 *  single read the badge and the detail list also use. */
function guardrailNote(inbox: OperatorInbox): string {
  const category = inbox.summary?.categories.find((entry) => entry.kind === 'guardrail')
  if (!category) return '工具审批：本次读取未返回状态'
  switch (category.state) {
    case 'never_checked':
      return '工具审批：尚未查询'
    case 'unavailable':
      return `工具审批：不可用${category.reason ? `（${category.reason}）` : ''}`
    case 'ok':
      return `工具审批：${category.count} 项待审批`
    default:
      return '工具审批：没有待审批'
  }
}
