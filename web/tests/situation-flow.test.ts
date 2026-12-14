// 运行态势页的纯决策层（src/situation/flow.ts）：
// - 账本变更行 → 粒子事件（事实/证据汇入、意图待派发流出、意图完成落核）。
//   未点名的变更类型（复核/目标/打法/指令…）不造粒子：画面动的是方案里点名的
//   三类，其余只在变更流列表里可见。
// - 游标续拉的去重合并（按 seq），并给画布一个有上限的事件窗口。
// - 意图 ID → --actor-* 标识色与左右槽位的稳定分配。
// 纯函数测试：无 React、无 DOM、无画布。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  actorIndex,
  assignSlots,
  busSide,
  mergeChanges,
  orderPending,
  replayEvents,
  toFlowEvents,
  type ChangeRow,
} from '../src/situation/flow.ts'

function row(over: Partial<ChangeRow> = {}): ChangeRow {
  return { seq: 1, kind: 'fact', id: 'f_1', at: '2026-12-09T10:00:00Z', operation: 'create', ...over }
}

// ---- 变更行 → 粒子事件 ----

test('事实与证据类变更汇入账本核，事实按映射带上来源意图', () => {
  const map = new Map([['f_1', 'in_alpha']])
  const events = toFlowEvents(
    [row({ kind: 'fact', id: 'f_1' }), row({ seq: 2, kind: 'evidence', id: 'e_9' })],
    map,
  )
  assert.equal(events.length, 2)
  assert.equal(events[0].type, 'inflow')
  assert.equal((events[0] as { intent?: string }).intent, 'in_alpha')
  assert.equal(events[1].type, 'inflow')
  // 证据行没有来源映射：不带意图，界面不得编造归属
  assert.equal((events[1] as { intent?: string }).intent, undefined)
})

test('来源未知的事实汇入核但不带归属', () => {
  const events = toFlowEvents([row({ kind: 'fact', id: 'f_lost' })], new Map())
  assert.equal(events.length, 1)
  assert.equal((events[0] as { intent?: string }).intent, undefined)
})

test('意图进入待派发从核流出，完成则落进核内', () => {
  const events = toFlowEvents([
    row({ seq: 1, kind: 'intent', id: 'in_a', value: { status: 'pending' } }),
    row({ seq: 2, kind: 'intent', id: 'in_b', value: { status: 'done' } }),
  ])
  assert.deepEqual(
    events.map((e) => [e.type, (e as { intent: string }).intent]),
    [
      ['outflow', 'in_a'],
      ['settle', 'in_b'],
    ],
  )
})

test('其它状态的意图变更不产生粒子', () => {
  const events = toFlowEvents([
    row({ kind: 'intent', id: 'in_r', value: { status: 'running' } }),
    row({ kind: 'intent', id: 'in_w', value: { status: 'waiting' } }),
    row({ kind: 'intent', id: 'in_p', value: { status: 'parked' } }),
    row({ kind: 'intent', id: 'in_v', value: undefined }),
    row({ kind: 'intent', id: 'in_n' }),
  ])
  assert.deepEqual(events, [])
})

test('方案未点名的变更类型不造粒子（复核/目标/打法/指令/文档）', () => {
  const events = toFlowEvents([
    row({ kind: 'review', id: 'rv_1' }),
    row({ kind: 'goal', id: 'g_1' }),
    row({ kind: 'playbook', id: 'pb_1' }),
    row({ kind: 'instruction', id: 'ins_1' }),
    row({ kind: 'document', id: 'doc_1' }),
    row({ kind: 'notebook', id: 'nb_1' }),
  ])
  assert.deepEqual(events, [])
})

test('空输入与未知 kind 都不产生事件', () => {
  assert.deepEqual(toFlowEvents([], new Map()), [])
  assert.deepEqual(toFlowEvents([row({ kind: 'mystery' })], new Map()), [])
})

// ---- 游标续拉合并 ----

test('续拉按 seq 去重合并并保持升序', () => {
  const known = [
    row({ seq: 1, id: 'a' }),
    row({ seq: 3, id: 'c' }),
  ]
  const incoming = [
    row({ seq: 3, id: 'c' }), // 与上次窗口重叠
    row({ seq: 2, id: 'b' }), // 乱序到达
    row({ seq: 4, id: 'd' }),
  ]
  const merged = mergeChanges(known, incoming)
  assert.deepEqual(merged.map((r) => r.seq), [1, 2, 3, 4])
})

test('同一页内的重复行按 seq 折成一条', () => {
  const merged = mergeChanges([], [row({ seq: 7, id: 'x' }), row({ seq: 7, id: 'x' })])
  assert.equal(merged.length, 1)
})

test('合并窗口有上限，只保留最近的 seq 段', () => {
  const page = Array.from({ length: 30 }, (_, i) => row({ seq: i + 1, id: `r${i}` }))
  const merged = mergeChanges([], page, 10)
  assert.equal(merged.length, 10)
  assert.equal(merged[0].seq, 21)
  assert.equal(merged[9].seq, 30)
})

test('空页续拉不改变已知窗口', () => {
  const known = [row({ seq: 1, id: 'a' })]
  assert.deepEqual(mergeChanges(known, []), known)
})

// ---- executor标识色与槽位 ----

test('标识色按意图 ID 稳定分配，且落在 0..7 档位内', () => {
  for (const id of ['in_a', 'in_b', 'in_long_' + 'x'.repeat(64), '中文ID']) {
    const index = actorIndex(id)
    assert.ok(Number.isInteger(index) && index >= 0 && index <= 7, `index ${index} in range`)
    assert.equal(actorIndex(id), index, `${id} is stable`)
  }
  // 不是一个全员撞车的退化散列：八个常见形态至少铺开四档
  const spread = new Set(['in_1', 'in_2', 'in_3', 'in_4', 'in_5', 'in_6', 'in_7', 'in_8'].map(actorIndex))
  assert.ok(spread.size >= 4, `spread ${spread.size} >= 4`)
})

test('槽位按创建时间排序、左右交替、上下成对', () => {
  const slots = assignSlots([
    { id: 'in_c', title: '第三个', created_at: '2026-12-09T03:00:00Z' },
    { id: 'in_a', title: '最早', created_at: '2026-12-09T01:00:00Z' },
    { id: 'in_b', title: '第二', created_at: '2026-12-09T02:00:00Z' },
    { id: 'in_d', title: '第四', created_at: '2026-12-09T04:00:00Z' },
  ])
  assert.deepEqual(
    slots.map((s) => [s.intent, s.side, s.lane]),
    [
      ['in_a', 'left', 0],
      ['in_b', 'right', 0],
      ['in_c', 'left', 1],
      ['in_d', 'right', 1],
    ],
  )
  for (const slot of slots) assert.equal(slot.actor, actorIndex(slot.intent))
})

test('缺创建时间时按 ID 排序兜底，不抛错', () => {
  const slots = assignSlots([
    { id: 'in_z', title: '无时间' },
    { id: 'in_a', title: '也无时间' },
  ])
  assert.deepEqual(slots.map((s) => s.intent), ['in_a', 'in_z'])
  assert.deepEqual(slots.map((s) => s.side), ['left', 'right'])
})

test('空运行集给出空槽位', () => {
  assert.deepEqual(assignSlots([]), [])
})

// ---- 总线收拢（画布两侧竖排，超过 8 条收成 +N） ----

test('busSide 保留前 8 条并把多出的收进 extra', () => {
  const items = Array.from({ length: 10 }, (_, i) => ({
    intent: `in_${i}`,
    title: `方向 ${i}`,
    actor: actorIndex(`in_${i}`),
  }))
  const side = busSide(items)
  assert.equal(side.slots.length, 8)
  assert.equal(side.extra, 2)
  assert.deepEqual(side.slots.map((s) => s.intent), items.slice(0, 8).map((s) => s.intent))
})

test('busSide 不足 8 条时 extra 为 0', () => {
  const side = busSide([{ intent: 'in_a', title: 'a', actor: 0 }])
  assert.equal(side.slots.length, 1)
  assert.equal(side.extra, 0)
})

test('busSide 空输入给空总线', () => {
  assert.deepEqual(busSide([]), { slots: [], extra: 0 })
})

// ---- 右侧总线的排序（就绪的排前） ----

test('orderPending 就绪的排前，组内保持原序', () => {
  const ordered = orderPending(
    [
      { id: 'in_blocked', ready: false },
      { id: 'in_ready2', ready: true },
      { id: 'in_ready1', ready: true },
      { id: 'in_blocked2', ready: false },
    ],
    [],
  )
  assert.deepEqual(ordered.map((s) => s.id), ['in_ready2', 'in_ready1', 'in_blocked', 'in_blocked2'])
})

test('orderPending 没有前沿时退回开放意图（原序）', () => {
  const ordered = orderPending(undefined, [
    { id: 'in_x', title: 'x' },
    { id: 'in_y', title: 'y' },
  ])
  assert.deepEqual(ordered.map((s) => s.id), ['in_x', 'in_y'])
})

test('orderPending 两者皆缺给空表', () => {
  assert.deepEqual(orderPending(undefined, undefined), [])
})

// ---- 首屏回放窗口 ----

test('replayEvents 取最近至多 40 条并保持时间顺序（升序）', () => {
  const many = Array.from({ length: 60 }, (_, i) => ({
    type: 'inflow' as const,
    seq: i + 1,
    id: `f_${i}`,
  }))
  const replay = replayEvents(many)
  assert.equal(replay.length, 40)
  assert.equal(replay[0].seq, 21)
  assert.equal(replay[39].seq, 60)
  for (let i = 1; i < replay.length; i += 1) {
    assert.ok(replay[i].seq > replay[i - 1].seq, '回放按时间顺序（seq 升序）')
  }
})

test('replayEvents 不足 40 条时全量返回，空输入给空表', () => {
  const few = [{ type: 'inflow' as const, seq: 1, id: 'f_1' }]
  assert.deepEqual(replayEvents(few), few)
  assert.deepEqual(replayEvents([]), [])
})
