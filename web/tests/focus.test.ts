import { test } from 'node:test'
import assert from 'node:assert/strict'
import { focusStatusLabel } from '../src/lib/focus.ts'

test('fact/premise state labels keep missing and withdrawn distinct', () => {
  assert.equal(focusStatusLabel('missing'), '缺失')
  assert.equal(focusStatusLabel('withdrawn'), '已撤回')
  assert.notEqual(focusStatusLabel('missing'), focusStatusLabel('withdrawn'))
  assert.equal(focusStatusLabel('recorded'), '已记录')
  // Unknown states stay raw instead of being dressed up.
  assert.equal(focusStatusLabel('future_state'), 'future_state')
})
