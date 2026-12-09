import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  modelFaultBadgeText,
  runWindowBadgeText,
  runWindowDraft,
  runWindowIsEmpty,
  runWindowPatch,
} from '../src/lib/run-window.ts'
import type { ProjectInfo } from '../src/lib/types.ts'

const project = (runWindow?: {
  version: number
  enabled: boolean
  start_time: string
  pause_time: string
  time_zone: string
}): ProjectInfo => ({
  id: 'p1',
  name: 'Acme',
  created: '2026-12-09T00:00:00Z',
  intents: 0,
  facts: 0,
  evidence: 0,
  running: 0,
  max_runs_effective: 0,
  run_window: runWindow,
})

// 徽标只认机器码：provider_fault 按类细分，run_window 是窗口外，其余不出徽标。
test('header badges map machine codes, never prose', () => {
  assert.equal(modelFaultBadgeText('provider_fault', 'quota'), '模型额度耗尽')
  assert.equal(modelFaultBadgeText('provider_fault', 'timeout'), '模型请求超时')
  assert.equal(modelFaultBadgeText('provider_fault', 'auth'), '模型认证被拒')
  assert.equal(modelFaultBadgeText('provider_fault', undefined), '模型异常')
  assert.equal(modelFaultBadgeText('manual_pause', 'quota'), undefined)
  assert.equal(modelFaultBadgeText('running'), undefined)
  assert.equal(runWindowBadgeText('run_window'), '窗口外')
  assert.equal(runWindowBadgeText('manual_pause'), undefined)
  assert.equal(runWindowBadgeText('provider_fault'), undefined)
})

// 保存补丁：只发变化；全空发 null 清配置；其余发完整对象（version 由补丁固定写 1）。
test('run window patch sends the whole config or an explicit clear', () => {
  const stored = runWindowDraft(project({
    version: 1, enabled: true, start_time: '08:00', pause_time: '22:00', time_zone: 'UTC',
  }))
  const untouched = runWindowPatch(stored, stored)
  assert.deepEqual(untouched, {})

  const edited = { ...stored, pause_time: '23:30' }
  assert.deepEqual(runWindowPatch(stored, edited), {
    run_window: { version: 1, enabled: true, start_time: '08:00', pause_time: '23:30', time_zone: 'UTC' },
  })

  const cleared = { enabled: false, start_time: '', pause_time: '', time_zone: '' }
  assert.deepEqual(runWindowPatch(stored, cleared), { run_window: null })
  assert.equal(runWindowIsEmpty(cleared), true)
})

// 还原：面板草稿从清单配置回读；未配置项目得到全空草稿（等于没有窗口）。
test('run window draft restores from the stored config', () => {
  assert.deepEqual(runWindowDraft(project()), { enabled: false, start_time: '', pause_time: '', time_zone: '' })
  assert.deepEqual(
    runWindowDraft(project({ version: 1, enabled: true, start_time: '22:00', pause_time: '06:00', time_zone: 'Asia/Shanghai' })),
    { enabled: true, start_time: '22:00', pause_time: '06:00', time_zone: 'Asia/Shanghai' },
  )
})
