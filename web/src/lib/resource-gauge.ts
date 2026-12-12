/**
 * 本机资源表盘的纯几何与格式化。
 *
 * 判定边界：表盘只把服务端给的百分比画成 270° 圆弧（左下 225° 起、顺时针到
 * 右下 495°），不重新计算占用、不做单位换算以外的推断；tone 只按阈值选色，
 * 阈值是展示约定（75 起警示、90 起危险），不改后端读数。
 */

export type GaugeTone = 'normal' | 'warning' | 'danger'

/** 圆弧从 7:30 方向起，顺时针扫 270°，到 4:30 方向。 */
export const GAUGE_START_DEG = 225
export const GAUGE_SWEEP_DEG = 270

export interface GaugePoint {
  x: number
  y: number
}

/** 角度按 0° = 12 点、顺时针增大换算成 SVG 坐标。 */
export function gaugePoint(deg: number, cx = 48, cy = 48, r = 38): GaugePoint {
  const rad = (deg * Math.PI) / 180
  return { x: cx + r * Math.sin(rad), y: cy - r * Math.cos(rad) }
}

export function clampPercent(value: number): number {
  if (!Number.isFinite(value)) return 0
  if (value < 0) return 0
  if (value > 100) return 100
  return value
}

/** 0 返回空串（不画值弧），100 返回整条弧。 */
export function gaugeArcPath(percent: number, cx = 48, cy = 48, r = 38): string {
  const pct = clampPercent(percent)
  if (pct <= 0) return ''
  const sweep = (GAUGE_SWEEP_DEG * pct) / 100
  const start = gaugePoint(GAUGE_START_DEG, cx, cy, r)
  const end = gaugePoint(GAUGE_START_DEG + sweep, cx, cy, r)
  const large = sweep > 180 ? 1 : 0
  return `M ${start.x.toFixed(2)} ${start.y.toFixed(2)} A ${r} ${r} 0 ${large} 1 ${end.x.toFixed(2)} ${end.y.toFixed(2)}`
}

export function gaugeTone(percent: number): GaugeTone {
  const pct = clampPercent(percent)
  if (pct >= 90) return 'danger'
  if (pct >= 75) return 'warning'
  return 'normal'
}

export function usagePercent(used: number, total: number): number {
  if (!Number.isFinite(used) || !Number.isFinite(total) || total <= 0) return 0
  return clampPercent((used / total) * 100)
}

const UNITS = ['B', 'KB', 'MB', 'GB', 'TB'] as const

function unitIndex(bytes: number): number {
  let value = bytes
  let unit = 0
  while (value >= 1024 && unit < UNITS.length - 1) {
    value /= 1024
    unit++
  }
  return unit
}

/** 二进制单位，保留一位小数（B 不带小数）；负数与非数按 0 处理。 */
export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  const unit = unitIndex(bytes)
  const value = bytes / 1024 ** unit
  const digits = unit === 0 || value >= 100 ? 0 : 1
  return `${value.toFixed(digits)} ${UNITS[unit]}`
}

/**
 * 表盘下的一行「已用 / 总量」：两侧共用总量的单位，省掉一半字符，
 * 三列并排的窄卡片里也能一次读完；用量小到在该单位下读成 0.0 时退回两个完整值。
 */
export function formatBytesPair(used: number, total: number): string {
  if (!Number.isFinite(total) || total <= 0) return formatBytes(used)
  const unit = unitIndex(total)
  if (unit === 0) return `${Math.max(0, Math.round(used))} / ${Math.round(total)} B`
  const scale = 1024 ** unit
  const u = Math.max(0, used) / scale
  const t = total / scale
  if (u > 0 && u < 0.05) return `${formatBytes(used)} / ${formatBytes(total)}`
  const digits = t >= 100 ? 0 : 1
  return `${u.toFixed(digits)} / ${t.toFixed(digits)} ${UNITS[unit]}`
}
