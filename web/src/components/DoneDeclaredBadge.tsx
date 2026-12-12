import { Badge } from '@cyber/ui'

import { doneDeclaredByLabel, doneDeclaredDetail, doneReceiptGrade, doneReceiptMarker } from '@/lib/settle'
import type { Intent } from '@/lib/types'

type DeclaredDone = Pick<
  Intent,
  | 'status'
  | 'done_declared_by'
  | 'done_note'
  | 'done_fact_ids'
  | 'done_run_ids'
  | 'done_at'
  | 'done_fact_claims'
  | 'done_receipt_stale'
  | 'done_receipt_changed'
  | 'done_receipt_partial'
>

/**
 * The provenance chip for a declared completion. It sits beside 完成 instead of
 * replacing it: the status is still `done`, but who decided it is the part a
 * reader must not guess. Hover names the note and the cited facts/runs, with the
 * claim version each had at settlement. A later correction or a loss of the
 * material behind a cited claim turns the chip into a warning marker instead of
 * rewriting the receipt.
 *
 * The chip belongs to the completed turn only: a retried or continued direction
 * is pending again, and an older declared completion must not ride
 * along (the settle note stays in the history for audit).
 */
export function DoneDeclaredBadge({ intent, className }: { intent?: DeclaredDone | null; className?: string }) {
  if (!intent?.done_declared_by || (intent.status && intent.status !== 'done')) return null
  const label = doneDeclaredByLabel(intent.done_declared_by)
  const marker = doneReceiptMarker(intent)
  const detail = doneDeclaredDetail(intent)
  return (
    <Badge
      size="sm"
      variant={doneReceiptGrade(intent) === 'intact' ? 'outline' : 'warning'}
      className={className}
      title={detail || label}
    >
      {label}
      {marker ? ` · ${marker}` : ''}
    </Badge>
  )
}
