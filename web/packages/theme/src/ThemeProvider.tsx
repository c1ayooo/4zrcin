import { useState, useCallback, useEffect, type ReactNode } from 'react'
import { ThemeContext, type Theme } from './tokens'
import { DEFAULT_SERIES, isSeries, type Series } from './series'

const STORAGE_KEY = 'aspect-theme'
const SERIES_KEY = 'aspect-series'

interface ThemeProviderProps {
  initial?: Theme
  initialSeries?: Series
  storageKey?: string
  seriesKey?: string
  className?: string
  children: ReactNode
}

export function ThemeProvider({ initial, initialSeries, storageKey, seriesKey, className, children }: ThemeProviderProps) {
  const key = storageKey ?? STORAGE_KEY
  const skey = seriesKey ?? SERIES_KEY

  const [theme, setThemeState] = useState<Theme>(() => {
    if (initial) return initial
    try {
      const v = localStorage.getItem(key)
      if (v === 'light' || v === 'dark') return v
    } catch { /* noop */ }
    return 'dark'
  })

  const [series, setSeriesState] = useState<Series>(() => {
    if (initialSeries) return initialSeries
    try {
      const v = localStorage.getItem(skey)
      if (isSeries(v)) return v
    } catch { /* noop */ }
    return DEFAULT_SERIES
  })

  const setTheme = useCallback((t: Theme) => {
    setThemeState(t)
    try { localStorage.setItem(key, t) } catch { /* noop */ }
  }, [key])

  const toggle = useCallback(() => {
    setTheme(theme === 'dark' ? 'light' : 'dark')
  }, [theme, setTheme])

  const setSeries = useCallback((s: Series) => {
    setSeriesState(s)
    try { localStorage.setItem(skey, s) } catch { /* noop */ }
  }, [skey])

  useEffect(() => {
    const root = document.documentElement
    root.classList.toggle('dark', theme === 'dark')
    root.dataset.series = series
    root.style.colorScheme = theme
  }, [theme, series])

  return (
    <ThemeContext.Provider value={{ theme, isDark: theme === 'dark', setTheme, toggle, series, setSeries }}>
      <div className={className ?? 'h-full bg-background text-foreground font-sans antialiased'}>
        {children}
      </div>
    </ThemeContext.Provider>
  )
}
