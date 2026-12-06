import { Moon, Sun } from 'lucide-react'
import { Button } from './button'
import { cn } from '@cyber/theme'

export interface ThemeToggleProps {
  isDark: boolean
  onToggle: () => void
  className?: string
  size?: 'default' | 'sm'
  toLightLabel?: string
  toDarkLabel?: string
}

export function ThemeToggle({
  isDark,
  onToggle,
  className,
  size = 'default',
  toLightLabel = 'Switch to light theme',
  toDarkLabel = 'Switch to dark theme',
}: ThemeToggleProps) {
  const iconSize = size === 'sm' ? 'h-3.5 w-3.5' : 'h-4 w-4'
  // Token-based instead of the old hardcoded h-9/h-7: a hardcoded size overrode
  // the Button `icon` height and shrank again exactly on the wide viewports
  // where `--zrcin-control` grows.
  const btnSize =
    size === 'sm'
      ? 'h-[calc(var(--zrcin-control,36px)-8px)] w-[calc(var(--zrcin-control,36px)-8px)]'
      : 'h-[var(--zrcin-control,36px)] w-[var(--zrcin-control,36px)]'

  return (
    <Button
      type="button"
      variant="ghost"
      size="icon"
      aria-label={isDark ? toLightLabel : toDarkLabel}
      onClick={onToggle}
      className={cn(btnSize, 'shrink-0 text-muted-foreground', className)}
    >
      {isDark ? <Sun className={iconSize} /> : <Moon className={iconSize} />}
    </Button>
  )
}
