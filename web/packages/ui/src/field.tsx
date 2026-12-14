import { Children, cloneElement, isValidElement, useId, type ReactElement, type ReactNode } from 'react'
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

type ControlProps = { id?: string; 'aria-describedby'?: string }

/**
 * A labelled form row: label above a control, with an optional hint / error line
 * below. The `<label>` is associated with the control by id, not by wrapping it:
 * a wrapping label makes the control's own text part of its accessible name, so
 * a filled textarea announced "起点（必填） <what the operator typed> 会原样交给…".
 *
 * The control is the first element child, not necessarily the only one: callers
 * that render their own error line inside the field (NewProjectDialog) pass the
 * control plus a conditional `<span>`, and treating that pair as "not an
 * element" left the label with no `htmlFor` and the input with no `id`.
 *
 * The error slot is always mounted and grows from `0fr` to `1fr`: a validation
 * message appears under the control without pushing the page in one frame, and
 * disappears the same way once the value is fixed. The hint swaps out while the
 * error is showing so the two never stack.
 *
 * Labels sit at ink-2 (not the faintest grey) so forms read crisp — matching the
 * CJK type notes (MiSans has two weights, so label legibility comes from ink
 * colour, not a heavier face). Promoted out of ConfigPanel, where it was
 * hand-defined and used ~23×.
 */
export function Field({ label, hint, error, className, children }: FieldProps) {
  const descId = useId()
  const generatedId = useId()
  const described = error || hint ? descId : undefined
  const first = Children.toArray(children).find(isValidElement) as ReactElement<ControlProps> | undefined
  // An explicitly empty id is as useless as none: keep it out of `htmlFor`.
  const controlId = first?.props.id || generatedId
  let injected = false
  const control = Children.map(children, (child) => {
    if (injected || !isValidElement(child)) return child
    injected = true
    const props = child.props as ControlProps
    // 提示与错误必须作为控件的描述被读屏器读出；名字只来自 label 文本。
    return cloneElement(child as ReactElement<ControlProps>, {
      id: controlId,
      'aria-describedby': [props['aria-describedby'], described].filter(Boolean).join(' ') || undefined,
    })
  })
  return (
    <div className={cn('block', className)}>
      <label htmlFor={first ? controlId : undefined} className="mb-1.5 block text-caption font-medium leading-4 text-ink-2">{label}</label>
      {control}
      <div
        className={cn(
          'grid transition-[grid-template-rows,opacity] duration-150 ease-out motion-reduce:transition-none',
          error ? 'grid-rows-[1fr] opacity-100' : 'grid-rows-[0fr] opacity-0',
        )}
      >
        <div className="min-h-0 overflow-hidden">
          {error ? (
            <span id={descId} className="block pt-1.5 text-meta leading-4 text-destructive">{error}</span>
          ) : null}
        </div>
      </div>
      {hint && !error ? (
        <span id={descId} className="mt-1.5 block text-meta leading-4 text-ink-3">{hint}</span>
      ) : null}
    </div>
  )
}
