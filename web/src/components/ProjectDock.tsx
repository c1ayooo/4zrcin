// Bottom icon-only dock for the project shell. It is a shortcut strip, not a
// second navigation model: the rail keeps the full tree and its labels, while
// the dock carries the four moves an operator makes without looking. Each icon
// keeps an accessible name; no visible label competes with the map or a chart.
//
// The surface is intentionally solid and square-ish: this console never uses
// decorative blur, glass glow or fat capsule radii. The dock only inherits the
// shared card/hairline recipe and the same 1px active edge as the rail.

import { Activity, LayoutDashboard, Plus, Waypoints, type LucideIcon } from 'lucide-react'
import { Button } from '@cyber/ui'
import { cn } from '@cyber/theme'

type DockView = 'overview' | 'graph' | 'runs'

const DOCK_ITEMS: readonly { id: DockView; label: string; icon: LucideIcon }[] = [
  { id: 'overview', label: '概览', icon: LayoutDashboard },
  { id: 'graph', label: '图谱', icon: Waypoints },
  { id: 'runs', label: '会话', icon: Activity },
]

export function ProjectDock({ view, onSelect, onCreateIntent }: {
  view: string
  onSelect: (view: DockView) => void
  onCreateIntent: () => void
}) {
  return (
    <div className="zrcin-action-dock" role="toolbar" aria-label="快捷动作" data-testid="project-dock">
      {DOCK_ITEMS.map(({ id, label, icon: Icon }) => (
        <Button
          key={id}
          type="button"
          size="icon-sm"
          variant="ghost"
          aria-label={label}
          aria-current={view === id ? 'page' : undefined}
          title={label}
          onClick={() => onSelect(id)}
          className={cn('text-ink-3 hover:text-ink', view === id && 'zrcin-dock-active bg-surface-3 text-ink')}
        >
          <Icon className="size-4" aria-hidden="true" />
        </Button>
      ))}
      <span className="mx-0.5 h-4 w-px bg-hairline" aria-hidden="true" />
      <Button
        type="button"
        size="icon-sm"
        variant="ghost"
        aria-label="新建意图"
        title="新建意图"
        onClick={onCreateIntent}
        className="text-ink-3 hover:text-ink"
      >
        <Plus className="size-4" aria-hidden="true" />
      </Button>
    </div>
  )
}
