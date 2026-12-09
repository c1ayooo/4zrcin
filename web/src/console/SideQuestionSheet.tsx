import { useEffect, useState } from 'react'
import { Send } from 'lucide-react'
import { Button, Input } from '@cyber/ui'
import { DetailSheet } from '@/components/DetailSheet'
import { api, ApiError } from '@/lib/api'
import type { SideQuestionRecord } from '@/lib/types'

/**
 * 旁路提问（docs/04「旁路提问」）：执行会话右侧的问答面。问答列表在上，
 * 输入框在底部；预算由服务端计数，剩余为 0 时禁用输入。引擎回的约定文案
 * （模型试图调用工具时）原样显示。这里不加说明文字。
 */
export function SideQuestionSheet({
  open,
  onOpenChange,
  sessionID,
  remaining,
  onAnswered,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  sessionID: string
  /** 剩余次数；null 表示还没有读到（输入保持可用，提交由服务端裁决）。 */
  remaining: number | null
  /** 一次回答落定后回调（带服务端返回的剩余次数），外层刷新页头计数。 */
  onAnswered?: (remaining: number) => void
}) {
  const [items, setItems] = useState<SideQuestionRecord[]>([])
  const [draft, setDraft] = useState('')
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const closed = remaining === 0

  useEffect(() => {
    if (!open || !sessionID) return
    let live = true
    api.sideQuestions(sessionID).then(
      (list) => {
        if (live) setItems(list.items)
      },
      () => {
        if (live) setItems([])
      },
    )
    return () => {
      live = false
    }
  }, [open, sessionID])

  async function submit() {
    const question = draft.trim()
    if (!question || busy || closed) return
    setBusy(true)
    setError('')
    try {
      const answer = await api.sideQuestionAsk(sessionID, question)
      // 服务端落盘的那条记录（真实 version/at）直接追加，不再本地推算。
      setItems((previous) => [...previous, answer.record])
      setDraft('')
      onAnswered?.(answer.remaining)
    } catch (e) {
      setError(e instanceof ApiError ? e.message : String(e))
    } finally {
      setBusy(false)
    }
  }

  return (
    <DetailSheet open={open} onOpenChange={onOpenChange} size="2xl" header={
      <>
        <div className="text-eyebrow text-ink-3">旁路提问</div>
        <div className="flex items-center gap-2">
          <span className="text-h4 font-semibold text-ink-1">问答</span>
          {remaining !== null && (
            <span className="text-meta text-ink-3">
              剩余 <span className="zrcin-nums font-mono">{remaining}</span> 次
            </span>
          )}
        </div>
      </>
    }>
      <div className="zrcin-scroll min-h-0 flex-1 space-y-2 overflow-y-auto px-5 py-4">
        {items.map((item) => (
          <div key={item.version} className="space-y-1">
            <div className="text-caption text-ink-2">{item.question}</div>
            <div className="rounded-lg bg-surface-2/60 px-3 py-2 text-body text-ink-1">{item.answer}</div>
          </div>
        ))}
        {items.length === 0 && <div className="text-caption text-ink-3">还没有旁路问答</div>}
      </div>
      <div className="shrink-0 space-y-1 border-t border-hairline px-5 py-3">
        {error && <div className="text-caption text-destructive">{error}</div>}
        <div className="flex items-center gap-2">
          <Input
            value={draft}
            onChange={(event) => setDraft(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === 'Enter' && !event.shiftKey) {
                event.preventDefault()
                void submit()
              }
            }}
            disabled={closed}
            aria-label="旁路提问输入"
            placeholder={closed ? '次数已用完' : '问一句'}
            className="h-8 text-caption"
          />
          <Button
            size="icon-sm"
            variant="outline"
            aria-label="发送旁路提问"
            disabled={closed || busy || !draft.trim()}
            onClick={() => void submit()}
          >
            <Send aria-hidden="true" className="size-4" />
          </Button>
        </div>
      </div>
    </DetailSheet>
  )
}
