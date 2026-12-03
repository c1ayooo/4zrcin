// DOM tint for intent statuses.
//
// The inspector and node panel use the same semantic tokens as the canvas.
import type { Intent } from '../lib/types.ts'

/** Chip classes (border + tint + text) for one intent status. */
export const INTENT_STATUS_TINT: Record<string, string> = {
  // Pre-run / waiting family: no live work yet.
  pending: 'border-warning/20 bg-warning/12 text-warning',
  waiting: 'border-warning/20 bg-warning/12 text-warning',
  running: 'border-primary/25 bg-primary/12 text-primary',
  done: 'border-success/20 bg-success/12 text-success',
  parked: 'border-border bg-surface-2 text-ink-3',
}

/** The matching leading-dot class. */
export const INTENT_STATUS_DOT: Record<string, string> = {
  pending: 'bg-warning',
  waiting: 'bg-warning',
  running: 'bg-primary',
  done: 'bg-success',
  parked: 'bg-ink-3',
}

/** The chip for a stopped pending intent (stopped_by or last-run failure). */
const INTENT_STOPPED_TINT = 'border-stopped/25 bg-stopped/12 text-stopped'
const INTENT_STOPPED_DOT = 'bg-stopped'

/** Short label the graph surfaces use for a stopped pending direction. */
export const INTENT_STOPPED_LABEL = '已停止'

/**
 * A pending direction carrying `stopped_by` or `stopped_reason` is out of
 * automatic dispatch until an explicit run / retry / continue clears the fields.
 * A parked direction is not in this state — its own status is `parked`.
 */
export function intentStopped(
  intent?: Pick<Intent, 'status' | 'stopped_by' | 'stopped_reason'>,
): boolean {
  return intent?.status === 'pending' && Boolean(intent.stopped_by || intent.stopped_reason)
}

export function intentStatusTint(status?: string, stopped?: boolean): string | undefined {
  if (!status) return undefined
  if (stopped && status === 'pending') return INTENT_STOPPED_TINT
  return INTENT_STATUS_TINT[status]
}

export function intentStatusDot(status?: string, stopped?: boolean): string | undefined {
  if (!status) return undefined
  if (stopped && status === 'pending') return INTENT_STOPPED_DOT
  return INTENT_STATUS_DOT[status]
}
