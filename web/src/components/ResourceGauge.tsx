import { cn } from '@cyber/theme'
import { clampPercent, gaugeArcPath, gaugeTone, type GaugeTone } from '@/lib/resource-gauge'

/**
 * 资源表盘：一只 270° 弧加中心百分比（本机 CPU / 内存 / 磁盘）。
 * 文字与弧都用语义色令牌，暗色与亮色主题各读一份；数值走 .zrcin-nums。
 * aria-label 给出完整读数，装饰弧对读屏器隐藏。
 *
 * percent 为 null 表示这一项没有读数（远端执行器或一次性进程不上报用量）：
 * 轨道画成虚线、中心写「—」，不画实心空弧，免得被读成 0% 的真实读数。
 */

const TONE_TEXT: Record<GaugeTone, string> = {
  normal: 'text-ink-2',
  warning: 'text-warning',
  danger: 'text-destructive',
}

const TRACK = gaugeArcPath(100)

export function ResourceGauge({ label, percent, detail }: {
  label: string
  percent: number | null
  detail?: string
}) {
  const empty = percent == null
  const pct = empty ? 0 : clampPercent(percent)
  const tone = gaugeTone(pct)
  const arc = empty ? '' : gaugeArcPath(pct)

  return (
    <div className="flex min-w-0 flex-col items-center gap-1">
      <svg
        viewBox="0 0 96 96"
        className="h-24 w-24"
        role="img"
        aria-label={empty ? `${label} 未上报` : `${label} ${Math.round(pct)}%${detail ? `，${detail}` : ''}`}
      >
        <path
          d={TRACK}
          fill="none"
          stroke="currentColor"
          strokeWidth={8}
          strokeLinecap="round"
          strokeDasharray={empty ? '4 8' : undefined}
          className="text-ink-3/35"
          aria-hidden="true"
        />
        {arc && (
          <path d={arc} fill="none" stroke="currentColor" strokeWidth={8} strokeLinecap="round" className={TONE_TEXT[tone]} aria-hidden="true" />
        )}
        <text
          x={48}
          y={50}
          textAnchor="middle"
          dominantBaseline="central"
          fontSize={18}
          fill="currentColor"
          className={cn('zrcin-nums text-ink', tone === 'danger' && 'text-destructive', empty && 'text-ink-3')}
        >
          {empty ? '—' : `${Math.round(pct)}%`}
        </text>
      </svg>
      <span className="text-caption text-ink-2">{label}</span>
      {detail && <span className="zrcin-nums max-w-full text-center text-meta leading-4 text-ink-3" title={detail}>{detail}</span>}
    </div>
  )
}
