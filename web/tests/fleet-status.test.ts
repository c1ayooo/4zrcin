// 实例态势页项目卡的状态位回答「这个项目里还有没有东西在跑」，不是只回答
// commander 的阶段。
//
// 失败原因：commander 在两轮之间正常空闲（phase=idle），执行侧的 run 仍在跑；
// 只读 phaseOf(decider) 会把卡片标成「空闲」，操作员据此以为项目没在动。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { fleetProjectState } from '../src/lib/fleet-status.ts'
import type { FleetProject, FleetTask } from '../src/lib/types.ts'

function task(id: string): FleetTask {
  return { id, title: id, status: 'running', attempts: 1, created_at: '2026-12-12T00:00:00Z' }
}

function project(
  over: Partial<FleetProject> = {},
  phase = 'idle',
  opts: { paused?: boolean; enabled?: boolean } = {},
): FleetProject {
  return {
    id: 'p1',
    name: 'p1',
    decider: {
      enabled: opts.enabled ?? true,
      rounds: 3,
      tokens_total: 0,
      stalled: 0,
      paused: opts.paused ?? false,
      activity: { phase },
    },
    intents: { total: 0, pending: 0, running: 0, done: 0, parked: 0 },
    facts: { total: 0, with_evidence: 0 },
    evidence: 0,
    goals: { total: 0, met: 0 },
    runs: { total: 0, running: 0, done: 0, failed: 0, canceled: 0 },
    running: [],
    open: [],
    recent_runs: [],
    tokens: 0,
    ...over,
  }
}

test('an idle commander does not hide live executor runs', () => {
  const state = fleetProjectState(project({ runs: { total: 9, running: 2, done: 7, failed: 0, canceled: 0 } }))
  assert.equal(state.status, 'running')
  assert.equal(state.label, '在跑 2')
  assert.equal(state.runs, 2)
})

test('a running intent is enough even when the run count lags', () => {
  const state = fleetProjectState(project({ running: [task('in_1')] }))
  assert.equal(state.status, 'running')
  assert.equal(state.label, '在跑 1')
})

test('nothing running anywhere stays idle', () => {
  const state = fleetProjectState(project())
  assert.equal(state.status, 'idle')
  assert.equal(state.label, '空闲')
})

// 失败原因：概览页头的 board 不是 FleetProject，曾单独用 decider phase 判状态，
// 于是命令官空闲、执行 run 在跑时写「空闲」。同一判定现在也接 board 形状。
test('the same rule accepts the overview board shape', () => {
  const state = fleetProjectState({
    decider: project().decider,
    runs: { running: 3 },
    running: [],
  })
  assert.equal(state.status, 'running')
  assert.equal(state.label, '在跑 3')
})

test('the commander phase stays the label while it is active', () => {
  const state = fleetProjectState(
    project({ runs: { total: 4, running: 1, done: 3, failed: 0, canceled: 0 } }, 'model'),
  )
  assert.equal(state.status, 'running')
  assert.equal(state.label, '思考中')
})

test('an operator pause outranks the running count', () => {
  const state = fleetProjectState(
    project({ runs: { total: 4, running: 3, done: 1, failed: 0, canceled: 0 } }, 'idle', { paused: true }),
  )
  assert.equal(state.status, 'warning')
  assert.equal(state.label, '已暂停')
})

test('a disabled commander with live work shows the work, and 未就绪 only when idle', () => {
  const busy = fleetProjectState(
    project({ runs: { total: 2, running: 1, done: 1, failed: 0, canceled: 0 } }, 'idle', { enabled: false }),
  )
  assert.equal(busy.status, 'running')
  assert.equal(busy.label, '在跑 1')

  const idle = fleetProjectState(project({}, 'idle', { enabled: false }))
  assert.equal(idle.status, 'error')
  assert.equal(idle.label, '未就绪')
})

test('a snapshot without a decider still reads as connecting', () => {
  const state = fleetProjectState(project({ decider: undefined as unknown as FleetProject['decider'] }))
  assert.equal(state.status, 'pending')
  assert.equal(state.label, '连线中')
})
