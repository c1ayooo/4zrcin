import { useState } from 'react'
import { ArrowRight, Check, Monitor } from 'lucide-react'
import { Badge, Button, Callout, StatusIndicator, Textarea } from '@cyber/ui'
import { api } from '@/lib/api'
import { canOperateBrowser } from '@/lib/access'
import { wafReasonLabel } from '@/lib/format'
import type { AccessEntry, OperatorRequest } from '@/lib/types'

const message = (e: unknown) => e instanceof Error ? e.message : String(e)

/**
 * One direction waiting on a person, with the two answers a wait has: it is
 * done, or it cannot be done — either way the direction continues. The card
 * sits wherever the operator meets the wait: the access page's list, and the
 * waiting direction's own session (the inbox row and the unread alert both open
 * that one). One endpoint, one browser hand-back and one wording for all of
 * them; a request is not assumed to be a login, so nothing here says scan or
 * captcha unless a browser is linked.
 */
export function OperatorWaitCard({ item, entries = [], disabled = false, onPrepare, onComplete }: {
  item: OperatorRequest
  /** The project's access entries: the ones linked to this request are handed
   *  back before the direction continues. */
  entries?: AccessEntry[]
  disabled?: boolean
  /** Offered by the access page only: prepare a login browser for the request. */
  onPrepare?: () => void
  onComplete: () => void
}) {
  const [response, setResponse] = useState('')
  const [skipping, setSkipping] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const linked = entries.filter(entry => item.request.access_ids?.includes(entry.id))
  const linkedBrowser = linked.some(entry => entry.kind === 'browser')
  // The control plane's WAF stop (kind waf) is not a login ask: it says which
  // protection answered, and the one answer is "the risk is gone, go on".
  const waf = item.request.kind === 'waf'
  async function complete() {
    if (busy || disabled) return
    if (skipping && !response.trim()) { setError('请说明无法完成的原因或本次测试约束'); return }
    setBusy(true); setError('')
    try {
      const current = await api.access()
      for (const entry of current.filter(entry => item.request.access_ids?.includes(entry.id) && entry.kind === 'browser')) {
        if (canOperateBrowser(entry) && entry.lease) await api.browserLease(entry.id, { action: 'release', lease_id: entry.lease.id })
        else if (entry.lease) throw new Error('关联浏览器仍在使用或需要确认恢复，请先在访问与交接页处理')
      }
      await api.completeOperator(item.intent_id, item.request.id, response, skipping ? 'unavailable' : 'completed')
      onComplete()
    } catch (e) { setError(message(e)); onComplete() } finally { setBusy(false) }
  }
  return (
    <article className="zrcin-panel overflow-hidden rounded-xl border-l-2 border-l-warning" data-testid="operator-wait-card">
      <header className="flex flex-wrap items-center gap-2 border-b border-hairline px-4 py-3">
        <h3 className="zrcin-break zrcin-section-title min-w-0">{item.title}</h3>
        {waf
          ? <Badge size="sm" variant="warning" className="ml-auto">{wafReasonLabel(item.request.reason)}</Badge>
          : <StatusIndicator compact status="pending" label="等你操作" className="ml-auto" />}
      </header>
      <div className="space-y-3 p-4">
        <p className="whitespace-pre-wrap text-ui leading-relaxed text-ink-2">{item.request.request}</p>
        {linked.length > 0 && (
          <div className="space-y-1">
            {linked.map(entry => (
              <p key={entry.id} className="zrcin-break font-mono text-meta leading-4 text-ink-3">
                {entry.name}{entry.url ? ` · ${entry.url}` : ''}
              </p>
            ))}
          </div>
        )}
        {onPrepare && !linkedBrowser && (
          <Button size="sm" variant="outline" disabled={busy || disabled} onClick={onPrepare}>
            <Monitor className="h-3.5 w-3.5" /> 准备登录浏览器
          </Button>
        )}
        {skipping && (
          <Callout tone="warning">
            无法完成时，executor按现有访问能力继续，依赖登录的部分记录为未覆盖。
          </Callout>
        )}
        <Textarea
          aria-label={skipping ? '无法完成的原因与测试约束' : '补充说明'}
          disabled={busy || disabled}
          rows={2}
          maxLength={2000}
          placeholder={skipping ? '必填：无法完成的原因或仅测试未登录面的约束' : '可选：补充说明'}
          value={response}
          onChange={e => setResponse(e.target.value)}
          className="text-caption"
        />
        {error && <p className="text-caption leading-relaxed text-destructive">{error}</p>}
        <div className="flex flex-wrap gap-2">
          <Button size="sm" disabled={disabled || (skipping && !response.trim())} onClick={complete} loading={busy} loadingLabel="提交中…">
            {!skipping ? <Check className="h-3.5 w-3.5" aria-hidden="true" /> : null}
            {skipping ? '提交无法完成，继续评估' : waf ? '风险已解除，继续派发' : '已完成，继续'}
            <ArrowRight className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
          <Button size="sm" variant="outline" disabled={busy || disabled} onClick={() => { setSkipping(!skipping); setError('') }}>
            {skipping ? '返回' : '无法完成 / 跳过'}
          </Button>
        </div>
        {!waf && linkedBrowser && (
          <p className="text-meta leading-relaxed text-ink-3">提交时自动归还你领取的关联浏览器；executor继续后核对登录状态。</p>
        )}
      </div>
    </article>
  )
}
