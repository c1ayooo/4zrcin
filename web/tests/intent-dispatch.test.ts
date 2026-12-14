import { test } from 'node:test'
import assert from 'node:assert/strict'
import { dispatchIntentBatch } from '../src/lib/intent-dispatch.ts'

// Batch dispatch is the operator's multi-select, not a second admission path:
// every id is still sent through the single-intent route. A refusal in the
// middle must leave the later rows attempted and be named per id — otherwise a
// full concurrency ceiling would look like "nothing was dispatched".
test('a batch reports each started direction and each refusal by id', async () => {
  const tried: string[] = []
  const result = await dispatchIntentBatch(['in_a', 'in_b', 'in_c'], async (id) => {
    tried.push(id)
    if (id === 'in_b') throw new Error('并发已到上限 1')
    return { run_id: `r_${id}` }
  })
  assert.deepEqual(tried, ['in_a', 'in_b', 'in_c'])
  assert.equal(result.started, 2)
  assert.deepEqual(result.refused, ['in_b：并发已到上限 1'])
})

test('a fully accepted batch names no refusals', async () => {
  const result = await dispatchIntentBatch(['in_a', 'in_b'], async () => ({}))
  assert.deepEqual(result, { started: 2, refused: [] })
})

test('a non-Error rejection is still reported instead of swallowed', async () => {
  const result = await dispatchIntentBatch(['in_a'], async () => {
    throw '暂停'
  })
  assert.equal(result.started, 0)
  assert.deepEqual(result.refused, ['in_a：暂停'])
})
