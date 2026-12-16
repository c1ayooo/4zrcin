// 旁路提问（4z，2026-12-16）：执行会话右栏的一个安静入口——图标加角标，不加
// 文字标签；桌面在右栏内开侧板，窄容器开抽屉。面板只有问答流、输入框和停止：
// 答案流式渲染，历史保留在本次挂载里。问题与答案不落账本，这件事面板不用说。

import { useEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from 'react'
import { MessageCircleQuestion, Square, X } from 'lucide-react'
import { Button, Sheet, SheetContent, Textarea } from '@cyber/ui'
import { ApiError, api } from '@/lib/api'
import { randomRequestKey } from '@/lib/directive'
import { usePoll } from '@/lib/hooks'
import type { SideQuestionExchange } from '@/lib/types'

const MAX_RUNES = 4000

/** 安静入口：图标 + 角标（历史问答条数；有进行中的提问时角标脉冲）。 */
export function SideQuestionsEntry({
  runID,
  open,
  onToggle,
  className = '',
}: {
  runID: string
  open: boolean
  onToggle: () => void
  className?: string
}) {
  const list = usePollSideQuestions(runID)
  const count = list?.items.length ?? 0
  const running = Boolean(list?.current)
  return (
    <button
      type="button"
      aria-label="旁路提问"
      title="旁路提问"
      aria-pressed={open}
      onClick={onToggle}
      className={`relative flex size-7 flex-none items-center justify-center rounded-md transition-colors ${
        open ? 'bg-surface-3 text-ink-1' : 'text-ink-3 hover:bg-surface-2 hover:text-ink-1'
      } ${className}`}
    >
      <MessageCircleQuestion className="size-4" aria-hidden="true" />
      {(count > 0 || running) && (
        <span
          aria-hidden="true"
          className={`zrcin-nums absolute -right-1 -top-1 flex h-4 min-w-4 items-center justify-center rounded-full px-1 text-eyebrow font-semibold leading-none ${
            running ? 'bg-primary text-[var(--primary-foreground)] motion-safe:animate-pulse' : 'bg-surface-3 text-ink-2'
          }`}
        >
          {count || '·'}
        </span>
      )}
    </button>
  )
}

/** The entry's own light poll keeps the badge fresh; the panel refetches on
 *  its own lifecycle. Two readers, one endpoint, no shared cache to go stale. */
function usePollSideQuestions(runID: string) {
  const poll = usePoll(useRef(() => api.sideQuestions(runID)).current, 8000, [runID])
  return poll.data
}

/** One Q&A in the flow: the question as asked, the answer as produced. */
function ExchangeRow({ ex }: { ex: SideQuestionExchange }) {
  const failed = ex.status === 'failed' || ex.status === 'canceled'
  return (
    <li className="flex flex-col gap-1.5" data-side-status={ex.status}>
      <div className="zrcin-break ml-auto w-fit max-w-[90%] rounded-xl rounded-br-md bg-primary/10 px-3 py-1.5 text-ui text-ink">
        {ex.question}
      </div>
      <div
        className={`zrcin-break w-fit max-w-[90%] whitespace-pre-wrap rounded-xl rounded-bl-md border border-hairline bg-surface-2 px-3 py-1.5 text-ui leading-relaxed ${
          failed ? 'text-warning' : 'text-ink'
        }`}
        dir="auto"
      >
        {ex.answer}
        {ex.status === 'running' && (
          <span className="ml-0.5 inline-block h-3.5 w-px translate-y-0.5 bg-ink-2 motion-safe:animate-pulse" aria-hidden="true" />
        )}
        {ex.status === 'running' && !ex.answer && (
          <span className="inline-flex items-center gap-1" aria-hidden="true">
            {[0, 1, 2].map((dot) => (
              <span
                key={dot}
                className="h-1.5 w-1.5 rounded-full bg-ink-3 motion-safe:animate-pulse"
                style={{ animationDelay: `${dot * 160}ms` }}
              />
            ))}
          </span>
        )}
        {failed && (
          <span className="mt-1 block text-caption text-warning">
            {ex.status === 'canceled' ? '已停止' : '出错'}
            {ex.error ? `：${ex.error}` : ''}
          </span>
        )}
      </div>
    </li>
  )
}

/** The panel's body —问答流、输入框、停止——desktop side板 and drawer share it. */
export function SideQuestionsPanel({ runID, onClose }: { runID: string; onClose: () => void }) {
  const [items, setItems] = useState<SideQuestionExchange[]>([])
  const [current, setCurrent] = useState<SideQuestionExchange | null>(null)
  const [draft, setDraft] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const scrollBox = useRef<HTMLDivElement>(null)
  const clientKey = useRef(randomRequestKey())

  useEffect(() => {
    let alive = true
    void api
      .sideQuestions(runID)
      .then(({ items, current }) => {
        if (!alive) return
        setItems(items)
        setCurrent(current)
      })
      .catch((e: unknown) => alive && setError(e instanceof Error ? e.message : String(e)))
    return () => {
      alive = false
    }
  }, [runID])

  // 答案流：SSE 快照帧（id = sequence）。记录落定就收流，历史清单把这条收编。
  useEffect(() => {
    if (!current || current.status !== 'running' || typeof EventSource === 'undefined') return
    const es = new EventSource(api.sideQuestionEventsURL(runID, current.id))
    es.addEventListener('snapshot', (e) => {
      try {
        const ex = JSON.parse((e as MessageEvent<string>).data) as SideQuestionExchange
        setCurrent(ex)
        if (ex.status !== 'running') {
          es.close()
          setItems((prev) => [...prev, ex])
          setCurrent(null)
          clientKey.current = randomRequestKey()
        }
        const box = scrollBox.current
        if (box) box.scrollTop = box.scrollHeight
      } catch {
        // One unparseable frame must not kill the stream.
      }
    })
    es.onerror = () => {
      if (es.readyState === EventSource.CLOSED) es.close()
    }
    return () => es.close()
  }, [runID, current?.id, current?.status])

  async function send() {
    const question = draft.trim()
    if (!question || busy || current) return
    setBusy(true)
    setError('')
    try {
      const ex = await api.createSideQuestion(runID, { question, client_request_id: clientKey.current })
      setDraft('')
      setCurrent(ex)
    } catch (e) {
      setError(
        e instanceof ApiError && e.status === 409
          ? '已有提问在跑，等它结束或先停止。'
          : e instanceof Error
            ? e.message
            : String(e),
      )
    } finally {
      setBusy(false)
    }
  }

  async function stop() {
    if (!current) return
    await api.cancelSideQuestion(runID, current.id).catch(() => undefined)
  }

  function onKeyDown(e: ReactKeyboardEvent<HTMLTextAreaElement>) {
    const composing = e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229
    if (e.key === 'Enter' && !e.shiftKey && !composing) {
      e.preventDefault()
      void send()
    }
  }

  const body = (
    <div className="flex min-h-0 flex-1 flex-col">
      <div ref={scrollBox} className="min-h-0 flex-1 overflow-y-auto px-4 py-3">
        {error && (
          <p role="alert" className="mb-2 text-meta text-destructive">
            {error}
          </p>
        )}
        {items.length === 0 && !current && (
          <div className="py-6 text-center text-caption text-ink-3">还没有提问</div>
        )}
        <ol aria-label="旁路问答" className="flex flex-col gap-3">
          {items.map((ex) => (
            <ExchangeRow key={ex.id} ex={ex} />
          ))}
          {current && <ExchangeRow key={current.id} ex={current} />}
        </ol>
      </div>
      <div className="flex-none border-t border-hairline p-3">
        <Textarea
          rows={2}
          value={draft}
          maxLength={MAX_RUNES}
          disabled={busy || Boolean(current)}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={onKeyDown}
          enterKeyHint="send"
          aria-label="旁路提问输入"
          placeholder="问这条会话的现场…"
          className="resize-none text-ui"
        />
        <div className="mt-2 flex items-center gap-1">
          {current && (
            <Button variant="ghost" size="sm" onClick={() => void stop()}>
              <Square className="size-3.5" aria-hidden="true" />
              停止
            </Button>
          )}
          <Button
            size="sm"
            className="ml-auto"
            disabled={!draft.trim() || busy || Boolean(current)}
            onClick={() => void send()}
            loading={busy}
            loadingLabel="发送中"
          >
            提问
          </Button>
        </div>
      </div>
    </div>
  )

  return (
    <>
      {/* 桌面：右栏内的侧板。 */}
      <aside
        data-side-questions-panel
        className="hidden min-h-0 w-[20rem] flex-none flex-col border-l border-hairline bg-surface-1 @3xl:flex"
      >
        <div className="flex min-h-[44px] flex-none items-center gap-2 border-b border-hairline px-4">
          <span className="text-ui font-semibold text-ink-1">旁路提问</span>
          <button
            type="button"
            aria-label="收起旁路提问"
            onClick={onClose}
            className="ml-auto rounded p-1 text-ink-3 transition-colors hover:bg-surface-2 hover:text-ink-1"
          >
            <X className="size-4" aria-hidden="true" />
          </button>
        </div>
        {body}
      </aside>
      {/* 窄容器：抽屉。桌面侧板已渲染，抽屉让位。 */}
      <Sheet open onOpenChange={(next) => { if (!next) onClose() }}>
        <SheetContent side="right" closeLabel="关闭旁路提问" className="@3xl:hidden p-0">
          <div className="flex h-full flex-col">
            <div className="flex min-h-[44px] flex-none items-center gap-2 border-b border-hairline px-4">
              <span className="text-ui font-semibold text-ink-1">旁路提问</span>
            </div>
            {body}
          </div>
        </SheetContent>
      </Sheet>
    </>
  )
}
