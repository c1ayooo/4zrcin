// 卡尔曼工单 07：控制台的运行结算读面与完成意图溯源。
//
// 失败场景（规格 Problem 1）：harness 报失败而账本里有产出时，操作员只看到一句
// 通用失败原因——开发账本 9 个失败运行全部落了事实，却全都读成白跑。这里的
// 三条底线：结束标记只来自接口的结束类别或结算记录（缺席不冒充产出判断）；
// 没有结算记录的运行显示「没有记录」，不显示成全零；完成溯源里事后被更正或
// 撤回的条目带标记，「当时接受了什么」才对得上现在的账本。
import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { createTestServer } from './helpers/vite.ts'
import {
  outcomeCategory,
  provenanceMark,
  runOutcomeMark,
  settleLine,
} from '../src/lib/kalman.ts'
import type { Fact, Run, SettleRecord } from '../src/lib/types.ts'

// ---- 夹具 ----

const settle = (over: Partial<SettleRecord> = {}): SettleRecord => ({
  facts: 2,
  notes: 1,
  verified_evidence: 1,
  missing_evidence: 0,
  gain: { facts: 2, capabilities: 0, access: 1, coverage: 2 },
  ...over,
})

const run = (over: Partial<Run> = {}): Run =>
  ({
    id: 'r_1',
    intent_id: 'in_1',
    node: 'local',
    status: 'failed',
    started_at: '2026-12-01T01:00:00Z',
    events: 3,
    declared_facts: 2,
    ...over,
  }) as Run

const fact = (over: Partial<Fact>): Fact =>
  ({ id: over.id ?? 'f_x', claim_version: 1, withdrawn: false, ...over }) as Fact

// ---- 结束标记（运行列表行与详情状态条共用） ----

test('失败但有产出与失败且无产出一眼可分', () => {
  const withOutput = runOutcomeMark(run({ outcome_category: 'failed_with_output' }))
  const silent = runOutcomeMark(run({ outcome_category: 'failed_silent' }))
  assert.match(withOutput?.label ?? '', /有产出/)
  assert.match(silent?.label ?? '', /无产出/)
  assert.notEqual(withOutput?.cls, silent?.cls)
})

// 边界：旧运行行没有结算记录，结束类别为空。标记退回状态词本身——
// declared_facts 是旧口径，不许包装成「有产出」的说法继续流传。
test('没有结算记录的旧运行只写状态词，不冒充产出判断', () => {
  const mark = runOutcomeMark(run({ status: 'failed' }))
  assert.equal(mark?.label, '失败')
  assert.doesNotMatch(mark?.label ?? '', /产出/)
  const done = runOutcomeMark(run({ status: 'done' }))
  assert.equal(done?.label, '完成')
})

// 边界：/api/runs 之外拿到的运行行（如驳回警告的回执）不带包装键，
// 结算记录在场时按同一条规则推出类别，读面不打折。
test('结束类别缺席而结算记录在场时按记录与状态推出', () => {
  assert.equal(outcomeCategory(run({ settle: settle() })), 'failed_with_output')
  assert.equal(
    outcomeCategory(run({ status: 'done', settle: settle({ facts: 0, notes: 0 }) })),
    'completed_silent',
  )
  assert.equal(outcomeCategory(run({ status: 'canceled', settle: settle() })), 'canceled')
})

test('在跑的运行没有结束标记，也不显示结算行素材', () => {
  assert.equal(runOutcomeMark(run({ status: 'running', settle: settle() })), undefined)
})

// ---- 结算计数行（运行详情） ----

test('结算计数一行给出各项计数与增益分量', () => {
  const line = settleLine(
    settle({
      missing_evidence: 1,
      premise_drift: [{ fact_id: 'f_a', from: 1, to: 2 }],
    }),
  )
  assert.match(line, /事实 2/)
  assert.match(line, /线索 1/)
  assert.match(line, /证据可校验 1/)
  assert.match(line, /缺原件 1/)
  assert.match(line, /能力 0/)
  assert.match(line, /访问 1/)
  assert.match(line, /覆盖 2/)
  assert.match(line, /前提已变 1/)
})

test('没有结算记录显示「没有记录」，不是全零', () => {
  const line = settleLine(undefined)
  assert.match(line, /没有记录/)
  assert.doesNotMatch(line, /事实 0/)
})

// ---- 溯源标记 ----

// Changed 是服务端对「之后变过」的判定；本地的分页事实行只用来把
// 「变过」细分成更正与撤回。分页读不到的条目不能因为缺席就被说成
// 不在账本——写「已变化」。
test('溯源标记：更正与撤回分说，分页读不到的写已变化', () => {
  const changed = ['f_1', 'f_2', 'f_3']
  assert.equal(
    provenanceMark({ fact_id: 'f_1', claim_version: 1 }, changed, fact({ id: 'f_1', claim_version: 2 })),
    '已更正',
  )
  assert.equal(
    provenanceMark({ fact_id: 'f_2', claim_version: 1 }, changed, fact({ id: 'f_2', withdrawn: true })),
    '已撤回',
  )
  assert.equal(provenanceMark({ fact_id: 'f_3', claim_version: 1 }, changed, undefined), '已变化')
  assert.equal(provenanceMark({ fact_id: 'f_9', claim_version: 1 }, changed, undefined), '')
})

// ---- 渲染：溯源卡与过程视图的结算行 ----

let server: Awaited<ReturnType<typeof createTestServer>>
let DoneProvenanceCard: React.ComponentType<any>
let ProcessView: React.ComponentType<any>

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  DoneProvenanceCard = (await server.ssrLoadModule('/src/components/DoneProvenanceCard.tsx'))
    .DoneProvenanceCard
  ProcessView = (await server.ssrLoadModule('/src/console/ProcessView.tsx')).ProcessView
})

after(async () => {
  await server?.close()
})

const emptyProcess = () => ({
  steps: [],
  summaryFacts: [],
  totals: { steps: 0, tasks: 0, failedTasks: 0, problems: 0, llmMs: 0, toolMs: 0 },
})

test('溯源卡列出完成时的事实与版本，被更正的条目带标记', () => {
  const provenance = {
    intent_id: 'in_1',
    run_id: 'r_9',
    outcome_category: 'completed_with_output',
    facts: [
      { fact_id: 'f_1', claim_version: 1 },
      { fact_id: 'f_2', claim_version: 2 },
    ],
    changed: ['f_1'],
  }
  const facts = [fact({ id: 'f_1', claim_version: 2 }), fact({ id: 'f_2', claim_version: 2 })]
  const html = renderToStaticMarkup(React.createElement(DoneProvenanceCard, { provenance, facts }))
  assert.match(html, /f_1/)
  assert.match(html, /v1/)
  assert.match(html, /已更正/)
  assert.match(html, /f_2/)
  assert.doesNotMatch(html, /无产出依据/)
})

test('完成但无产出依据的意图在溯源卡里标注，不列事实行', () => {
  const provenance = { intent_id: 'in_1', run_id: 'r_9', outcome_category: 'completed_silent' }
  const html = renderToStaticMarkup(React.createElement(DoneProvenanceCard, { provenance }))
  assert.match(html, /完成但无产出依据/)
  assert.match(html, /r_9/)
})

test('过程视图：失败但有产出的运行显示结束标记与结算计数', () => {
  const r = run({ outcome_category: 'failed_with_output', settle: settle() })
  const html = renderToStaticMarkup(
    React.createElement(ProcessView, { process: emptyProcess(), run: r, facts: null, events: [], running: false }),
  )
  assert.match(html, /失败 · 有产出/)
  assert.match(html, /事实 2/)
  assert.match(html, /覆盖 2/)
})

test('过程视图：旧运行行的结算行写「没有记录」，不写全零', () => {
  const r = run({})
  const html = renderToStaticMarkup(
    React.createElement(ProcessView, { process: emptyProcess(), run: r, facts: null, events: [], running: false }),
  )
  assert.match(html, /没有记录/)
  assert.doesNotMatch(html, /有产出/)
  assert.doesNotMatch(html, /事实 0/)
})

test('过程视图：在跑的运行不出现结算行', () => {
  const r = run({ status: 'running', settle: settle() })
  const html = renderToStaticMarkup(
    React.createElement(ProcessView, { process: emptyProcess(), run: r, facts: null, events: [], running: false }),
  )
  assert.doesNotMatch(html, /结算/)
})
