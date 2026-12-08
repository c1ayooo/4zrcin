import { createContext, useContext, useEffect, useState, type ReactNode } from 'react'
import { Menu, PanelLeftClose, PanelLeftOpen } from 'lucide-react'
import { Button, Sheet, SheetContent, SheetDescription, SheetTitle, SheetTrigger } from '@cyber/ui'
import { cn } from '@cyber/theme'
import { Brand } from './Brand'
import { pageHeaderMinHeight } from './Page'

/** Desktop rail collapse state. The shells' nav pieces (group labels, items)
 *  read it to drop their labels; the drawer never collapses. */
export const RailCollapsedContext = createContext(false)

const COLLAPSE_KEY = 'zrcin-rail-collapsed'

function readCollapsed(): boolean {
  try {
    return typeof window !== 'undefined' && window.localStorage.getItem(COLLAPSE_KEY) === '1'
  } catch {
    return false
  }
}

function writeCollapsed(value: boolean) {
  try {
    window.localStorage.setItem(COLLAPSE_KEY, value ? '1' : '0')
  } catch {
    // Preference persistence is best-effort; the toggle still works.
  }
}

/** The shell's first tab stop: jump past the rail and its repeated navigation
 *  into the page's <main> landmark (Page renders it with `tabIndex={-1}`). */
function SkipLink() {
  return (
    <a href="#zrcin-main" className="zrcin-skip-link">
      跳到主要内容
    </a>
  )
}

function CollapseToggle({ collapsed, onToggle }: { collapsed: boolean; onToggle: () => void }) {
  const label = collapsed ? '展开导航栏' : '收起导航栏'
  return (
    <button
      type="button"
      onClick={onToggle}
      aria-label={label}
      title={label}
      className="flex h-8 w-8 flex-none items-center justify-center rounded-lg text-ink-3 transition-colors hover:bg-surface-2 hover:text-ink focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
    >
      {collapsed ? (
        <PanelLeftOpen className="h-4 w-4" aria-hidden="true" />
      ) : (
        <PanelLeftClose className="h-4 w-4" aria-hidden="true" />
      )}
    </button>
  )
}

/** Group heading inside the shell's nav; collapses away with the rail. */
export function RailGroupLabel({ children }: { children: ReactNode }) {
  const collapsed = useContext(RailCollapsedContext)
  if (collapsed) return null
  return <div className="zrcin-eyebrow mb-2 px-3">{children}</div>
}

/** Both workspaces share the same rail; on small screens it becomes a modal
 * drawer so the operator can still use the page at its full width.
 *
 * The drawer is a Radix dialog, which already supplies the platform modal
 * semantics (focus containment, inert background, Esc/dismiss, focus return to
 * the trigger). What this shell adds is the landmark structure — skip link,
 * header for the compact bar, labelled aside for the rail — and scroll
 * containment so a gesture inside the open drawer cannot chain to the page.
 *
 * The desktop rail can collapse to a 56px icon strip; the preference survives
 * reloads in localStorage and is shared by both shells. */
export function ConsoleRail({ title, active, context, children, footer }: {
  title: string
  active: string
  context?: ReactNode
  children: ReactNode
  footer: ReactNode
}) {
  const [open, setOpen] = useState(false)
  const [collapsed, setCollapsed] = useState(readCollapsed)
  const toggleCollapsed = () => setCollapsed((v) => {
    writeCollapsed(!v)
    return !v
  })
  useEffect(() => { setOpen(false) }, [active])
  useEffect(() => {
    // Guarded: tests and restricted embeds can render the shell without
    // matchMedia, and the drawer must not fail just because the breakpoint is
    // unavailable.
    if (typeof window.matchMedia !== 'function') return
    const wide = window.matchMedia('(min-width: 1024px)')
    const resize = () => { if (wide.matches) setOpen(false) }
    wide.addEventListener('change', resize)
    return () => wide.removeEventListener('change', resize)
  }, [])
  const contents = <>
    <div className="zrcin-rail-brand shrink-0 px-5 pb-4 pt-6">
      <Brand width={84} />
    </div>
    <div className="mx-3 mb-2 border-t border-hairline px-2.5 pt-3 text-caption font-medium text-ink-3">{title}</div>
    {context && <div className="mx-3 mb-3 shrink-0">{context}</div>}
    {children}
    <div className="m-3 mt-auto shrink-0 border-t border-hairline pt-3">{footer}</div>
  </>
  return <>
    <SkipLink />
    <header className={cn('zrcin-rail mx-3.5 flex shrink-0 items-center justify-between rounded-xl border border-hairline px-4 shadow-soft sm:mx-6 lg:hidden', pageHeaderMinHeight)}>
      <Brand width={104} />
      <Sheet open={open} onOpenChange={setOpen}>
        <SheetTrigger asChild><Button size="sm" variant="outline" className="gap-1.5" aria-label="打开导航"><Menu className="h-4 w-4" />导航</Button></SheetTrigger>
        <SheetContent side="left" closeLabel="关闭导航" className="zrcin-rail flex w-[280px] max-w-[85vw] flex-col gap-0 overscroll-contain p-0" style={{ paddingBottom: 'env(safe-area-inset-bottom, 0px)' }} onClick={event => {
          if (event.target instanceof Element && event.target.closest('nav button')) setOpen(false)
        }}>
          <SheetTitle className="sr-only">{title}导航</SheetTitle>
          <SheetDescription className="sr-only">选择页面；按 Escape 或关闭按钮返回工作区。</SheetDescription>
          {contents}
        </SheetContent>
      </Sheet>
    </header>
    <aside
      aria-label={`${title}导航`}
      className={cn('zrcin-rail hidden shrink-0 flex-col overflow-hidden rounded-xl border border-hairline shadow-soft lg:flex', collapsed ? 'w-14' : 'w-[216px] xl:w-[228px]')}
      style={{ paddingBottom: 'env(safe-area-inset-bottom, 0px)' }}
    >
      <div className={cn('flex shrink-0 items-center px-4', pageHeaderMinHeight, collapsed ? 'justify-center px-1' : 'justify-between')}>
        {!collapsed && <Brand width={84} />}
        <CollapseToggle collapsed={collapsed} onToggle={toggleCollapsed} />
      </div>
      {!collapsed && <div className="mx-3 mb-2 border-t border-hairline px-2.5 pt-3 text-caption font-medium text-ink-3">{title}</div>}
      {!collapsed && context && <div className="mx-3 mb-3 shrink-0">{context}</div>}
      <RailCollapsedContext.Provider value={collapsed}>
        <div className="flex min-h-0 flex-1 flex-col">{children}</div>
      </RailCollapsedContext.Provider>
      {!collapsed && <div className="m-3 mt-auto shrink-0 border-t border-hairline pt-3">{footer}</div>}
    </aside>
  </>
}
