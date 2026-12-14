import { useMemo, useRef, useState, type KeyboardEvent } from 'react'
import { Check, Search, X } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'
import { cn } from '@cyber/theme'
import { Input } from './input'
import { Popover, PopoverContent, PopoverTrigger } from './popover'

export interface TagPickerOption {
  value: string
  label: string
  description?: string
  icon?: LucideIcon
}

/**
 * Multi-select over a potentially long list: a search box opens a filtered list,
 * every pick lands as a removable tag. Built for skills and nodes, where the
 * checkbox list used to grow past the dialog. Search matches label and
 * description; Enter takes the first match, Backspace on an empty query removes
 * the last tag.
 */
export function TagPicker({
  options,
  selected,
  onChange,
  placeholder = '搜索',
  emptyText = '没有匹配',
  label,
  disabled,
  className,
  id,
  'aria-describedby': describedBy,
}: {
  options: readonly TagPickerOption[]
  selected: readonly string[]
  onChange: (next: string[]) => void
  placeholder?: string
  emptyText?: string
  label: string
  disabled?: boolean
  className?: string
  /** Set by a wrapping Field: the trigger carries the id and description. */
  id?: string
  'aria-describedby'?: string
}) {
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState('')
  const searchRef = useRef<HTMLInputElement>(null)

  const matches = useMemo(() => {
    const needle = query.trim().toLowerCase()
    if (!needle) return options
    return options.filter(
      (option) =>
        option.label.toLowerCase().includes(needle) || (option.description ?? '').toLowerCase().includes(needle),
    )
  }, [options, query])

  const chosen = selected
    .map((value) => options.find((option) => option.value === value))
    .filter((option): option is TagPickerOption => Boolean(option))

  function toggle(value: string) {
    onChange(selected.includes(value) ? selected.filter((item) => item !== value) : [...selected, value])
  }

  function onSearchKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key === 'Enter') {
      event.preventDefault()
      const first = matches[0]
      if (first) toggle(first.value)
    } else if (event.key === 'Backspace' && !query && selected.length > 0) {
      event.preventDefault()
      onChange(selected.slice(0, -1))
    }
  }

  return (
    <div className={cn('space-y-1.5', className)}>
      <Popover
        open={open}
        onOpenChange={(next) => {
          setOpen(next)
          if (!next) setQuery('')
        }}
      >
        <PopoverTrigger asChild>
          <button
            type="button"
            id={id}
            aria-haspopup="listbox"
            aria-expanded={open}
            aria-label={label}
            aria-describedby={describedBy}
            disabled={disabled}
            className={cn(
              'flex w-full items-center gap-2 rounded-md border border-input bg-surface-2/50 px-2 text-left text-ui text-ink transition-colors',
              'h-[var(--zrcin-control,36px)] hover:border-ink-3/40',
              'focus-visible:border-ring/60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50',
              'disabled:cursor-not-allowed disabled:opacity-40',
            )}
          >
            <Search aria-hidden="true" className="size-3.5 shrink-0 text-ink-3" />
            <span className={cn('min-w-0 flex-1 truncate', chosen.length === 0 && 'text-ink-3')}>
              {chosen.length > 0 ? `已选 ${chosen.length} 项` : placeholder}
            </span>
            {selected.length > 0 && (
              <span className="font-mono text-meta text-ink-3">{selected.length}</span>
            )}
          </button>
        </PopoverTrigger>
        <PopoverContent align="start" className="w-[var(--radix-popover-trigger-width)] p-1.5" onOpenAutoFocus={() => searchRef.current?.focus()}>
          <Input
            ref={searchRef}
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            onKeyDown={onSearchKeyDown}
            placeholder={placeholder}
            aria-label={`${label}：搜索`}
            className="mb-1 h-[var(--zrcin-control-sm,32px)] text-caption"
            autoComplete="off"
            spellCheck={false}
          />
          {matches.length === 0 ? (
            <p className="px-2 py-3 text-caption text-ink-3">{emptyText}</p>
          ) : (
            <ul role="listbox" aria-multiselectable="true" aria-label={label} className="max-h-60 overflow-y-auto overscroll-contain">
              {matches.map((option) => {
                const active = selected.includes(option.value)
                const Icon = option.icon
                return (
                  <li key={option.value} role="option" aria-selected={active}>
                    <button
                      type="button"
                      onClick={() => toggle(option.value)}
                      className={cn(
                        'flex w-full items-start gap-2 rounded-md px-2 py-1.5 text-left transition-colors',
                        'hover:bg-surface-2 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50',
                      )}
                    >
                      <span
                        className={cn(
                          'mt-0.5 flex size-6 shrink-0 items-center justify-center rounded border text-meta transition-colors',
                          active ? 'border-primary/40 bg-primary/10 text-primary' : 'border-hairline bg-surface-1 text-ink-3',
                        )}
                      >
                        {active ? (
                          <Check aria-hidden="true" className="size-3.5" />
                        ) : Icon ? (
                          <Icon aria-hidden="true" className="size-3.5" />
                        ) : (
                          <span className="font-mono">{option.label.slice(0, 1).toUpperCase()}</span>
                        )}
                      </span>
                      <span className="min-w-0 flex-1">
                        <span className="block truncate text-caption text-ink">{option.label}</span>
                        {option.description && (
                          <span className="zrcin-break block text-meta leading-4 text-ink-3">{option.description}</span>
                        )}
                      </span>
                    </button>
                  </li>
                )
              })}
            </ul>
          )}
        </PopoverContent>
      </Popover>

      {chosen.length > 0 && (
        <div className="flex flex-wrap gap-1">
          {chosen.map((option) => (
            <span
              key={option.value}
              className="inline-flex max-w-full items-center gap-1 rounded-md border border-hairline bg-surface-2 py-0.5 pl-2 pr-1 text-meta text-ink-2"
            >
              <span className="truncate font-mono">{option.label}</span>
              <button
                type="button"
                aria-label={`移除 ${option.label}`}
                disabled={disabled}
                onClick={() => toggle(option.value)}
                className="rounded p-0.5 text-ink-3 transition-colors hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
              >
                <X aria-hidden="true" className="size-3" />
              </button>
            </span>
          ))}
        </div>
      )}
    </div>
  )
}
