import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  frontierFactList,
  frontierMarkers,
  frontierPremiseChangedText,
} from '../src/lib/format.ts'
import type { FrontierItem } from '../src/lib/types.ts'

function frontier(over: Partial<FrontierItem> = {}): FrontierItem {
  return {
    id: 'in_example',
    title: '示例意图',
    ready: true,
    ...over,
  }
}

test('a frontier row from an older board yields no invented markers', () => {
  // The new fields are optional on the wire: absent means "server did not say",
  // not "zero premises" or "no descendants".
  assert.deepEqual(frontierMarkers(frontier()), [])
  assert.deepEqual(frontierMarkers(undefined), [])
  assert.equal(frontierPremiseChangedText(frontier()), '')
})

test('a direction created without hard premises is marked, and context does not clear it', () => {
  const markers = frontierMarkers(frontier({ prerequisites: 0, no_premise: true }))
  assert.deepEqual(markers.map((m) => m.key), ['no_premise'])
  assert.equal(markers[0].label, '无前提')
  // The explanation must not present a reference/pin as a mounted fact.
  assert.match(markers[0].detail, /引用\/固定/)
  assert.match(markers[0].detail, /阅读参考/)
  // prerequisites: 0 alone (without no_premise) never invents a "无前提" badge.
  assert.deepEqual(frontierMarkers(frontier({ prerequisites: 0 })), [])
})

test('changed premise ids are counted, listed in the tooltip, and capped readably', () => {
  const markers = frontierMarkers(frontier({ premise_changed: ['f_a', 'f_b'] }))
  assert.equal(markers.length, 1)
  assert.equal(markers[0].key, 'premise_changed')
  assert.equal(markers[0].label, '前提已变 2')
  assert.match(markers[0].detail, /f_a/)
  assert.match(markers[0].detail, /f_b/)
  assert.match(markers[0].detail, /断言/)
  assert.equal(frontierPremiseChangedText(frontier({ premise_changed: ['f_a', 'f_b'] })), '前提已变：f_a、f_b')

  const five = ['f_1', 'f_2', 'f_3', 'f_4', 'f_5']
  const longTooltip = frontierMarkers(frontier({ premise_changed: five }))[0]
  assert.match(longTooltip.detail, /f_1/)
  assert.match(longTooltip.detail, /等 5 条/)
  assert.doesNotMatch(longTooltip.detail, /f_5/)
  // The inline line caps at three ids and still reports the total.
  assert.equal(frontierPremiseChangedText(frontier({ premise_changed: five })), '前提已变：f_1、f_2、f_3 等 5 条')
})

test('the prerequisite count is shown only when the direction actually has premises', () => {
  const marked = frontierMarkers(frontier({ prerequisites: 3 }))
  assert.deepEqual(marked.map((m) => m.key), ['prerequisites'])
  assert.equal(marked[0].label, '挂载事实 3')
  assert.match(marked[0].detail, /from_fact_ids/)
  assert.deepEqual(frontierMarkers(frontier({ prerequisites: 0 })), [])
})

// "Independent" is the parallel-dispatch hint: ready, no broken premise, and
// no premise still being produced by a live direction. It is what tells the
// operator which rows can start beside the work already running.
test('a direction that can start beside live work is marked, and the mark explains the rule', () => {
  const marked = frontierMarkers(frontier({ independent: true }))
  assert.deepEqual(marked.map((m) => m.key), ['independent'])
  assert.equal(marked[0].label, '可并行')
  assert.match(marked[0].detail, /仍在运行/)
  assert.match(marked[0].detail, /并发/)
  // Absent (an older board) or false never invents the badge.
  assert.deepEqual(frontierMarkers(frontier()), [])
  assert.deepEqual(frontierMarkers(frontier({ independent: false })), [])
})


test('a mixed row keeps a stable, urgency-first badge order', () => {
  const markers = frontierMarkers(
    frontier({ prerequisites: 2, premise_changed: ['f_a'] }),
  )
  assert.deepEqual(
    markers.map((m) => m.key),
    ['premise_changed', 'prerequisites'],
  )
  assert.deepEqual(
    markers.map((m) => m.label),
    ['前提已变 1', '挂载事实 2'],
  )
  // Tones separate urgent revision from neutral counts.
  assert.equal(markers[0].tone, 'warning')
  assert.equal(markers[1].tone, 'muted')
})

test('fact lists stay compact and never print an empty separator', () => {
  assert.equal(frontierFactList(undefined), '')
  assert.equal(frontierFactList([]), '')
  assert.equal(frontierFactList(['f_a']), 'f_a')
  assert.equal(frontierFactList(['f_a', 'f_b']), 'f_a、f_b')
  assert.equal(frontierFactList(['f_a', 'f_b', 'f_c', 'f_d'], 2), 'f_a、f_b 等 4 条')
})

// Heat orders the frontier; the badge must show the number and the server's
// why-breakdown without pretending it is an admission rule.
test('a hot row shows its score and the breakdown, and says it is not a gate', () => {
  const marked = frontierMarkers(
    frontier({ heat: { score: 0.71, why: ['挂载 2 条事实，均值 0.71', '被 1 条新事实唤醒'] } }),
  )
  assert.deepEqual(marked.map((m) => m.key), ['heat'])
  assert.equal(marked[0].label, '热度 0.71')
  assert.match(marked[0].detail, /挂载 2 条事实/)
  assert.match(marked[0].detail, /被 1 条新事实唤醒/)
  assert.match(marked[0].detail, /不是派发准入/)
  // Zero is a real score, not an absent field: it still renders.
  assert.equal(frontierMarkers(frontier({ heat: { score: 0 } }))[0].label, '热度 0.00')
  // An older board reports no heat and gets no invented badge.
  assert.deepEqual(frontierMarkers(frontier()), [])
})

test('woken and shared-premise rows are marked as judgement inputs', () => {
  const woken = frontierMarkers(frontier({ woken_by: ['f_new'] }))
  assert.deepEqual(woken.map((m) => m.key), ['woken'])
  assert.equal(woken[0].label, '被新事实唤醒 1')
  assert.match(woken[0].detail, /f_new/)
  assert.match(woken[0].detail, /不阻塞派发/)

  const shared = frontierMarkers(frontier({ shared_premise: ['in_b'] }))
  assert.deepEqual(shared.map((m) => m.key), ['shared_premise'])
  assert.equal(shared[0].label, '共享前提 1')
  assert.match(shared[0].detail, /in_b/)
  assert.match(shared[0].detail, /重复方向/)
})
