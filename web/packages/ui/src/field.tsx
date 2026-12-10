import { cloneElement, isValidElement, useId, type ReactElement, type ReactNode } from 'react'
import { cn } from '@cyber/theme'

export interface FieldProps {
  label: ReactNode
  /** Muted helper text under the control. */
  hint?: ReactNode
  /** Error text; when set it replaces the hint and reads destructive. */
  error?: ReactNode
  className?: string
  children: ReactNode
}

/**
 * A labelled form row: label above a control, with an optional hint / error line
 * below. The `<label>` wrapper implicitly associates with the single control it
 * wraps. Labels sit at ink-2 (not the faintest grey) so forms read crisp —
 * matching the CJK type notes (MiSans has two weights, so label legibility comes
 * from ink colour, not a heavier face). Promoted out of ConfigPanel, where it was
 * hand-defined and used ~23×.
 */
export function Field({ label, hint, error, className, children }: FieldProps) {
  const descId = useId()
  const described = error || hint ? descId : undefined
  // 提示与错误必须作为控件的描述被读屏器读出；包装 label 只提供名字。
  const control =
    described && isValidElement(children)
      ? cloneElement(children as ReactElement<{ 'aria-describedby'?: string }>, {
          'aria-describedby': [
            (children.props as { 'aria-describedby'?: string })['aria-describedby'],
            described,
          ]
            .filter(Boolean)
            .join(' '),
        })
      : children
  return (
    <label className={cn('block space-y-1.5', className)}>
      <span className="block text-caption font-medium leading-4 text-ink-2">{label}</span>
      {control}
      {error ? (
        <span id={descId} className="block text-meta leading-4 text-destructive">{error}</span>
      ) : hint ? (
        <span id={descId} className="block text-meta leading-4 text-ink-3">{hint}</span>
      ) : null}
    </label>
  )
}
