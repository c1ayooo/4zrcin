import { clsx, type ClassValue } from 'clsx'
import { extendTailwindMerge } from 'tailwind-merge'

/*
 * The default merge tables do not know the Tailwind v4 custom theme names in
 * `web/src/app.css`, so a caller override like `cn('text-ui', 'text-[13px]')`
 * kept BOTH font-size declarations and the winner was CSS order, not intent.
 * Register the custom ramp names under `font-size` and the ink names under
 * `text-color` so conflicting classes resolve by group like every other
 * utility.
 */
const twMerge = extendTailwindMerge({
  extend: {
    classGroups: {
      'font-size': [
        'text-eyebrow',
        'text-caption',
        'text-ui',
        'text-body',
        'text-body-lg',
        'text-h1',
        'text-h2',
        'text-h3',
        'text-h4',
        'text-stat',
      ],
      'text-color': ['text-ink', 'text-ink-2', 'text-ink-3'],
    },
  },
})

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}
