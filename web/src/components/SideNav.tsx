import { useContext } from 'react'
import type { LucideIcon } from 'lucide-react'
import { cn } from '@cyber/theme'
import { Badge } from '@cyber/ui'
import { RailCollapsedContext } from './ConsoleRail'

/** One rail item: icon + label, with the active row reading as "you are here".
 *  In the collapsed rail it degrades to a centered icon with the label as a
 *  hover/tooltip title, so the row keeps its accessible name. */
export function SideNav({
  active,
  icon: Icon,
  label,
  onClick,
  onIntent,
  badge,
  badgeTitle,
}: {
  active: boolean
  icon: LucideIcon
  label: string
  onClick: () => void
  /**
   * Fired when the row is reached for (hover, focus, pointer down), not only
   * when it activates. The shell uses it to start downloading the page's chunk,
   * so the click swaps content instead of showing the fallback. Must stay
   * side-effect-only: it never changes the row.
   */
  onIntent?: () => void
  /** A live count, or one of the unknown-state words (未查询 / 不可用). A count of
   *  0 is never passed: the badge renders nothing instead of a zero. */
  badge?: number | string
  /** Why the badge is not an exact number; read on hover and by screen readers. */
  badgeTitle?: string
}) {
  const collapsed = useContext(RailCollapsedContext)
  return (
    <button
      type="button"
      aria-current={active ? 'page' : undefined}
      title={collapsed ? label : undefined}
      // The label already carries the name; the badge is a live count appended to
      // it, and the active row announces "current page" through aria-current, so
      // no extra aria-label can drift out of sync with the visible text.
      onClick={onClick}
      // "Reached for" covers hover, keyboard focus and a finger: a touch device
      // never fires mouseenter, and pointerdown lands before the click, so the
      // chunk is already on its way when the row activates.
      onMouseEnter={onIntent}
      onFocus={onIntent}
      onPointerDown={onIntent}
      className={cn(
        'zrcin-nav-item group relative flex min-h-10 w-full items-center gap-2.5 rounded-lg px-3 py-1.5 text-left text-ui transition-colors min-[2200px]:min-h-11',
        'focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50',
        active ? 'font-semibold text-ink' : 'font-normal text-ink-2 hover:bg-surface-2 hover:text-ink',
        collapsed && 'justify-center px-0',
      )}
    >
      <Icon aria-hidden="true" className={cn('h-4 w-4 shrink-0', active ? 'text-primary' : 'text-ink-3 group-hover:text-ink-2')} />
      {!collapsed && <span className="min-w-0 flex-1 truncate">{label}</span>}
      {/* A number is a count; a word is the backend saying "not known", which
          must not be rendered as a zero. Both sit in the same slot so the row
          never reflows when the state changes. A word badge carries its 待办
          prefix: bare 未查询 / 不可用 next to the page name read as "this page is
          unavailable", while the state is about the operator inbox. */}
      {!collapsed && (typeof badge === 'string' ? (
        <Badge variant="outline" size="sm" className="shrink-0" title={badgeTitle}>
          待办 {badge}
        </Badge>
      ) : badge !== undefined && badge > 0 ? (
        <Badge variant="warning" className="zrcin-nums shrink-0 font-mono" title={badgeTitle}>
          {badge}
        </Badge>
      ) : null)}
    </button>
  )
}
