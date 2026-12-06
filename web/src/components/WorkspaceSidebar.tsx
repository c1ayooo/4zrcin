import { useId, type ReactNode } from 'react'
import { ChevronDown } from 'lucide-react'
import { cn } from '@cyber/theme'
import { Button } from '@cyber/ui'

/** A side pane beside the main content, with a disclosure in single-column layouts.
 *  className lands on the root div — the row flex container's direct child — so
 *  percentage widths (26% of the row) have a determinate basis here; inside the
 *  children there is none. */
export function WorkspaceSidebar({ label, summary, expanded, onToggle, className, children }: {
  label: string
  summary?: ReactNode
  expanded: boolean
  onToggle: () => void
  className?: string
  children: ReactNode
}) {
  const contentID = useId()

  return (
    <div className={cn('flex min-h-0 min-w-0 shrink-0 flex-col gap-2', className)}>
      <Button
        size="sm"
        variant="outline"
        aria-expanded={expanded}
        aria-controls={contentID}
        onClick={onToggle}
        className="h-9 w-full justify-start gap-2 rounded-lg bg-card text-left @3xl:hidden"
      >
        <span className="min-w-0 flex-1 truncate">{label}</span>
        {summary && <span className="zrcin-nums truncate text-[11px] text-ink-3">{summary}</span>}
        <ChevronDown aria-hidden="true" className={cn('size-4 shrink-0 text-ink-3', expanded && 'rotate-180')} />
      </Button>
      <div id={contentID} className={cn('min-h-0 flex-1 flex-col gap-3 @3xl:flex', expanded ? 'flex' : 'hidden')}>
        {children}
      </div>
    </div>
  )
}
