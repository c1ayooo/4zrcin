import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { deepEqual } from './equal'
import { createRequestGate } from './requests'
import { locationPath, subscribeLocation } from './navigation'

/**
 * Read the current route on both application navigation and Back/Forward.
 *
 * The history/location is an external store, so React subscribes to it with
 * `useSyncExternalStore` instead of `useState` + `useEffect`: the effect-based
 * pair subscribes only after paint, so a navigation fired in between (a rail
 * click or a `popstate` right after mount) could be missed and the view would
 * render a stale route. The snapshot is the path string, so the store never
 * returns a fresh object that would loop React into re-rendering.
 */
export function useConsoleLocation(): URL {
  const path = useSyncExternalStore(subscribeLocation, locationPath)
  return useMemo(() => new URL(path, window.location.origin), [path])
}

export interface AsyncState<T> {
  data: T | undefined
  error: string | undefined
  loading: boolean
  refreshing: boolean
  updatedAt?: number
  reload: () => void
  revalidate: () => void
  setData: (next: T) => void
}

function useResource<T>(load: () => Promise<T>, deps: unknown[], equal?: (a: T, b: T) => boolean) {
  const [data, setSnapshot] = useState<T>()
  const [error, setError] = useState<string>()
  const [loading, setLoading] = useState(true)
  const [updatedAt, setUpdatedAt] = useState<number>()
  const [refreshing, setRefreshing] = useState(false)
  const [requests] = useState(() => createRequestGate<T>())
  const loadRef = useRef(load)
  loadRef.current = load
  const dataRef = useRef<T>()
  // Callers may pass an inline comparator; keeping it in a ref means it can be a
  // fresh closure every render without re-creating setData (which would re-run
  // the load effect and poll forever).
  const equalRef = useRef(equal)
  equalRef.current = equal

  const setData = useCallback((value: T) => {
    dataRef.current = value
    setSnapshot(prev => {
      if (prev === undefined) return value
      if (prev === value) return prev
      const same = equalRef.current ? equalRef.current(prev, value) : deepEqual(prev, value)
      return same ? prev : value
    })
  }, [])
  const run = useCallback((replace: boolean) => requests.run(() => loadRef.current(), {
    start: () => {
      setLoading(dataRef.current === undefined)
      setRefreshing(dataRef.current !== undefined)
    },
    value: value => { setData(value); setUpdatedAt(Date.now()); setError(undefined) },
    error: e => setError(e instanceof Error ? e.message : String(e)),
    finish: () => { setLoading(false); setRefreshing(false) },
  }, replace), [requests, setData])

  useEffect(() => {
    void run(true)
    return () => requests.invalidate()
    // Each dependency describes the resource/query; the caller owns that list.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, run, requests])

  const reload = useCallback(() => { void run(true) }, [run])
  const revalidate = useCallback(() => { void run(false) }, [run])
  return { data, error, loading, refreshing, updatedAt, reload, setData, revalidate }
}

/**
 * Keep the last successful snapshot while a new query or refresh is loading.
 *
 * `equal` overrides content equality for payloads that carry a volatile field
 * (the board's `generated_at`); the default is structural equality.
 */
export function useLoad<T>(load: () => Promise<T>, deps: unknown[] = [], equal?: (a: T, b: T) => boolean): AsyncState<T> {
  return useResource(load, deps, equal)
}

/** Polling and manual refresh share request ordering, loading and error state. */
export function usePoll<T>(
  load: () => Promise<T>,
  ms: number,
  deps: unknown[] = [],
  equal?: (a: T, b: T) => boolean,
): AsyncState<T> {
  const state = useResource(load, deps, equal)
  const { revalidate } = state
  const previousMs = useRef<number>()
  useEffect(() => {
    const previous = previousMs.current
    previousMs.current = ms
    if (ms <= 0) return
    const tick = () => {
      if (document.visibilityState !== 'hidden') revalidate()
    }
    if (previous !== undefined && previous <= 0) tick()
    const timer = window.setInterval(tick, ms)
    const visible = () => { if (document.visibilityState === 'visible') tick() }
    document.addEventListener('visibilitychange', visible)
    return () => {
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', visible)
    }
  }, [ms, revalidate])
  return state
}

/**
 * A one-second wall clock for live durations and "N seconds ago" text.
 * `active` gates ticking so idle consumers do not re-render every second
 * (CommanderCard only counts while a round is moving). When `active` turns
 * true the clock jumps to the current time before the first interval tick,
 * so the first elapsed value after a wake is not one second stale.
 */
export function useNow(active = true, ms = 1000): number {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!active) return
    setNow(Date.now())
    const timer = window.setInterval(() => setNow(Date.now()), ms)
    return () => window.clearInterval(timer)
  }, [active, ms])
  return now
}

export function useDebounced<T>(value: T, ms = 250): T {
  const [v, setV] = useState(value)
  useEffect(() => {
    const t = window.setTimeout(() => setV(value), ms)
    return () => window.clearTimeout(t)
  }, [value, ms])
  return v
}
