// The graph's node panel ties back to the run ledger: one line names the latest
// executor run, its state in the run page's words, its duration and start, and
// (when the shell provides the route) opens it. It exists for every state, not
// only for a cancellation.
import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { createTestServer } from './helpers/vite.ts'
import type { Run } from '../src/lib/types.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let RunSummaryLine: React.ComponentType<{ run: Run; onOpenRun?: (runID: string) => void }>

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  RunSummaryLine = (await server.ssrLoadModule('/src/components/graph/RunSummaryLine.tsx')).RunSummaryLine
})

after(async () => {
  await server?.close()
})

function run(over: Partial<Run> = {}): Run {
  return {
    id: 'r_d05stop',
    intent_id: 'in_d05',
    node: 'local',
    status: 'canceled',
    cancel_cause: 'park',
    exit_reason: '停放：d-05 flag 已 submit，回收槽位起新题。',
    started_at: '2026-11-24T22:00:56+08:00',
    ended_at: '2026-11-24T22:02:15+08:00',
    ...over,
  } as Run
}

test('the latest run is one line in the run page vocabulary', () => {
  const html = renderToStaticMarkup(
    React.createElement(RunSummaryLine, { run: run(), onOpenRun: () => {} }),
  )
  assert.match(html, /最近运行/)
  assert.match(html, /r_d05stop/)
  assert.match(html, /停放/, 'the structured cause is the same label the run page shows')
  assert.match(html, /1m19s/, 'how long the attempt took')
  assert.match(html, /运行详情/, 'the route back to the ledger')
})

test('without a route callback there is no link', () => {
  const html = renderToStaticMarkup(React.createElement(RunSummaryLine, { run: run() }))
  assert.doesNotMatch(html, /运行详情/)
})

// A run dispatched after a confirmed WAF stop carries the outbound slowdown; the
// line names it in the present tense only while the run is live.
test('a paced run says so, in the tense of its state', () => {
  const running = renderToStaticMarkup(
    React.createElement(RunSummaryLine, { run: run({ status: 'running', cancel_cause: undefined, waf_slowdown: true }) }),
  )
  assert.match(running, /出站减速中/)
  const done = renderToStaticMarkup(
    React.createElement(RunSummaryLine, { run: run({ status: 'done', cancel_cause: undefined, waf_slowdown: true }) }),
  )
  assert.match(done, /出站已减速/)
  assert.doesNotMatch(done, /出站减速中/)
  assert.doesNotMatch(
    renderToStaticMarkup(React.createElement(RunSummaryLine, { run: run({ status: 'running', cancel_cause: undefined }) })),
    /出站/,
    'an ordinary run carries no pacing marker',
  )
})

test('done and failed attempts use the same vocabulary', () => {
  const done = renderToStaticMarkup(
    React.createElement(RunSummaryLine, { run: run({ status: 'done', cancel_cause: undefined, exit_reason: 'completed' }) }),
  )
  assert.match(done, /完成/)
  const failed = renderToStaticMarkup(
    React.createElement(RunSummaryLine, { run: run({ status: 'failed', cancel_cause: undefined, exit_reason: '评估未通过' }) }),
  )
  assert.match(failed, /失败/)
})
