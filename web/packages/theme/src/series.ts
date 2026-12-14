/**
 * 系列（series）：控制台与运行态势大屏的配色身份，来自大屏原型的十套主题。
 * 只存身份与文案；每套的实际色值在 `web/src/app.css` 的 `[data-series]` 块里，
 * 与明/暗两套底色各自成对。默认 `forge`，即控制台原本的冰蓝。
 */
export const SERIES = [
  { id: 'ops', code: '01', name: 'OPS', label: '纸面工程' },
  { id: 'spider', code: '02', name: 'SPIDER', label: '蛛网战术' },
  { id: 'neural', code: '03', name: 'NEURAL', label: '神经星环' },
  { id: 'factory', code: '04', name: 'FACTORY', label: '机器人工厂' },
  { id: 'nebula', code: '05', name: 'NEBULA', label: '星核蜘蛛' },
  { id: 'forge', code: '06', name: 'FORGE', label: '视界熔炉' },
  { id: 'works', code: '07', name: 'WORKS', label: '天工开物' },
  { id: 'ion', code: '08', name: 'ION', label: '离子回路' },
  { id: 'park', code: '09', name: 'PARK', label: '智造园区' },
  { id: 'hq', code: '10', name: 'HQ', label: '智能总部' },
] as const

export type Series = (typeof SERIES)[number]['id']

/** 与 ThemeProvider 的默认值一致：不选系列时就是控制台原本的冰蓝脸面。 */
export const DEFAULT_SERIES: Series = 'forge'

export function isSeries(value: string | null | undefined): value is Series {
  return SERIES.some((s) => s.id === value)
}
