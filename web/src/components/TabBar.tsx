// The compact tab strip that sits directly below a page header, outside the
// scrolling body (docs/34 §1.1).
//
// The strip is presentational: the active tab comes from the shell's `?tab=`
// URL (aliases resolve in shell-router), so a reload, a backlink or Back/Forward
// restores the tab without component state. Each tab carries a stable test id
// (`tab-<tab>`) so the acceptance scripts can address it without text matching.
//
// Keyboard: Left/Right move the roving focus and activate the neighbour (the
// standard tablist behaviour); Home/End jump to the ends. Enter/Space are the
// native button activation.
//
// Visual role: these are tertiary navigation under the page title. Active is a
// raised surface (no red), so the accent stays available for the page CTA.

import { useCallback, useLayoutEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from 'react'
import { cn } from '@cyber/theme'

export interface TabItem<T extends string = string> {
  id: T
  label: string
}

export function TabBar<T extends string>({
  tabs,
  tab,
  onTab,
  ariaLabel = '视图标签',
  panelId,
}: {
  tabs: readonly TabItem<T>[]
  tab: T
  onTab: (tab: T) => void
  ariaLabel?: string
  /** Id of the single panel these tabs switch; callers put it on the panel wrapper. */
  panelId: string
}) {
  const listRef = useRef<HTMLDivElement | null>(null)
  // One pill for the whole strip: measuring the active button keeps variable-
  // width labels exact, and a single element is what lets it *glide* between
  // positions. The pill is decoration only; aria-selected carries the state.
  // In non-DOM renderers this stays unmeasured and simply renders at zero size.
  const [glide, setGlide] = useState<{ x: number; w: number } | null>(null)
  const measure = useCallback(() => {
    const root = listRef.current
    if (!root || typeof root.getBoundingClientRect !== 'function') return
    const active = root.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]')
    if (!active) return
    // react-test-renderer and other non-layout hosts expose no offsets; keep
    // the pill unmeasured there instead of painting an undefined-size span.
    if (!Number.isFinite(active.offsetLeft) || !Number.isFinite(active.offsetWidth)) return
    setGlide({ x: active.offsetLeft, w: active.offsetWidth })
  }, [])
  useLayoutEffect(() => {
    measure()
    const root = listRef.current
    if (!root || typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(measure)
    observer.observe(root)
    return () => observer.disconnect()
  }, [measure, tab, tabs])

  function select(next: number, focus: boolean) {
    if (tabs.length === 0) return
    const index = ((next % tabs.length) + tabs.length) % tabs.length
    if (focus) {
      const buttons = listRef.current?.querySelectorAll<HTMLButtonElement>('[role="tab"]')
      buttons?.[index]?.focus()
    }
    onTab(tabs[index].id)
  }

  function onKeyDown(event: ReactKeyboardEvent<HTMLDivElement>) {
    const current = tabs.findIndex((item) => item.id === tab)
    switch (event.key) {
      case 'ArrowRight':
        event.preventDefault()
        select(current + 1, true)
        break
      case 'ArrowLeft':
        event.preventDefault()
        select(current - 1, true)
        break
      case 'Home':
        event.preventDefault()
        select(0, true)
        break
      case 'End':
        event.preventDefault()
        select(tabs.length - 1, true)
        break
      default:
        break
    }
  }

  return (
    <div
      ref={listRef}
      role="tablist"
      aria-label={ariaLabel}
      aria-orientation="horizontal"
      data-testid="view-tabs"
      onKeyDown={onKeyDown}
      className="relative flex shrink-0 items-center gap-1 overflow-x-auto border-b border-hairline px-3 py-1.5 sm:px-5"
    >
      {glide && (
        <span
          aria-hidden="true"
          className="zrcin-tab-glide"
          style={{ transform: `translateX(${glide.x}px)`, width: `${glide.w}px` }}
        />
      )}
      {tabs.map((item) => {
        const active = item.id === tab
        return (
          <button
            key={item.id}
            type="button"
            role="tab"
            id={`${panelId}-tab-${item.id}`}
            aria-controls={panelId}
            aria-selected={active}
            tabIndex={active ? 0 : -1}
            data-testid={`tab-${item.id}`}
            // A tab is a URL change: every caller routes onTab through navigate(),
            // which commits the new route synchronously. The strip is only the
            // control, so the panel swap happens in one commit, with no animation.
            onClick={() => onTab(item.id)}
            className={cn(
              'relative min-h-[var(--zrcin-control-sm,32px)] shrink-0 rounded-md px-3 text-ui transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring/50',
              active
                ? cn('font-medium text-ink', !glide && 'bg-surface-3 shadow-soft')
                : 'text-ink-3 hover:bg-surface-2 hover:text-ink',
            )}
          >
            {item.label}
          </button>
        )
      })}
    </div>
  )
}
