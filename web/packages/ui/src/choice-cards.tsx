import { useRef, type KeyboardEvent, type ReactNode } from 'react'
import type { LucideIcon } from 'lucide-react'
import { cn } from '@cyber/theme'

export interface ChoiceCardOption {
  value: string
  title: string
  description?: string
  icon?: LucideIcon
  badge?: ReactNode
  /** Extra DOM attributes for the card (test hooks, analytics). */
  attributes?: Record<string, string>
}

/**
 * Radio cards for a small, exclusive choice. A card carries an icon, a title and
 * one line of what the choice does, so the value is readable without a label
 * sentence above it. Arrow keys move the selection (roving tabIndex), matching
 * a native radio group; the card itself is the target, so there is no separate
 * dot to hit.
 */
export function ChoiceCards({
  options,
  value,
  onChange,
  label,
  columns = 2,
  className,
}: {
  options: readonly ChoiceCardOption[]
  value: string
  onChange: (value: string) => void
  label: string
  columns?: 1 | 2
  className?: string
}) {
  const refs = useRef<Array<HTMLButtonElement | null>>([])
  const activeIndex = Math.max(
    0,
    options.findIndex((option) => option.value === value),
  )

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    const delta = event.key === 'ArrowRight' || event.key === 'ArrowDown' ? 1 : event.key === 'ArrowLeft' || event.key === 'ArrowUp' ? -1 : 0
    if (!delta) return
    event.preventDefault()
    const next = (activeIndex + delta + options.length) % options.length
    onChange(options[next]!.value)
    refs.current[next]?.focus()
  }

  return (
    <div
      role="radiogroup"
      aria-label={label}
      onKeyDown={onKeyDown}
      className={cn('grid gap-2', columns === 2 && 'sm:grid-cols-2', className)}
    >
      {options.map((option, index) => {
        const selected = option.value === value
        const Icon = option.icon
        return (
          <button
            key={option.value}
            ref={(node) => {
              refs.current[index] = node
            }}
            type="button"
            role="radio"
            aria-checked={selected}
            tabIndex={index === activeIndex ? 0 : -1}
            {...option.attributes}
            onClick={() => onChange(option.value)}
            className={cn(
              'flex min-w-0 items-start gap-3 rounded-lg border p-3 text-left transition-colors',
              'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50',
              selected
                ? 'border-primary/50 bg-primary/[0.06]'
                : 'border-hairline bg-surface-2/30 hover:border-ink-3/40 hover:bg-surface-2/60',
            )}
          >
            {Icon && (
              <span
                className={cn(
                  'mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-md border transition-colors',
                  selected ? 'border-primary/30 bg-primary/10 text-primary' : 'border-hairline bg-surface-1 text-ink-3',
                )}
              >
                <Icon aria-hidden="true" className="size-4" />
              </span>
            )}
            <span className="min-w-0 flex-1">
              <span className="flex flex-wrap items-center gap-2 text-ui font-medium text-ink">
                {option.title}
                {option.badge}
              </span>
              {option.description && (
                <span className="mt-0.5 block text-meta leading-4 text-ink-3">{option.description}</span>
              )}
            </span>
          </button>
        )
      })}
    </div>
  )
}
