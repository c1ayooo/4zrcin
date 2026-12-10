// A paused project's timeline bars must not grow with the wall clock.
//
// The fleet timeline used to draw every run without `ended_at` up to "now".
// Legacy and crashed rows often have no end timestamp, so their bars slid
// rightward on every refresh even after the operator paused the project — the
// lane read as live work when nothing was running. Only a live run in an
// unpaused project may reach now; everything else stops at its last event.
import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let runBarEnd: (run: any, paused: boolean, now: number) => number

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  ;({ runBarEnd } = await server.ssrLoadModule('/src/components/FleetTimeline.tsx'))
})

after(async () => {
  await server?.close()
})

const START = Date.parse('2026-12-10T19:04:00+08:00')
const LAST = Date.parse('2026-12-10T19:06:30+08:00')
const NOW = Date.parse('2026-12-10T19:54:00+08:00')

test('a settled run keeps its recorded end even when the project is paused', () => {
  const ended = START + 45_000
  assert.equal(runBarEnd({ started_at: new Date(START).toISOString(), ended_at: new Date(ended).toISOString(), status: 'failed' }, true, NOW), ended)
})

test('a run without an end stops at its last activity when the project is paused', () => {
  const run = { started_at: new Date(START).toISOString(), status: 'failed', last_event_at: new Date(LAST).toISOString() }
  // Advancing the clock must not move the bar: the project is not working.
  assert.equal(runBarEnd(run, true, NOW), LAST)
  assert.equal(runBarEnd(run, true, NOW + 3_600_000), LAST)
})

test('a stalled running bar also freezes in a paused project', () => {
  const run = { started_at: new Date(START).toISOString(), status: 'running', last_event_at: new Date(LAST).toISOString() }
  assert.equal(runBarEnd(run, true, NOW), LAST)
})

test('only a live run in an unpaused project reaches now', () => {
  const run = { started_at: new Date(START).toISOString(), status: 'running', last_event_at: new Date(LAST).toISOString() }
  assert.equal(runBarEnd(run, false, NOW), NOW)
})

test('a run with no recorded activity stops where it started, not at now', () => {
  const run = { started_at: new Date(START).toISOString(), status: 'failed' }
  assert.equal(runBarEnd(run, true, NOW), START)
})
