// 本机资源表盘的几何回归。
// 失败原因：弧角写错时表盘仍是"能看"的圆环，只是满格与空格的方向颠倒，截图
// 很难发现；单位换算错会把 1.5 GB 显示成 1.4 GB。
// 边界：只测纯函数（角度、路径、阈值、格式化），不测 SVG 渲染。
import test from 'node:test'
import assert from 'node:assert/strict'
import {
  clampPercent,
  formatBytes,
  formatBytesPair,
  gaugeArcPath,
  gaugePoint,
  gaugeTone,
  usagePercent,
} from '../src/lib/resource-gauge.ts'

test('表盘从 7:30 起、12 点在顶、4:30 收尾', () => {
  const start = gaugePoint(225)
  assert.ok(Math.abs(start.x - 21.13) < 0.01 && Math.abs(start.y - 74.87) < 0.01, `起点 ${start.x},${start.y}`)
  const top = gaugePoint(360)
  assert.ok(Math.abs(top.x - 48) < 0.01 && Math.abs(top.y - 10) < 0.01, `顶点 ${top.x},${top.y}`)
  const end = gaugePoint(495)
  assert.ok(Math.abs(end.x - 74.87) < 0.01 && Math.abs(end.y - 74.87) < 0.01, `终点 ${end.x},${end.y}`)
})

test('0 不画值弧，满格是一条 270° 大弧', () => {
  assert.equal(gaugeArcPath(0), '')
  const full = gaugeArcPath(100)
  assert.match(full, /^M .* A 38 38 0 1 1 /)
  const half = gaugeArcPath(50)
  assert.match(half, /0 0 1 /, '半程弧小于 180°，large-arc-flag 应为 0')
})

test('百分比与阈值', () => {
  assert.equal(clampPercent(-5), 0)
  assert.equal(clampPercent(140), 100)
  assert.equal(clampPercent(Number.NaN), 0)
  assert.equal(gaugeTone(74.9), 'normal')
  assert.equal(gaugeTone(75), 'warning')
  assert.equal(gaugeTone(89.9), 'warning')
  assert.equal(gaugeTone(90), 'danger')
})

test('占用比例在缺总量时为 0', () => {
  assert.equal(usagePercent(0, 0), 0)
  assert.equal(usagePercent(1, 4), 25)
  assert.equal(usagePercent(8, 4), 100)
})

test('字节格式化读作二进制单位', () => {
  assert.equal(formatBytes(0), '0 B')
  assert.equal(formatBytes(1536), '1.5 KB')
  assert.equal(formatBytes(2.5 * 1024 ** 3), '2.5 GB')
  assert.equal(formatBytes(1024 ** 4 * 3), '3.0 TB')
  assert.equal(formatBytes(-1), '0 B')
})

test('「已用 / 总量」共用单位，用量过小时退回完整值', () => {
  const gib = 1024 ** 3
  assert.equal(formatBytesPair(9.8 * gib, 31.3 * gib), '9.8 / 31.3 GB')
  assert.equal(formatBytesPair(0.5 * gib, 15.7 * gib), '0.5 / 15.7 GB')
  // 0.01 GB 在共用单位下会读成 0.0，必须退回两个完整值。
  assert.equal(formatBytesPair(10 * 1024 * 1024, 15.7 * gib), '10.0 MB / 15.7 GB')
  assert.equal(formatBytesPair(0, 0), '0 B')
})
