import { Check } from 'lucide-react'
import { cn } from '@cyber/theme'

export interface StepItem {
  id: string
  label: string
}

/**
 * Numbered progress rail for a multi-step form. Steps already visited are
 * clickable (back only); later steps stay inert so the operator cannot skip a
 * required block. State is carried by `aria-current="step"` plus the number,
 * not by colour alone: done steps swap the digit for a check.
 */
export function Steps({
  items,
  current,
  onSelect,
  label = '步骤',
  className,
}: {
  items: readonly StepItem[]
  current: number
  onSelect?: (index: number) => void
  label?: string
  className?: string
}) {
  return (
    <ol aria-label={label} className={cn('flex items-center gap-1.5', className)}>
      {items.map((item, index) => {
        const done = index < current
        const active = index === current
        const clickable = done && Boolean(onSelect)
        const marker = (
          <>
            <span
              className={cn(
                'flex size-5 shrink-0 items-center justify-center rounded-full border font-mono text-meta leading-none transition-colors',
                active
                  ? 'border-primary/60 bg-primary/12 text-primary'
                  : done
                    ? 'border-primary/30 bg-primary/10 text-primary'
                    : 'border-hairline text-ink-3',
              )}
            >
              {done ? <Check aria-hidden="true" className="size-3" /> : index + 1}
            </span>
            <span className={cn('truncate text-caption', active || done ? 'text-ink' : 'text-ink-3')}>{item.label}</span>
          </>
        )
        return (
          <li key={item.id} className="flex min-w-0 flex-1 items-center gap-1.5">
            {clickable ? (
              <button
                type="button"
                onClick={() => onSelect?.(index)}
                className="flex min-w-0 items-center gap-1.5 rounded-md px-1 py-0.5 text-left transition-colors hover:bg-surface-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
              >
                {marker}
              </button>
            ) : (
              <span
                aria-current={active ? 'step' : undefined}
                className="flex min-w-0 items-center gap-1.5 px-1 py-0.5"
              >
                {marker}
              </span>
            )}
            {index < items.length - 1 && <span aria-hidden="true" className="h-px min-w-2 flex-1 bg-hairline" />}
          </li>
        )
      })}
    </ol>
  )
}
