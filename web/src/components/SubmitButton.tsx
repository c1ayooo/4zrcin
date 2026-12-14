import { Button, Spinner } from '@cyber/ui'
import type { ButtonProps } from '@cyber/ui'

/**
 * A submit button that shows the in-flight state: disabled, aria-busy, and a
 * spinner + "X 中…" label. Every dialog used to hand-assemble the spinner with
 * drifting sizes and margins; the busy copy stays caller-owned.
 */
export function SubmitButton({
  busy = false,
  busyLabel,
  children,
  ...rest
}: ButtonProps & { busy?: boolean; busyLabel?: React.ReactNode }) {
  return (
    <Button {...rest} disabled={busy || rest.disabled} aria-busy={busy || undefined}>
      {busy ? (
        <>
          <Spinner size="sm" className="mr-1.5" />
          {busyLabel ?? children}
        </>
      ) : (
        children
      )}
    </Button>
  )
}
