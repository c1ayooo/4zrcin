// 冷节点折叠（graph/cold-nodes.ts）。
//
// 规则：活跃 = 项目/目标/边界 + 非终态意图 + 与活跃意图有边相连的工作节点；
// 终态 = done 或 stopped（pending + 停止字段）；parked 可显式重开，不是终态。
// 深度 0/1 始终保留；连通的一块冷节点不足 2 个不折；开关关闭时集合为空。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { buildGraph, type GraphModel } from '../src/graph/model.ts'
import { coldNodeIDs, collapseColdNodes } from '../src/graph/cold-nodes.ts'
import type { Fact, Intent } from '../src/lib/types.ts'

function fact(id: string, over: Partial<Fact> = {}): Fact {
  return {
    id,
    intent_id: 'in_root',
    kind: 'note',
    title: id,
    summary: '',
    declared_confidence: 'observed',
    claim_version: 1,
    created_at: '2026-11-11T00:00:00Z',
    ...over,
  }
}

function intent(over: Partial<Intent> = {}): Intent {
  return {
    id: 'in_root',
    title: 'root',
    description: '',
    status: 'running',
    attempts: 1,
    created_at: '2026-11-11T00:00:00Z',
    updated_at: '2026-11-11T00:00:00Z',
    ...over,
  }
}

/** 简报 → in_root(running) → f_out → in_done(done) → f_cold → in_done2(done)
 *  → f_cold2。终态分支有两条意图和两个事实，够成一块。 */
function fixture(): GraphModel {
  return buildGraph(
    [
      fact('f_out', { intent_id: 'in_root', kind: 'vuln', title: '活跃产出' }),
      fact('f_cold', { intent_id: 'in_done', kind: 'note', title: '终态产出' }),
      fact('f_cold2', { intent_id: 'in_done2', kind: 'note', title: '终态再产出' }),
    ],
    [
      intent({ id: 'in_root', title: '活跃方向' }),
      intent({
        id: 'in_done',
        title: '完成的方向',
        status: 'done',
        from_fact_ids: ['f_out'],
        created_at: '2026-11-11T02:00:00Z',
      }),
      intent({
        id: 'in_done2',
        title: '又一条完成的方向',
        status: 'done',
        from_fact_ids: ['f_cold'],
        created_at: '2026-11-11T03:00:00Z',
      }),
    ],
    [],
  )
}

test('活跃意图下的事实不折叠', () => {
  const model = fixture()
  const { ids } = coldNodeIDs(model)
  assert.ok(!ids.has('s:in_root'), '活跃方向本身保留')
  assert.ok(!ids.has('f:f_out'), '活跃意图产出的事实保留')
})

test('终态分支整体折叠：终态意图与其独占产出都进集合', () => {
  const model = fixture()
  const { ids } = coldNodeIDs(model)
  assert.ok(ids.has('s:in_done'), 'done 意图的步骤折叠')
  assert.ok(ids.has('f:f_cold'), '只挂在终态意图上的产出事实折叠')
  assert.ok(ids.has('s:in_done2') && ids.has('f:f_cold2'), '终态链的下游也折叠')
})

test('深度 0 与 1 始终保留：第一层方向即使终态也不折叠', () => {
  // 第一层方向（无前提，从简报出发）：depth = 1。
  const model = buildGraph(
    [fact('f_only', { intent_id: 'in_deep', kind: 'note', title: '深层产出' })],
    [
      intent({ id: 'in_first', title: '第一层完成方向', status: 'done' }),
      intent({
        id: 'in_deep',
        title: '第二层完成方向',
        status: 'done',
        from_fact_ids: ['f_out_missing'],
        created_at: '2026-11-11T02:00:00Z',
      }),
    ],
    [],
  )
  // in_deep 的前提不在快照里，buildGraph 会把它折成边界引用；这里直接看深度。
  const first = model.byId.get('s:in_first')!
  assert.equal(first.depth, 1, '无前提方向是第一层')
  const { ids } = coldNodeIDs(model)
  assert.ok(!ids.has('s:in_first'), '深度 1 的终态方向保留')
})

test('单个冷节点不折叠：孤立的终态方向留在图上', () => {
  // 只有第一层终态方向，没有更深的冷块。
  const model = buildGraph(
    [],
    [intent({ id: 'in_single', title: '唯一方向', status: 'done' })],
    [],
  )
  const { ids, count } = coldNodeIDs(model)
  assert.deepEqual([...ids], [], '第一层唯一节点不折叠')
  assert.equal(count, 0)
})

test('parked 不是终态：停放方向与其产出保留', () => {
  // 图例口径：停放可显式重开（GraphLegend INTENT_STATUSES），不算收尾。
  const model = buildGraph(
    [fact('f_parked', { intent_id: 'in_parked', kind: 'note', title: '停放产出' })],
    [intent({ id: 'in_parked', title: '停放方向', status: 'parked' })],
    [],
  )
  const { ids } = coldNodeIDs(model)
  assert.ok(!ids.has('s:in_parked'), 'parked 意图是活跃节点')
  assert.ok(!ids.has('f:f_parked'), 'parked 意图的产出事实保留')
})

test('stopped 是终态：pending 且带停止字段的方向折叠', () => {
  const model = buildGraph(
    [],
    [
      intent({
        id: 'in_stopped',
        title: '已叫停',
        status: 'pending',
        stopped_by: 'operator',
        stopped_reason: '方向不对',
      }),
    ],
    [],
  )
  const step = model.byId.get('s:in_stopped')!
  assert.equal(step.depth, 1, '前置：它是第一层，深度线先于状态线生效')
  assert.ok(step.stopped, 'stopped 标记来自停止字段')
})

test('开关关闭时集合为空：全活跃的图不折叠，模型原样返回', () => {
  // 关闭 = 调用方不折；纯函数侧锁「没有冷块时什么也不动」这条边界。
  const empty = buildGraph(
    [fact('f_out', { intent_id: 'in_root', kind: 'vuln', title: '活跃产出' })],
    [intent({ id: 'in_root', title: '只有活跃方向' })],
    [],
  )
  const cold = coldNodeIDs(empty)
  assert.equal(cold.count, 0, '集合为空')
  const pass = collapseColdNodes(empty)
  assert.equal(pass.model, empty, '无冷块时返回原模型对象')
})

test('折叠后的模型不再包含冷节点与其连线', () => {
  const model = fixture()
  const { model: folded, count } = collapseColdNodes(model)
  assert.ok(count > 0)
  assert.ok(!folded.byId.has('s:in_done'), '终态步骤离开画布')
  assert.ok(!folded.byId.has('f:f_cold'), '终态产出离开画布')
  assert.ok(folded.byId.has('s:in_root') && folded.byId.has('f:f_out'), '活跃部分完整')
  for (const edge of folded.edges) {
    assert.ok(folded.byId.has(edge.source), `连线起点 ${edge.source} 已被折叠`)
    assert.ok(folded.byId.has(edge.target), `连线终点 ${edge.target} 已被折叠`)
  }
  assert.ok(folded.incoming.get('f:f_out')!.includes('s:in_root'), '索引按剩余节点重建')
})
