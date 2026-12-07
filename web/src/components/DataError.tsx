import { TriangleAlert } from 'lucide-react'
import { Button, Callout } from '@cyber/ui'

/**
 * A load failure with one retry action — the error block every list page
 * wrote by hand. `title` prefixes the message ("态势读不出来：" style); the
 * error string itself stays caller-owned. The retry button disables while
 * the read is in flight.
 */
export function DataError({
  error,
  onRetry,
  busy,
  title,
  className,
}: {
  error: string
  onRetry: () => void
  busy?: boolean
  title?: string
  className?: string
}) {
  return (
    <div role="alert" className={className}>
      <Callout tone="destructive" icon={<TriangleAlert className="h-4 w-4" />}>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <span className="min-w-0 zrcin-break">{title ? `${title}：${error}` : error}</span>
          <Button size="xs" variant="outline" disabled={busy} onClick={onRetry}>重试</Button>
        </div>
      </Callout>
    </div>
  )
}
