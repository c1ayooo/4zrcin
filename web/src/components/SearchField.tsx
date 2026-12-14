import { Search } from 'lucide-react'
import { Input } from '@cyber/ui'
import { cn } from '@cyber/theme'
import type { Ref } from 'react'

/**
 * Toolbar search box: the magnifier + h-8 12px Input recipe shared by the
 * library pages. The wrapper carries only `relative w-full`; each toolbar
 * passes its own width rule (fixed, flex-1 or max-w) via `className`.
 * `search` opts into native search semantics (clearable field, search enter
 * hint) — list filters that clear via a button use the plain text form.
 */
export function SearchField({
  value,
  onChange,
  placeholder,
  ariaLabel,
  className,
  search = false,
  inputRef,
}: {
  value: string
  onChange: (value: string) => void
  placeholder?: string
  ariaLabel: string
  className?: string
  search?: boolean
  inputRef?: Ref<HTMLInputElement>
}) {
  return (
    <div className={cn('relative w-full', className)}>
      <Search aria-hidden="true" className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-3" />
      <Input
        ref={inputRef}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder}
        aria-label={ariaLabel}
        className="h-8 pl-7 text-caption"
        type={search ? 'search' : undefined}
        inputMode={search ? 'search' : undefined}
        enterKeyHint={search ? 'search' : undefined}
        autoComplete="off"
        spellCheck={false}
      />
    </div>
  )
}
