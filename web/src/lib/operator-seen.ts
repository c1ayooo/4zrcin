// Which messages addressed to the operator the operator has already been
// shown on the commander conversation.
//
// IOA keeps no read receipt, so the marker is console-local — one id set per
// project in the view memory, never sent to the server — and observing a
// message never claims it was read. The global unread alert and the 会话 page's
// commander card read this one set, so their counts cannot disagree.
import { useCallback, useSyncExternalStore } from 'react'
import { readViewMemory, writeViewMemory } from './view-memory'

/** The newest ids are kept; an older one only matters if it is still in the projection window. */
const MAX_SEEN = 1000
const NONE: readonly string[] = []
const scopeOf = (projectID: string) => `operator-inbox:${projectID}`

const cache = new Map<string, readonly string[]>()
const listeners = new Map<string, Set<() => void>>()

// The snapshot is cached: useSyncExternalStore needs the same reference until
// the set really changes, and sessionStorage would hand back a new array each read.
function load(projectID: string): readonly string[] {
  const hit = cache.get(projectID)
  if (hit) return hit
  const stored = readViewMemory<unknown>(scopeOf(projectID), 'seen')
  const ids = Array.isArray(stored) ? stored.filter((id): id is string => typeof id === 'string') : []
  cache.set(projectID, ids)
  return ids
}

/** The ids the operator has been shown, as a set for lookup. */
export function seenMessageIDs(projectID: string): ReadonlySet<string> {
  return new Set(load(projectID))
}

/** Record that the operator has been shown these messages. Unknown ids only. */
export function markMessagesSeen(projectID: string, ids: readonly string[]): void {
  if (!projectID || !ids.length) return
  const known = new Set(load(projectID))
  let added = false
  for (const id of ids) {
    if (!id || known.has(id)) continue
    known.add(id)
    added = true
  }
  if (!added) return
  const all = [...known].slice(-MAX_SEEN)
  cache.set(projectID, all)
  writeViewMemory(scopeOf(projectID), 'seen', all)
  for (const listener of listeners.get(projectID) ?? []) listener()
}

function subscribe(projectID: string, listener: () => void): () => void {
  const set = listeners.get(projectID) ?? new Set()
  set.add(listener)
  listeners.set(projectID, set)
  return () => {
    set.delete(listener)
    if (!set.size) listeners.delete(projectID)
  }
}

/** The seen ids as a subscription, for whatever shows an unread count. */
export function useSeenMessageIDs(projectID: string): readonly string[] {
  const getSnapshot = useCallback(() => load(projectID), [projectID])
  return useSyncExternalStore(
    useCallback((listener: () => void) => (projectID ? subscribe(projectID, listener) : () => {}), [projectID]),
    getSnapshot,
    () => NONE,
  )
}
