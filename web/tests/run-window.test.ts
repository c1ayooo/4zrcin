// 运行窗口的前端面（lib/run-window.ts）：草稿回读、保存内容与页头徽标文案。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import {
  runWindowBadgeText,
  runWindowConfig,
  runWindowDirty,
  runWindowDraft,
  runWindowIsEmpty,
} from '../src/lib/run-window.ts'
import type { RunWindowConfig } from '../src/lib/types.ts'

const stored: RunWindowConfig = { version: 1, enabled: true, start_time: '08:00', pause_time: '22:00', time_zone: 'UTC' }
const empty = { enabled: false, start_time: '', pause_time: '', time_zone: '' }

// 徽标只认机器码：run_window 是窗口外，其余暂停不出徽标。
test('the header badge maps the machine code, never prose', () => {
  assert.equal(runWindowBadgeText('run_window'), '窗口外')
  assert.equal(runWindowBadgeText('manual_pause'), undefined)
  assert.equal(runWindowBadgeText('provider_fault'), undefined)
  assert.equal(runWindowBadgeText(''), undefined)
})

// 草稿从清单配置回读；没配置的项目得到全空草稿（等于没有窗口）。
test('the draft restores from the stored config', () => {
  assert.deepEqual(runWindowDraft(null), empty)
  assert.deepEqual(runWindowDraft(stored), { enabled: true, start_time: '08:00', pause_time: '22:00', time_zone: 'UTC' })
  assert.deepEqual(
    runWindowDraft({ version: 1, enabled: false, start_time: '22:00', pause_time: '06:00', time_zone: 'Asia/Shanghai' }),
    { enabled: false, start_time: '22:00', pause_time: '06:00', time_zone: 'Asia/Shanghai' },
  )
})

// 保存内容：全空发 null 清配置；其余发整对象，version 固定为当前格式版本、首尾
// 空白去掉。启用但没填时间的草稿原样提交：由服务端校验指出字段，前端不替它判。
test('the save sends the whole config or an explicit clear', () => {
  assert.equal(runWindowIsEmpty(empty), true)
  assert.equal(runWindowConfig(empty), null)

  const edited = { ...runWindowDraft(stored), pause_time: ' 23:30 ' }
  assert.deepEqual(runWindowConfig(edited), {
    version: 1, enabled: true, start_time: '08:00', pause_time: '23:30', time_zone: 'UTC',
  })

  const unfilled = { enabled: true, start_time: '', pause_time: '', time_zone: '' }
  assert.deepEqual(runWindowConfig(unfilled), {
    version: 1, enabled: true, start_time: '', pause_time: '', time_zone: '',
  })
})

// 改动判定：回到已存值不算改动，只有空白差异也不算（保存会去掉空白）。
test('dirty means a real change against the stored config', () => {
  const same = runWindowDraft(stored)
  assert.equal(runWindowDirty(stored, same), false)
  assert.equal(runWindowDirty(stored, { ...same, pause_time: ' 22:00 ' }), false)
  assert.equal(runWindowDirty(stored, { ...same, pause_time: '23:30' }), true)
  assert.equal(runWindowDirty(stored, { ...same, enabled: false }), true)
  assert.equal(runWindowDirty(null, empty), false)
  assert.equal(runWindowDirty(null, { ...empty, enabled: true }), true)
})

// 页头徽标的接线：只在暂停时按机器码出，悬停是暂停原因（与 page-header.test.ts
// 同样的源码核对——页头在测试渲染器里没有可交互的宿主）。
test('the page header carries the badge only while paused, from the machine code', async () => {
  const source = await readFile(new URL('../src/views/GraphView.tsx', import.meta.url), 'utf8')
  assert.ok(source.includes('const runWindowLabel = paused ? runWindowBadgeText(pauseKind) : undefined'))
  assert.ok(source.includes('title={pauseReason} className="shrink-0">\n          {runWindowLabel}'))
})
