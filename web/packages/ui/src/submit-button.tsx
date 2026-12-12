import { Check, Loader2 } from 'lucide-react'
import { cn } from '@cyber/theme'
import { Button, type ButtonProps } from './button'

export type SubmitPhase = 'idle' | 'loading' | 'success'

/**
 * The one submit control: the label stack keeps the button width fixed while the
 * phase moves idle → loading → success, so the footer does not reflow on click.
 * The spinner replaces the idle icon in the same 16px slot; the check lands with
 * a short scale transition. `aria-live` announces the phase, and the button is
 * disabled while a request is in flight.
 */
export function SubmitButton({
  phase,
  idleLabel,
  loadingLabel = '提交中…',
  successLabel = '已完成',
  icon: Icon,
  className,
  disabled,
  ...props
}: Omit<ButtonProps, 'children' | 'loading' | 'loadingLabel'> & {
  phase: SubmitPhase
  idleLabel: string
  loadingLabel?: string
  successLabel?: string
  icon?: ButtonProps['children']
}) {
  const labels = [idleLabel, loadingLabel, successLabel]
  const active = phase === 'idle' ? 0 : phase === 'loading' ? 1 : 2
  const busy = phase !== 'idle'
  return (
    <Button
      {...props}
      disabled={disabled || busy}
      aria-busy={phase === 'loading' || undefined}
      aria-label={labels[active]}
      className={cn('min-w-32', className)}
    >
      <span className="inline-flex items-center gap-2">
        <span className="relative flex size-4 items-center justify-center">
          {Icon && phase === 'idle' && <span className="absolute inset-0 flex items-center justify-center">{Icon}</span>}
          <Loader2
            aria-hidden="true"
            className={cn(
              'absolute size-4 transition-opacity duration-150 motion-reduce:transition-none',
              phase === 'loading' ? 'opacity-100 motion-safe:animate-spin' : 'opacity-0',
            )}
          />
          <Check
            aria-hidden="true"
            className={cn(
              'absolute size-4 transition-[opacity,transform] duration-150 motion-reduce:transition-none',
              phase === 'success' ? 'scale-100 opacity-100' : 'scale-50 opacity-0',
            )}
          />
        </span>
        <span className="grid text-left">
          {labels.map((label, index) => (
            <span
              key={label}
              aria-hidden={index === active ? undefined : true}
              className={cn(
                'col-start-1 row-start-1 transition-[opacity,transform] duration-150 motion-reduce:transition-none',
                index === active ? 'translate-y-0 opacity-100' : 'pointer-events-none -translate-y-1 opacity-0',
              )}
            >
              {label}
            </span>
          ))}
        </span>
      </span>
    </Button>
  )
}
