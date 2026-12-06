// The console session model (docs/04 M2): intents + runs → the left column's
// groups and the commander's assistant rounds. Pure functions only, so these
// tests pin the grouping rules the conversation surface renders without a DOM.
import test from 'node:test'
import assert from 'node:assert/strict'
import {
  buildIntentGroups,
  consoleRounds,
  groupGroups,
  groupOfIntent,
  hhmm,
  runForSession,
  runDuration,
} from '../src/console/model.ts'
import type { Intent, Run } from '../src/lib/types.ts'

const intent = (id: string, status: Intent['status'], over: Partial<Intent> = {}): Intent =>
  ({ id, title: `T_${id}`, status, created_at: '2026-11-10T01:00:00Z', ...over }) as Intent

const run = (id: string, over: Partial<Run> = {}): Run =>
  ({ id, status: 'done', started_at: '2026-11-10T02:00:00Z', ...over }) as Run

test('a stopped pending direction groups as stopped, everything else maps by status', () => {
  assert.equal(groupOfIntent(intent('a', 'running')), 'running')
  assert.equal(groupOfIntent(intent('a', 'waiting')), 'waiting')
  assert.equal(groupOfIntent(intent('a', 'draft')), 'draft')
  assert.equal(groupOfIntent(intent('a', 'pending')), 'pending')
  assert.equal(
    groupOfIntent(intent('a', 'pending', { stopped_by: 'operator', stopped_reason: '越界' })),
    'stopped',
  )
  assert.equal(groupOfIntent(intent('a', 'done')), 'done')
  assert.equal(groupOfIntent(intent('a', 'parked')), 'parked')
})

test('buildIntentGroups attaches each exec run to its intent, newest attempt first, and drops console rounds', () => {
  const runs = [
    run('r_console', { purpose: 'console', started_at: '2026-11-10T05:00:00Z' }),
    run('r_early', { intent_id: 'in_1', started_at: '2026-11-10T02:00:00Z' }),
    run('r_late', { intent_id: 'in_1', started_at: '2026-11-10T04:00:00Z' }),
    run('r_other', { intent_id: 'in_2', started_at: '2026-11-10T03:00:00Z' }),
  ]
  const groups = buildIntentGroups([intent('in_1', 'running'), intent('in_2', 'pending')], runs)
  assert.deepEqual(
    groups.map((g) => [g.intent.id, g.runs.map((r) => r.id)]),
    [['in_1', ['r_late', 'r_early']], ['in_2', ['r_other']]],
  )
})

test('groupGroups returns every group key, empty ones included', () => {
  const grouped = groupGroups([ { intent: intent('in_1', 'draft'), runs: [] } ])
  assert.equal(grouped.draft.length, 1)
  assert.deepEqual(grouped.running, [])
})

test('consoleRounds keeps only purpose=console runs, newest first', () => {
  const rounds = consoleRounds([
    run('r_old', { purpose: 'console', started_at: '2026-11-10T02:00:00Z' }),
    run('r_exec', { intent_id: 'in_1', started_at: '2026-11-10T03:00:00Z' }),
    run('r_new', { purpose: 'console', started_at: '2026-11-10T04:00:00Z' }),
  ])
  assert.deepEqual(rounds.map((r) => r.id), ['r_new', 'r_old'])
})

test('runForSession matches the run row the ledger recorded the session on', () => {
  const runs = [run('r_1', { session_id: 's_a' }), run('r_2', { session_id: 's_b' })]
  assert.equal(runForSession(runs, 's_b')?.id, 'r_2')
  assert.equal(runForSession(runs, 's_missing'), undefined)
})

test('runDuration stays human-scale and hhmm renders local clock minutes', () => {
  assert.equal(runDuration(run('r_0', { started_at: undefined })), '—')
  assert.equal(runDuration(run('r_s', { started_at: '2026-11-10T02:00:00Z', ended_at: '2026-11-10T02:00:30Z' })), '30s')
  assert.equal(runDuration(run('r_m', { started_at: '2026-11-10T02:00:00Z', ended_at: '2026-11-10T02:05:00Z' })), '5m')
  assert.equal(hhmm('2026-11-10T02:07:00Z').length, 5)
  assert.equal(hhmm('not-a-time'), '')
  assert.equal(hhmm(undefined), '')
})
