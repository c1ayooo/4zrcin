// 运行结局与等待语义的显示规则：等待句必须说清等的是谁、还差谁。
// （ Runs.tsx 的结局文案断言随该视图退役删除；等待句是共享 lib，仍在。）
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { intentWaitText } from '../src/lib/format.ts'

test('operator and external-action waits do not read as child waits', () => {
  assert.equal(intentWaitText({ operator: { request: '登录一次' } }), '等待人工：登录一次')
  assert.equal(
    intentWaitText({ operator: { request: '登录一次', resolution: 'unavailable' } }),
    '等待人工：登录一次（无法完成）',
  )
  assert.equal(intentWaitText({ actions: ['a', 'b'], mode: 'any' }), '等待 2 个外部动作（任一结果）')
  assert.equal(intentWaitText(undefined), '')
})
