import {
  Button,
  Callout,
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@cyber/ui'
import { SubmitButton } from './SubmitButton'

export type DialogSize = 'sm' | 'md' | 'lg' | 'xl'

const SIZE: Record<DialogSize, string> = {
  sm: 'max-w-md',
  md: 'max-w-lg',
  lg: 'max-w-xl',
  xl: 'max-w-2xl',
}

/**
 * The one dialog shell: scrollable content box, aria-busy, close interception
 * while a write is in flight, header, the destructive error callout and the
 * cancel/submit footer. Eleven dialogs each assembled these by hand; the
 * field markup, validation and business states stay in the callers.
 *
 * `onSubmit` also binds Ctrl/⌘+Enter. `initialFocus="cancel"` moves the focus
 * ring onto the dismiss button — for dialogs whose submit is a costly or
 * irreversible action, so a stray Enter cannot start it.
 */
export function FormDialog({
  open,
  onOpenChange,
  busy = false,
  title,
  description,
  size = 'md',
  error,
  initialFocus,
  onSubmit,
  submitLabel,
  busyLabel,
  submitVariant = 'default',
  submitDisabled = false,
  cancelLabel = '取消',
  cancelId,
  footer,
  children,
  contentProps,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  busy?: boolean
  title: React.ReactNode
  description?: React.ReactNode
  size?: DialogSize
  /** The write's failure; rendered as a destructive callout with role=alert. */
  error?: React.ReactNode
  initialFocus?: 'cancel'
  onSubmit?: () => void
  submitLabel?: React.ReactNode
  busyLabel?: React.ReactNode
  submitVariant?: 'default' | 'destructive'
  submitDisabled?: boolean
  cancelLabel?: React.ReactNode
  cancelId?: string
  /** Replaces the default cancel/submit footer (result states, custom actions). */
  footer?: React.ReactNode
  children: React.ReactNode
  contentProps?: React.ComponentPropsWithoutRef<typeof DialogContent>
}) {
  const close = () => onOpenChange(false)
  return (
    <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next) }}>
      <DialogContent
        aria-busy={busy || undefined}
        className={`max-h-[90dvh] overflow-y-auto overscroll-contain ${SIZE[size]}`}
        onKeyDown={
          onSubmit
            ? (e) => {
                if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
                  e.preventDefault()
                  onSubmit()
                }
              }
            : undefined
        }
        onOpenAutoFocus={
          initialFocus === 'cancel'
            ? (event) => {
                event.preventDefault()
                if (typeof document !== 'undefined') document.getElementById(cancelId ?? '')?.focus()
              }
            : undefined
        }
        {...contentProps}
      >
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          {description && <DialogDescription>{description}</DialogDescription>}
        </DialogHeader>
        {children}
        {error && (
          <div role="alert">
            <Callout tone="destructive">{error}</Callout>
          </div>
        )}
        {footer ?? (
          <DialogFooter>
            <Button id={cancelId} variant="outline" onClick={close} disabled={busy}>
              {cancelLabel}
            </Button>
            {onSubmit && (
              <SubmitButton
                busy={busy}
                busyLabel={busyLabel}
                variant={submitVariant}
                disabled={submitDisabled}
                onClick={onSubmit}
              >
                {submitLabel}
              </SubmitButton>
            )}
          </DialogFooter>
        )}
      </DialogContent>
    </Dialog>
  )
}
