// 真实账本 → FORGE 的映射契约：左栏是运行/待派意图，右栏是最近事实（结果），
// 底部是 Token、事实构成、事件流与遥测。没有上报的 Token 行保持 null，不补零；
// 没有事实时零件槽保持待产，不造已完成状态。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { buildForgePayload } from '../src/situation/forge-data.ts'
import type { BoardResponse } from '../src/lib/types.ts'

const board = {
  generated_at: '2026-12-09T10:00:00Z',
  case: 'case-1',
  intents: { total: 3, pending: 1, running: 1, done: 1, parked: 0 },
  facts: { total: 9, with_evidence: 4, by_kind: { host: 5, vuln: 2 }, by_origin: {} },
  evidence: 4,
  runs: { total: 2, running: 1, done: 1, failed: 0, canceled: 0 },
  goals: { total: 1, met: 0, open: [{ id: 'g1', statement: '验证边界' }] },
  open_intents: [
    { id: 'in_open_1', title: '复核访问控制结论', created_at: '2026-12-09T09:10:00Z' },
    { id: 'in_blocked', title: '等待外部结果', created_at: '2026-12-09T09:11:00Z' },
  ],
  running_intents: [
    {
      id: 'in_run_1',
      title: '测绘边界主机',
      created_at: '2026-12-09T09:00:00Z',
      pulse: {
        run: 'r1', started_at: '2026-12-09T09:00:00Z', idle_seconds: 2, events: 8,
        context_tokens: 50000, context_window: 100000, last_tool: 'http', last_text: '扫描 443',
      },
    },
  ],
  recent_facts: [
    { id: 'f1', intent_id: 'in_run_1', title: '10.0.0.5 开放 443', kind: 'host', created_at: '2026-12-09T09:30:00Z', evidence: 2 },
  ],
  done_intents: ['in_done_1'],
  frontier: [
    { id: 'in_run_1', title: '测绘边界主机', ready: true },
    { id: 'in_open_1', title: '复核访问控制结论', ready: true },
    { id: 'in_blocked', title: '等待外部结果', ready: false },
  ],
  guard: { interval_seconds: 10, in_progress: false, guard_canceled: 0, auto_redispatched: 0, activity: [{ intent_id: 'in_run_1', open_tools: 3, facts: 1 }] },
  decider: { enabled: true, rounds: 1, tokens_total: 0, stalled: 0 },
} as unknown as BoardResponse

test('真实 board 映射为意图栏、结果零件、Token 与遥测', () => {
  const payload = buildForgePayload({
    board,
    projectID: 'proj-1',
    projectName: '边界验证',
    usage: { all: { total: 12345, input: 9000, output: 3345 } },
    changes: [
      { seq: 1, kind: 'fact', id: 'f1', at: '2026-12-09T09:30:00Z' },
      { seq: 2, kind: 'intent', id: 'in_run_1', at: '2026-12-09T09:31:00Z', operation: 'update' },
    ],
  })
  assert.ok(payload)
  assert.equal(payload.job.id, 'PROJ-1')
  assert.equal(payload.job.title, '边界验证')
  assert.equal(payload.phase, 'build')
  assert.deepEqual(payload.intents, { running: 1, pending: 1, done: 1, total: 3 })

  assert.equal(payload.agents.length, 8)
  assert.equal(payload.agents[0].status, 'TX')
  assert.equal(payload.agents[0].task, '扫描 443')
  assert.equal(payload.agents[0].queue, 3)
  assert.equal(payload.agents[1].status, 'IDLE')

  assert.equal(payload.parts.length, 7)
  assert.equal(payload.parts[0].status, 'DONE')
  assert.equal(payload.parts[0].name, 'HOST')
  assert.equal(payload.parts[0].task, '10.0.0.5 开放 443')
  assert.equal(payload.parts[0].agent, 'in_run_1')
  assert.equal(payload.parts[1].status, 'QUEUED')
  assert.equal(payload.findings[0].t.length, 8)

  assert.equal(payload.telemetry.abs, 12345)
  assert.equal(payload.telemetry.tokens, 12345)
  assert.equal(payload.telemetry.forged, 9)
  assert.equal(payload.telemetry.deliv, 1)
  assert.equal(payload.telemetry.vulns, 2)
  assert.equal(payload.telemetry.facts, 9)
  assert.equal(payload.telemetry.done, 1)

  assert.equal(payload.tokens[0].label, 'commander')
  assert.equal(payload.tokens[0].value, null)
  assert.equal(payload.tokens.find((row) => row.label === '合计')?.value, 12345)
  assert.deepEqual(payload.kinds.map((row) => [row.label, row.value]), [['HOST', 5], ['VULN', 2]])

  assert.equal(payload.events[0].text, 'in_run_1')
  assert.equal(payload.deliveries[0].id, 'f1')
})

test('空 board 不造运行状态或结果', () => {
  const empty = {
    ...board,
    intents: { total: 0, pending: 0, running: 0, done: 0, parked: 0 },
    facts: { total: 0, with_evidence: 0, by_kind: {}, by_origin: {} },
    evidence: 0,
    open_intents: [],
    running_intents: [],
    recent_facts: [],
    done_intents: [],
    frontier: [],
    guard: undefined,
  } as unknown as BoardResponse
  const payload = buildForgePayload({ board: empty })
  assert.ok(payload)
  assert.equal(payload.phase, 'ingest')
  assert.ok(payload.agents.every((agent) => agent.status === 'IDLE'))
  assert.ok(payload.parts.every((part) => part.status === 'QUEUED'))
  assert.equal(payload.events.length, 0)
  assert.equal(payload.deliveries.length, 0)
  assert.equal(payload.findings.length, 0)
  assert.equal(payload.kinds.length, 0)
  assert.equal(payload.telemetry.vulns, 0)
  assert.ok(payload.tokens.every((row) => row.value === null))
})

test('token rows come from real executor runs, not just the commander bucket', () => {
  // The aggregate bucket has no per-executor split. Runs do. Repeated runs for
  // one direction must sum; commander-purpose runs must not leak into the list.
  const runs = [
    { id: 'r1', intent_id: 'in_run_1', node: 'in_run_1', purpose: '', usage: { known: true, total_tokens: 1200 } },
    { id: 'r2', intent_id: 'in_run_1', node: 'in_run_1', tokens: 300 },
    { id: 'r3', intent_id: 'in_open_1', node: 'in_open_1', usage: { known: true, total_tokens: 800 } },
    { id: 'r4', intent_id: 'g1', node: 'g1', purpose: 'commander', usage: { known: true, total_tokens: 9999 } },
  ] as any
  const payload = buildForgePayload({
    board,
    usage: { commander: { total: 77 }, executor: { total: 2000 } },
    runs,
  })
  assert.ok(payload)
  assert.equal(payload.tokens.find((row) => row.label === 'commander')?.value, 77)
  assert.equal(payload.tokens.some((row) => row.label === 'executor'), false, 'a real split replaces the aggregate row')
  assert.equal(payload.tokens.some((row) => row.label === '输入'), false, 'the fixed row budget drops aggregate repeats')
  assert.deepEqual(
    payload.tokens
      .filter((row) => row.id?.startsWith('executor:'))
      .map((row) => [row.label, row.value]),
    [
      ['测绘边界主机', 1500],
      ['复核访问控制结论', 800],
    ],
  )
})

test('the executor aggregate still falls back to the older usage field', () => {
  // An older backend returns `executor` without `executor_total`; the panel must
  // show that real number instead of a dash, while unknown stays null.
  const payload = buildForgePayload({ board, usage: { executor: { total: 321 } } })
  assert.equal(payload?.tokens.find((row) => row.label === 'executor')?.value, 321)
})
