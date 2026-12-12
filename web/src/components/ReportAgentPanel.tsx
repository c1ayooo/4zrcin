import { useEffect, useRef } from 'react'
import { Bot, Loader2 } from 'lucide-react'
import { Callout } from '@cyber/ui'
import { useRunEventsStream } from '@/console/stream'
import type { Event } from '@/lib/types'
import { fmtTime } from '@/lib/format'

/**
 * The report-writing agent's live panel. A report is a real harness run with a
 * journal; the operator's report page reads that journal through the same SSE
 * stream the console uses (host surfaces may read support runs; session
 * identities may not). Nothing here grades the report or invents model text:
 * bubbles are the model's own messages from the journal, tool lines are the
 * recorded calls, and "正在思考" is only shown while the stream is live and no
 * message has arrived yet.
 *
 * Model name comes from session_started (the harness's observed value) or the
 * run row's Model when settled. It is read-only: a report run has no saved
 * profile to select, so offering a dropdown here would be a false control.
 */
const TOOL_KINDS = new Set(['tool_start', 'tool_call', 'tool_result'])

function modelName(events: Event[]): string {
  for (const e of events) {
    const raw = e.raw as { model?: string; session_model?: string; provider?: string } | undefined
    if (raw?.session_model || raw?.model) return String(raw.session_model || raw.model)
  }
  return ''
}

function messages(events: Event[]): Array<{ text: string; at: string; reasoning: boolean }> {
  const out: Array<{ text: string; at: string; reasoning: boolean }> = []
  for (const e of events) {
    if (TOOL_KINDS.has(e.kind)) continue
    const text = (e.text ?? '').trim()
    if (!text) continue
    if (e.kind === 'message' || e.role === 'assistant' || e.kind === 'assistant') {
      out.push({ text, at: e.at, reasoning: false })
    } else if (e.kind === 'reasoning' || e.kind === 'thinking' || e.role === 'reasoning') {
      out.push({ text, at: e.at, reasoning: true })
    }
  }
  return out
}

export function ReportAgentPanel({
  runID,
  statusLabel,
  onClose,
}: {
  runID: string | null
  statusLabel: string
  onClose: () => void
}) {
  const { events, status: streamStatus } = useRunEventsStream(runID)
  const scrollRef = useRef<HTMLDivElement>(null)
  const bubbles = messages(events)
  const model = modelName(events)
  const toolCount = events.filter((e) => TOOL_KINDS.has(e.kind)).length

  useEffect(() => {
    scrollRef.current?.scrollTo({ top: scrollRef.current.scrollHeight, behavior: 'smooth' })
  }, [bubbles.length, toolCount])

  return (
    <div className="flex h-full min-h-0 flex-col overflow-hidden rounded-xl border border-hairline bg-card">
      <div className="flex shrink-0 items-center gap-2 border-b border-hairline px-3.5 py-2.5">
        <Bot className="h-4 w-4 text-primary" aria-hidden="true" />
        <div className="min-w-0 flex-1">
          <div className="truncate text-ui font-medium text-ink">报告 Agent 处理中</div>
          <div className="zrcin-mono truncate text-meta text-ink-3">
            {model ? `使用模型：${model}` : runID ? `run ${runID}` : '尚未开始'}
          </div>
        </div>
        <span className="shrink-0 text-caption text-ink-3">{statusLabel}</span>
        <button
          type="button"
          onClick={onClose}
          className="shrink-0 rounded px-1.5 py-0.5 text-caption text-ink-3 transition-colors hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
        >
          收起
        </button>
      </div>

      <div ref={scrollRef} className="zrcin-scroll min-h-0 flex-1 space-y-2.5 overflow-y-auto px-3 py-3.5">
        {!runID && (
          <p className="text-caption leading-relaxed text-ink-3">
            生成报告后显示撰写过程。
          </p>
        )}
        {runID && bubbles.length === 0 && (streamStatus === 'live' || streamStatus === 'idle') && (
          <div className="flex items-center gap-2 text-caption text-ink-2" role="status" aria-live="polite">
            <Loader2 className="h-3.5 w-3.5 motion-safe:animate-spin text-primary" aria-hidden="true" />
            正在思考…
          </div>
        )}
        {bubbles.map((b, i) => (
          <div
            key={i}
            className={`zrcin-break whitespace-pre-wrap rounded-lg px-3 py-2 text-caption leading-relaxed ${
              b.reasoning ? 'bg-surface-2/60 text-ink-3' : 'border border-hairline bg-surface-2/40 text-ink-2'
            }`}
          >
            {b.reasoning && <div className="zrcin-eyebrow mb-1 text-ink-3">思考</div>}
            {b.text}
            <div className="zrcin-nums mt-1 font-mono text-meta text-ink-3">{fmtTime(b.at)}</div>
          </div>
        ))}
        {runID && toolCount > 0 && (
          <p className="zrcin-nums font-mono text-meta text-ink-3">工具调用 {toolCount} 次</p>
        )}
        {streamStatus === 'error' && (
          <Callout tone="warning">事件流连接中断；报告结果仍以左侧列表为准。</Callout>
        )}
      </div>
    </div>
  )
}
