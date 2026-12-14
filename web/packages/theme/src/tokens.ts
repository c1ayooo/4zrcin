import { createContext, useContext } from 'react'
import type { Series } from './series'

/**
 * Theme context only. The colour palette lives in `web/src/app.css`
 * (`:root` / `.dark` / `[data-series]` / `@theme inline`) — the single source
 * of truth.
 *
 * This file used to carry a second, drifted palette (`aspect-*` tokens, blue
 * accent): nothing consumed it, `rounded-md` resolved differently under the
 * old v3 preset, and it contradicted app.css. It is removed so a second
 * "truth" cannot be resurrected by accident; the only consumer contract left
 * is the theme + series switch below.
 */
export type Theme = 'dark' | 'light'

export interface ThemeContextValue {
  theme: Theme
  isDark: boolean
  /** 亮色/暗色：底色、面板与文字的整套明暗档。 */
  setTheme: (theme: Theme) => void
  toggle: () => void
  /** 系列：冰蓝、蛛粉、工厂琥珀等十套配色身份，明暗两套各自成对。 */
  series: Series
  setSeries: (series: Series) => void
}

export const ThemeContext = createContext<ThemeContextValue>({
  theme: 'dark',
  isDark: true,
  setTheme: () => {},
  toggle: () => {},
  series: 'forge',
  setSeries: () => {},
})

export function useTheme(): ThemeContextValue {
  return useContext(ThemeContext)
}
