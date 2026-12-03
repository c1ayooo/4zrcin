import { Callout } from '@cyber/ui'
import { cancelCauseText, runCancelReason, stopActorLabel } from '@/lib/format'
import type { Run } from '@/lib/types'

/**
 * Why a pending direction carries stop fields: either an actor stopped it
 * (`stopped_by` non-empty) or its last run failed (`stopped_by` empty,
 * `stopped_reason` non-empty). When the latest run was canceled, its structured
 * cancel cause + exit_reason supply the body; otherwise `stopped_reason` is
 * shown verbatim.
 */
export function CancelReasonCallout({
  run,
  stoppedBy,
  stoppedReason,
}: {
  run?: Run
  stoppedBy?: string
  stoppedReason?: string
}) {
  const who = stopActorLabel(stoppedBy)
  const reasonText = stoppedReason?.trim() ?? ''
  const lastRunFailed = !who && Boolean(reasonText)
  const heading = lastRunFailed ? '上一轮运行失败' : who ? `已停止 · ${who}` : '停止原因'
  const body = run
    ? runCancelReason(run)
    : reasonText || (who ? '已停止（原因未记录）' : '原因未记录')
  const title = run ? cancelCauseText(run.cancel_cause) : reasonText
  return (
    <Callout tone="warning" className="leading-relaxed">
      {/* 标签单独一行、正文独占整行宽：并排双列会把操作员原话切成每行六七个字。 */}
      <div className="min-w-0">
        <div className="text-[11px] font-semibold text-warning">{heading}</div>
        <div className="saker-break mt-1 text-[12px] leading-relaxed text-ink-2" title={title}>
          {body}
        </div>
      </div>
    </Callout>
  )
}
