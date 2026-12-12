// 漏洞日历热力图的复现测试。
//
// 失败原因：概览页第一次加热力图时，需要把漏洞条目按 created_at 稳定地落到
// 日历格子——同一条漏洞不能因渲染次数换列，未知等级不能伪装成 low，窗口外
// 的旧漏洞不能计入总数。后来操作员要求短窗（今日 / 最近一小时 / 最近三十分钟），
// 用 UTC 日键会让本地当天跨日、月标签与格子错开，所以这里同时锁本地口径。
// 边界：空库、跨月、跨时区、未知 severity、无效日期、短窗起止。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { buildVulnCalendar, calendarColumns, calendarRange } from '../src/lib/vuln-calendar.ts'
import type { VulnEntry } from '../src/lib/types.ts'

const NOW = new Date('2026-12-11T12:00:00Z')

function vuln(id: string, created_at: string, severity?: string): VulnEntry {
  return {
    id, project_id: 'p', source_id: id, title: id,
    created_at, updated_at: created_at, severity,
  }
}

test('日历范围按整周对齐，首日周日、末日周六', () => {
  const keys = calendarRange('2026-12-11', 2)
  assert.equal(keys.length, 14)
  assert.equal(new Date(keys[0] + 'T12:00:00').getDay(), 0)
  assert.equal(new Date(keys[13] + 'T12:00:00').getDay(), 6)
})

test('空库每天 0，总数 0', () => {
  const cal = buildVulnCalendar([], 4, NOW)
  assert.equal(cal.days.length, 28)
  assert.equal(cal.total, 0)
  assert.ok(cal.days.every((d) => d.total === 0 && d.tone === 'none'))
})

test('同日多条按严重度取最高主色并分别计数', () => {
  const cal = buildVulnCalendar([
    vuln('v1', new Date(2026, 11, 10, 1).toISOString(), 'low'),
    vuln('v2', new Date(2026, 11, 10, 9).toISOString(), 'high'),
    vuln('v3', new Date(2026, 11, 10, 20).toISOString(), 'critical'),
    vuln('v4', new Date(2026, 11, 10, 22).toISOString(), 'medium'),
  ], 4, NOW)
  const day = cal.days.find((d) => d.date === '2026-12-10')!
  assert.equal(day.total, 4)
  assert.equal(day.critical, 1)
  assert.equal(day.high, 1)
  assert.equal(day.medium, 1)
  assert.equal(day.low, 1)
  assert.equal(day.tone, 'critical')
})

test('未知 severity 落 unlabelled，不伪装成 low', () => {
  const cal = buildVulnCalendar([vuln('v', new Date(2026, 11, 9, 0).toISOString(), 'informational')], 4, NOW)
  const day = cal.days.find((d) => d.date === '2026-12-09')!
  assert.equal(day.unlabelled, 1)
  assert.equal(day.low, 0)
  assert.equal(day.tone, 'none')
})

test('跨窗口与无效日期不计数，同输入两次结果一致', () => {
  const vs = [
    vuln('old', '2020-01-01T00:00:00Z', 'high'),
    vuln('bad', 'not-a-date', 'high'),
    vuln('in', new Date(2026, 11, 8, 0).toISOString(), 'high'),
  ]
  const a = buildVulnCalendar(vs, 4, NOW)
  const b = buildVulnCalendar(vs, 4, NOW)
  assert.equal(a.total, 1)
  assert.deepEqual(a.days, b.days)
})

test('日格用本地日键，跨午夜的漏洞落在操作员看到的那天', () => {
  // 用本地时间构造再转 ISO：无论测试机在哪个时区，这条漏洞都是本地前一日 23:30。
  const now = new Date(2026, 11, 11, 0, 30)
  const v = vuln('late', new Date(2026, 11, 10, 23, 30).toISOString(), 'high')
  const cal = buildVulnCalendar([v], 1, now)
  assert.equal(cal.unit, 'day')
  assert.equal(cal.total, 1)
  assert.equal(cal.days.find((d) => d.date === '2026-12-10')?.total, 1)
})

test('今日是本地 24 小时格，昨天的漏洞不混进来', () => {
  const now = new Date(2026, 11, 11, 15, 10, 30)
  const vs = [
    vuln('a', new Date(2026, 11, 11, 14, 5).toISOString(), 'low'),
    vuln('b', new Date(2026, 11, 11, 15, 2).toISOString(), 'high'),
    vuln('c', new Date(2026, 11, 10, 23, 59).toISOString(), 'critical'),
  ]
  const cal = buildVulnCalendar(vs, 'today', now)
  assert.equal(cal.unit, 'hour')
  assert.equal(cal.days.length, 24)
  assert.equal(cal.total, 2)
  assert.equal(cal.days.find((d) => d.date === '2026-12-11T14')?.total, 1)
  assert.equal(cal.days.find((d) => d.date === '2026-12-11T15')?.tone, 'high')
  assert.equal(cal.first.endsWith('T00'), true)
  assert.equal(cal.last.endsWith('T23'), true)
})

test('最近一小时与三十分钟按本地分钟收口，窗口外的旧条目不计', () => {
  const now = new Date(2026, 11, 11, 15, 10, 30)
  const vs = [
    vuln('a', new Date(2026, 11, 11, 14, 20).toISOString(), 'high'),
    vuln('b', new Date(2026, 11, 11, 14, 45).toISOString(), 'low'),
    vuln('c', new Date(2026, 11, 11, 15, 0).toISOString(), 'medium'),
    vuln('d', new Date(2026, 11, 11, 15, 9).toISOString(), 'critical'),
  ]
  const hour = buildVulnCalendar(vs, 'hour', now)
  assert.equal(hour.unit, 'minute')
  assert.equal(hour.days.length, 60)
  assert.equal(hour.first, '2026-12-11T14:11')
  assert.equal(hour.last, '2026-12-11T15:10')
  assert.equal(hour.total, 4)
  const half = buildVulnCalendar(vs, 'minute30', now)
  assert.equal(half.days.length, 30)
  assert.equal(half.first, '2026-12-11T14:41')
  assert.equal(half.total, 3)
  assert.equal(half.days.find((d) => d.date === '2026-12-11T15:09')?.tone, 'critical')
})

// 失败原因：短窗曾把 24/60/30 个格子塞进同一个 flex-col，格子被 w-full +
// aspect-square 撑到卡片宽，切「今日」时整卡变成一根巨柱。每格一列才是
// 小时/分钟粒度，卡片尺寸也才和日窗一致。
test('短窗按小时/分钟每格一列，日窗仍是整周 7 天一列', () => {
  const hours = buildVulnCalendar([], 'today', NOW).days
  assert.equal(calendarColumns(hours, 'hour').length, 24)
  assert.deepEqual(calendarColumns(hours, 'hour').map((c) => c.length), Array(24).fill(1))

  const minutes = buildVulnCalendar([], 'minute30', NOW).days
  assert.deepEqual(calendarColumns(minutes, 'minute').map((c) => c.length), Array(30).fill(1))

  const days = buildVulnCalendar([], 2, NOW).days
  assert.deepEqual(calendarColumns(days, 'day').map((c) => c.length), [7, 7])
})

test('短窗格子列固定宽度，不随卡片拉伸也不堆进单列', () => {
  const component = readFileSync(new URL('../src/components/VulnCalendar.tsx', import.meta.url), 'utf8')
  assert.match(component, /w-3\.5 shrink-0 flex-col/)
  assert.doesNotMatch(component, /columns\.push\(cal\.days\)/)
})

test('日历卡给出五档时间范围并声明本地口径', () => {
  const component = readFileSync(new URL('../src/components/VulnCalendar.tsx', import.meta.url), 'utf8')
  const lib = readFileSync(new URL('../src/lib/vuln-calendar.ts', import.meta.url), 'utf8')
  assert.match(component, /aria-label="漏洞日历时间范围"/)
  assert.match(component, /CALENDAR_WINDOWS\.map/)
  for (const label of ['过去一年', '近半年', '今日', '最近一小时', '最近三十分钟']) {
    assert.match(lib, new RegExp(label), `缺少时间档：${label}`)
  }
  assert.match(component, /本地时间/)
})
