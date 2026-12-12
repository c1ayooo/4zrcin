import { useState } from 'react'
import { Button, Textarea } from '@cyber/ui'
import { api } from '@/lib/api'
import type { AuthorizationRequest } from '@/lib/types'

/** What the commander is told when the operator sends no words of their own. */
export const resolutionOf = (text: string) => text.trim() || '操作员已处理'

/**
 * The operator's answer to an authorization request. The request asks the
 * operator to decide ("pick one of these and state the boundary"); clearing the
 * row alone told the commander only that it was cleared, so the decision itself
 * had no way in.
 */
export function AuthorizationAnswer({ request, inline = false, onResolved }: {
  request: Pick<AuthorizationRequest, 'id'>
  /** inline: the inbox row keeps its size and the form opens on demand. */
  inline?: boolean
  onResolved?: (resolution: string) => void
}) {
  const [open, setOpen] = useState(!inline)
  const [text, setText] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  async function submit() {
    if (busy) return
    setBusy(true); setError('')
    const resolution = resolutionOf(text)
    try {
      await api.resolveOperatorRequest(request.id, resolution)
      setText('')
      onResolved?.(resolution)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }
  if (!open) {
    return (
      <Button size="xs" variant="outline" onClick={() => setOpen(true)}>
        回答
      </Button>
    )
  }
  return (
    <div className="mt-1.5 space-y-1.5">
      <Textarea
        aria-label="处理说明"
        rows={2}
        maxLength={2000}
        disabled={busy}
        placeholder="写下你的决定，原话发给commander；留空则只标记已处理"
        value={text}
        onChange={e => setText(e.target.value)}
        className="text-caption"
      />
      {error && <p className="text-caption leading-relaxed text-destructive">{error}</p>}
      <div className="flex flex-wrap gap-1.5">
        <Button size="xs" disabled={busy} loading={busy} loadingLabel="提交中…" onClick={submit}>
          提交处理
        </Button>
        {inline && (
          <Button size="xs" variant="ghost" disabled={busy} onClick={() => { setOpen(false); setError('') }}>
            取消
          </Button>
        )}
      </div>
    </div>
  )
}
