import { createContext, useContext } from 'react'

/**
 * Theme context only. The colour palette lives in `web/src/app.css`
 * (`:root` / `.dark` / `@theme inline`) — the single source of truth.
 *
 * This file used to carry a second, drifted palette (`aspect-*` tokens, blue
 * accent): nothing consumed it, `rounded-md` resolved differently under the
 * old v3 preset, and it contradicted app.css. It is removed so a second
 * "truth" cannot be resurrected by accident; the only consumer contract left
 * is the dark/light toggle below.
 */
export type Theme = 'dark' | 'light'

export interface ThemeContextValue {
  theme: Theme
  isDark: boolean
  setTheme: (theme: Theme) => void
  toggle: () => void
}

export const ThemeContext = createContext<ThemeContextValue>({
  theme: 'dark',
  isDark: true,
  setTheme: () => {},
  toggle: () => {},
})

export function useTheme(): ThemeContextValue {
  return useContext(ThemeContext)
}
