import { useEffect, useState } from 'react'
import { api } from '@/lib/api'
import type { Event } from '@/lib/types'

export type StreamStatus = 'idle' | 'live' | 'closed' | 'error'

/**
 * Live tail of one run journal through GET /api/runs/{id}/events/stream
 * (docs/04 M1). The server replays everything after the EventSource resume
 * cursor (Last-Event-ID) and then pushes `append` frames as the journal
 * grows, so history and live output come through one connection with no
 * loss or duplication. A settled run ends with one `close` frame.
 *
 * `mode: 'summary'` reads the folded stream (4z，会话页过程视图)：连续
 * message_delta 折成每 turn 一行全文（帧带 folded:true），tool_call 与配对的
 * tool_result 折成一行 tool_summary（工具、参数首行、时长、成败、call_line），
 * usage 行折叠掉；帧内 id 仍是日志行号，Last-Event-ID 续传不丢不重。逐字
 * 原文展开走 GET /api/runs/{id}/events?from=&to=（api.runEventRange）。
 *
 * The hook resets on runID change: switching sessions closes the old stream
 * (single active stream, one page) and the new one replays its own journal.
 */
export function useRunEventsStream(runID: string | null, options?: { mode?: 'summary' }) {
  const [events, setEvents] = useState<Event[]>([])
  const [status, setStatus] = useState<StreamStatus>('idle')
  const mode = options?.mode

  useEffect(() => {
    if (!runID) {
      setEvents([])
      setStatus('idle')
      return
    }
    // Environments without EventSource (server-side rendering, test renderers,
    // old browsers) cannot tail the journal. Fall back to no live stream; the
    // caller already reads settled results from the polled report list.
    if (typeof EventSource === 'undefined') {
      setEvents([])
      setStatus('error')
      return
    }
    let alive = true
    setStatus('live')
    setEvents([])
    const es = new EventSource(api.runEventsStreamURL(runID, mode))
    es.addEventListener('append', (e) => {
      if (!alive) return
      try {
        const ev = JSON.parse((e as MessageEvent<string>).data) as Event
        // The SSE id is the journal line number the frame covers (a folded
        // frame carries the largest line it merged); the summary view uses it
        // to aim the raw-range expansion. Absent id keeps the event usable.
        const id = Number((e as MessageEvent<string>).lastEventId)
        if (Number.isFinite(id) && id > 0) ev.line = id
        setEvents((prev) => {
          // 同一 call 的 tool_summary 后帧按键替换前帧：结果帧换掉执行中的
          // pending 帧，结算「未返回」与断线重连重发的同一帧换掉自己的前驱——
          // 不叠层，工具计数不翻倍。
          if (ev.kind === 'tool_summary' && ev.call_id) {
            const i = prev.findIndex((p) => p.kind === 'tool_summary' && p.call_id === ev.call_id)
            if (i >= 0) {
              const next = [...prev]
              next[i] = ev
              return next
            }
          }
          return [...prev, ev]
        })
      } catch {
        // One unparseable line must not kill the stream; the journal reader
        // already refuses whole files whose format it cannot vouch for.
      }
    })
    es.addEventListener('close', () => {
      if (alive) setStatus('closed')
      es.close()
    })
    es.onerror = () => {
      // EventSource reconnects on its own, replaying Last-Event-ID; only a
      // hard close (server 4xx/5xx before the stream opened) surfaces here.
      if (alive && es.readyState === EventSource.CLOSED) setStatus('error')
    }
    return () => {
      alive = false
      es.close()
    }
    // mode 是常量字面量；进入依赖只为让 lint 满意。
  }, [runID, mode])

  return { events, status }
}
