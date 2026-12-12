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
 * The hook resets on runID change: switching sessions closes the old stream
 * (single active stream, one page) and the new one replays its own journal.
 */
export function useRunEventsStream(runID: string | null) {
  const [events, setEvents] = useState<Event[]>([])
  const [status, setStatus] = useState<StreamStatus>('idle')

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
    const es = new EventSource(api.runEventsStreamURL(runID))
    es.addEventListener('append', (e) => {
      if (!alive) return
      try {
        const ev = JSON.parse((e as MessageEvent<string>).data) as Event
        setEvents((prev) => [...prev, ev])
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
  }, [runID])

  return { events, status }
}
