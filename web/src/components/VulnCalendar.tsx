import { useMemo, useState } from 'react'
import { Chip, SkeletonCard } from '@cyber/ui'
import { Panel } from '@/components/Page'
import {
  CALENDAR_WINDOWS,
  buildVulnCalendar,
  calendarColumns,
  type CalendarDay,
  type CalendarUnit,
  type CalendarWindowId,
} from '@/lib/vuln-calendar'
import type { VulnEntry } from '@/lib/types'

/**
 * 漏洞日历热力图：GitHub 贡献图风格。日窗按本地日落到整周格子里，
 * 今日/最近一小时/最近三十分钟按本地小时或分钟落到单行格子里。
 * 颜色是严重度的判定结果（critical/high/medium/low），用语义色 class；
 * 已撤回在来源事实里保留，这里照常计入格子（是否采信由读它的人判断）。
 */

const TONE_CELL: Record<CalendarDay['tone'], string> = {
  critical: 'bg-caution',
  high: 'bg-warning',
  medium: 'bg-info',
  low: 'bg-primary',
  none: 'bg-surface-2',
}

const TONE_LABEL: Record<CalendarDay['tone'], string> = {
  critical: '严重', high: '高危', medium: '中危', low: '低危', none: '无',
}

const WEEKDAY_LABELS = ['日', '一', '二', '三', '四', '五', '六']

/** 月标签跟着整周首格的本地日键走，月初落在周中也能在下一列出现。 */
function monthLabels(days: CalendarDay[]): { week: number; label: string }[] {
  const out: { week: number; label: string }[] = []
  let last = ''
  days.forEach((day, index) => {
    if (index % 7 !== 0) return
    const month = day.date.slice(5, 7)
    if (month !== last) {
      out.push({ week: index / 7, label: `${Number(month)}月` })
      last = month
    }
  })
  return out
}

function cellTitle(day: CalendarDay, unit: CalendarUnit): string {
  const label = unit === 'hour' ? `${day.date} 时` : day.date
  const detail = day.total
    ? `（严重 ${day.critical} · 高危 ${day.high} · 中危 ${day.medium} · 低危 ${day.low} · 未定级 ${day.unlabelled}）`
    : ''
  return `${label}：${day.total} 条${detail}`
}

function tickLabel(day: CalendarDay, unit: CalendarUnit): string {
  const time = day.date.slice(11)
  return unit === 'hour' ? `${time}时` : time
}

export function VulnCalendar({ vulns, loading }: { vulns: VulnEntry[]; loading?: boolean }) {
  const [windowId, setWindowId] = useState<CalendarWindowId>('year')
  const cal = useMemo(() => buildVulnCalendar(vulns, windowId), [vulns, windowId])
  const dayGrid = cal.unit === 'day'
  const labels = dayGrid ? monthLabels(cal.days) : []
  // 单行格子的轴标签：小时每 4 格、60 分钟每 10 格、30 分钟每 5 格。
  const every = cal.unit === 'hour' ? 4 : cal.window === 'minute30' ? 5 : 10
  // 日窗列等分卡片宽度；短窗每格固定 14px，不随卡片变宽把小时/分钟格撑大。
  const tickClass = dayGrid ? 'min-w-[11px] flex-1 text-ink-3' : 'w-3.5 shrink-0 text-ink-3'
  const columnClass = dayGrid ? 'flex min-w-[11px] flex-1 flex-col gap-[3px]' : 'flex w-3.5 shrink-0 flex-col gap-[3px]'

  // 日窗 7 天一列；短窗按小时/分钟粒度每格一列，横向单行。
  const columns = calendarColumns(cal.days, cal.unit)

  return (
    <Panel
      title={<span>漏洞日历 <span className="zrcin-nums ml-1 text-meta font-normal text-ink-3">{cal.total} 条</span></span>}
      extra={
        <div className="flex items-center gap-1.5" role="group" aria-label="漏洞日历时间范围">
          {CALENDAR_WINDOWS.map((w) => (
            <Chip key={w.id} active={windowId === w.id} onClick={() => setWindowId(w.id)}>{w.label}</Chip>
          ))}
        </div>
      }
      bodyClassName="p-4"
    >
      {loading ? (
        <SkeletonCard />
      ) : (
        <div className="space-y-3">
          <div className="overflow-x-auto pb-1">
            <div className="min-w-max">
              {/* 周列等分卡片宽度（最小 11px，再窄就横向滚动）：固定 11px 时
                  53 周只占约四分之三宽度，右侧整块留白。短窗沿用同一套格子。 */}
              <div className="mb-1 flex gap-[3px]">
                {dayGrid && <span className="w-6 shrink-0" aria-hidden="true" />}
                {dayGrid
                  ? columns.map((_, wi) => {
                    const label = labels.find((l) => l.week === wi)
                    return (
                      <span key={wi} className={tickClass}>
                        {label?.label ? <span className="relative left-0 top-0 block w-[40px] text-eyebrow leading-none">{label.label}</span> : null}
                      </span>
                    )
                  })
                  : cal.days.map((day, index) => (
                    <span key={day.date} className={tickClass}>
                      {index % every === 0
                        ? <span className="block whitespace-nowrap text-eyebrow leading-none">{tickLabel(day, cal.unit)}</span>
                        : null}
                    </span>
                  ))}
              </div>
              <div className="flex gap-[3px]">
                {dayGrid && (
                  <div className="flex w-6 shrink-0 flex-col gap-[3px]">
                    {WEEKDAY_LABELS.map((d, i) => (
                      <span key={i} className="flex h-[11px] items-center text-eyebrow leading-none text-ink-3">{i % 2 === 0 ? d : ''}</span>
                    ))}
                  </div>
                )}
                {columns.map((col, wi) => (
                  <div key={wi} className={columnClass}>
                    {col.map((day) => (
                      <span
                        key={day.date}
                        className={`aspect-square w-full rounded-[2px] ${TONE_CELL[day.tone]}`}
                        title={cellTitle(day, cal.unit)}
                      />
                    ))}
                  </div>
                ))}
              </div>
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-caption text-ink-3">
            <span>少</span>
            {(['low', 'medium', 'high', 'critical'] as const).map((tone) => (
              <span key={tone} className="flex items-center gap-1.5">
                <span className={`h-2.5 w-2.5 rounded-[2px] ${TONE_CELL[tone]}`} /> {TONE_LABEL[tone]}
              </span>
            ))}
            <span className="ml-auto zrcin-nums">{cal.first} → {cal.last}</span>
            <span>本地时间</span>
          </div>
        </div>
      )}
    </Panel>
  )
}
