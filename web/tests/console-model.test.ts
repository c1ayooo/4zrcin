// The console session model (docs/04 M2): intents + runs → the left column's
// groups and the commander's assistant rounds. Pure functions only, so these
// tests pin the grouping rules the conversation surface renders without a DOM.
import test from 'node:test'
import assert from 'node:assert/strict'
import {
  buildFlow,
  buildIntentGroups,
  buildObservation,
  buildProcess,
  consoleRounds,
  groupGroups,
  groupOfIntent,
  hhmm,
  intentProvenanceLine,
  mergeFactsIntoFlow,
  runForSession,
  runDuration,
  stepIdea,
  toolCallSummary,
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
  assert.equal(groupOfIntent(intent('a', 'dropped')), 'dropped')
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

test('被放弃的草案不再需要前端隐藏机制：dropped 是账本状态，分组渲染自然排除', () => {
  // 失败原因：「放弃」曾是浏览器内存里的 dismissed 集合，账本仍是 draft，
  // 刷新后被拒的建议在待确认组复活（现场反馈）。改为 store.DropIntent 落
  // dropped 状态后，drafts 只含 status==='draft'，分组按 status 自然分流。
  // 边界：dropped 意图不属于 draft 组，也不进待确认计数。
  const draftsList = [intent('in_a', 'draft'), intent('in_b', 'dropped'), intent('in_c', 'draft')]
  const onlyDrafts = draftsList.filter((d) => d.status === 'draft')
  assert.deepEqual(onlyDrafts.map((d) => d.id), ['in_a', 'in_c'])
  assert.deepEqual(onlyDrafts.map((d) => groupOfIntent(d)), ['draft', 'draft'])
  assert.equal(groupOfIntent(intent('in_b', 'dropped')), 'dropped')
})

test('intentProvenanceLine 给出放弃/采用的操作员与时间，普通意图返回空', () => {
  // 失败原因：已放弃的卡片原来不可点，操作员看不到这条建议被谁、何时拒绝；
  // 抽屉需要一行可读的出处记录。
  // 边界：dropped 无 dropped_by（旧数据/异常路径）返回空；pending 无采用
  // 记录返回空；时间解析失败时只省略时间不报错。
  const droppedAt = new Date('2026-12-07T02:30:00Z').toISOString()
  const dropped = intent('in_d', 'dropped', { dropped_by: 'op-1', dropped_at: droppedAt } as Partial<Intent>)
  const line = intentProvenanceLine(dropped)
  assert.ok(line.startsWith('放弃：op-1'), line)
  assert.ok(line.includes(new Date(droppedAt).toLocaleString()), line)
  assert.equal(intentProvenanceLine(intent('in_x', 'dropped')), '')
  assert.equal(intentProvenanceLine(intent('in_p', 'pending')), '')
  assert.equal(
    intentProvenanceLine(intent('in_a', 'pending', { adopted_by: 'op-2', adopted_at: droppedAt } as Partial<Intent>)).startsWith('采用：op-2'),
    true,
  )
  assert.equal(intentProvenanceLine(intent('in_run', 'running')), '')
})

// ---- exec-session timeline（docs/04 §7：意图 → 事件 → 结论 → 交接 循环）----

const event = (kind: string, over: Partial<ImportedEvent> = {}): ImportedEvent =>
  ({ kind, at: '2026-11-10T02:00:00Z', ...over }) as ImportedEvent
type ImportedEvent = Parameters<typeof buildFlow>[0][number]

test('buildFlow 内联交接：injected/collab_message 变成时间线上的 handoff 项', () => {
  // 失败原因：交接原来只渲染在右侧静态「交接内容」卡里，journal 顺序里它
  // 夹在哪些工具调用之间完全不可见，操作员对不上先后。
  const flow = buildFlow([
    event('tool_call', { tool: 'exec', call_id: 'c1', at: '2026-11-10T02:00:10Z' }),
    event('injected', { text: '注入提示', at: '2026-11-10T02:00:20Z' }),
    event('collab_message', { text: '同伴消息', at: '2026-11-10T02:00:30Z' }),
    event('tool_result', { call_id: 'c1', at: '2026-11-10T02:00:40Z' }),
  ])
  const kinds = flow.map((item) => item.type)
  assert.deepEqual(kinds, ['tool', 'handoff', 'handoff'])
  // tool_result 并回 call_id 对应的调用块，不另起一项。
  assert.equal(flow[0].type === 'tool' && Boolean(flow[0].result), true)
  const handoffs = flow.filter((item) => item.type === 'handoff')
  assert.deepEqual(handoffs.map((h) => (h.type === 'handoff' ? h.channel : '')), ['injected', 'peer'])
})

test('mergeFactsIntoFlow 把结论插到最后一条不晚于它的事件之后', () => {
  const flow = buildFlow([
    event('tool_call', { tool: 'exec', call_id: 'c1', at: '2026-11-10T02:00:10Z' }),
    event('tool_result', { call_id: 'c1', at: '2026-11-10T02:00:40Z' }),
    event('message', { text: '本轮结论陈述', role: 'assistant', at: '2026-11-10T02:01:00Z' }),
  ])
  const merged = mergeFactsIntoFlow(flow, [
    { id: 'f_1', kind: 'host', title: '9520 是人脸采集服务', withdrawn: false, version: 1, evidence: 2, role: 'declared', createdAt: '2026-11-10T02:00:45Z' },
    { id: 'f_2', kind: 'note', title: '无时间戳结论', withdrawn: false, version: 1, evidence: 0, role: 'declared', createdAt: '' },
    { id: 'f_3', kind: 'service', title: '更早的结论落时间线开头之后', withdrawn: false, version: 1, evidence: 0, role: 'declared', createdAt: '2026-11-10T02:00:05Z' },
  ])
  // f_3（02:00:05）插在首个事件（02:00:10）之前；f_1（02:00:45）插在
  // 调用块（result 并回同一项）之后、结论陈述之前；f_2 没有时间锚，落到末尾。
  const order = merged.map((item) => (item.type === 'fact' ? `fact:${item.row.id}` : item.type))
  assert.deepEqual(order, ['fact:f_3', 'tool', 'fact:f_1', 'assistant', 'fact:f_2'])
})

test('mergeFactsIntoFlow 空结论集原样返回、撤回标记随行走', () => {
  const flow = buildFlow([event('message', { text: 'hi' })])
  assert.equal(mergeFactsIntoFlow(flow, []), flow)
  const merged = mergeFactsIntoFlow(flow, [
    { id: 'f_x', kind: 'note', title: '撤回的结论', withdrawn: true, version: 2, evidence: 1, role: 'declared', createdAt: '2026-11-10T09:00:00Z' },
  ])
  const fact = merged.find((item) => item.type === 'fact')
  assert.ok(fact && fact.type === 'fact' && fact.row.withdrawn === true)
})

test('toolCallSummary 从 raw.tool_call.arguments 提取真实命令，噪声 "<tool> function" 返回空', () => {
  // 失败原因：harness 在 tool_call 行写死的 text 是「bash function」这类
  // 无信息占位，真实命令在 raw.tool_call.arguments（JSON）；头部行照抄
  // text 时满屏都是「bash function」。
  const call = event('tool_call', {
    tool: 'bash',
    text: 'bash function',
    raw: { tool_call: { arguments: JSON.stringify({ command: 'curl -s -H "$AUTH" https://x\nsecond line' }) } },
  })
  assert.equal(toolCallSummary(call), 'curl -s -H "$AUTH" https://x')
  assert.equal(toolCallSummary(event('tool_call', { tool: 'bash', text: 'bash function' })), '')
  assert.equal(toolCallSummary(event('tool_call', { tool: 'read', text: '' })), '')
  assert.equal(toolCallSummary(event('tool_call', { tool: 'read', text: 'README.md 第 3 节' })), 'README.md 第 3 节')
})

test('buildFlow 跳过空的 assistant 收尾 message，不再渲染 … 气泡', () => {
  // 失败原因：工具-only 轮的收尾是一条没有 text 的 assistant message，
  // 渲染成一串「执 …」空气泡。
  const flow = buildFlow([
    event('message', { role: 'assistant', text: '' }),
    event('tool_call', { tool: 'bash', call_id: 'c1' }),
    event('tool_result', { call_id: 'c1', text: 'ok' }),
    event('message', { role: 'assistant', text: '  \n  ' }),
    event('message', { role: 'assistant', text: '有内容的一轮' }),
  ])
  assert.deepEqual(flow.map((item) => item.type), ['tool', 'assistant'])
  const last = flow[1]
  assert.ok(last.type === 'assistant' && last.text === '有内容的一轮')
})

// ---- 观测面板（docs/04 §7：为什么做 / 做了什么 / 得出什么 / 状态怎么变）----

test('buildObservation 按 turn 分组：叙述/结论/工具配对/状态去重/交接与问题计数', () => {
  // 失败原因：对话流里轮次边界、状态载荷（status.state）与产出（artifact）
  // 都埋在事件顺序里，观察者要靠猜；观测面板需要一次派生就给出这些层次。
  // 边界：turn_started 前的事件落空开场轮；重复的相同 status.state 折叠；
  // message_delta 不参与（读 settled message）。
  const obs = buildObservation([
    event('run_started', { text: '意图派发' }),
    event('injected', { text: '本轮任务简报' }),
    event('turn_started', { turn_id: 't1', at: '2026-11-10T02:00:05Z' }),
    event('status', { state: 'llm_request', at: '2026-11-10T02:00:06Z' }),
    event('status', { state: 'llm_request', at: '2026-11-10T02:00:07Z' }),
    event('status', { state: 'tool_exec', at: '2026-11-10T02:00:08Z' }),
    event('message', { role: 'assistant', text: '先探测 9520 端口，因为它是唯一未确认的服务' }),
    event('tool_call', { tool: 'bash', call_id: 'c1', at: '2026-11-10T02:00:10Z' }),
    event('tool_result', { call_id: 'c1', ok: false, at: '2026-11-10T02:00:12Z' }),
    event('tool_call', { tool: 'http', call_id: 'c2' }),
    event('tool_result', { call_id: 'c2', ok: true }),
    event('message', { role: 'assistant', text: '9520 是人脸采集服务，已登记结论' }),
    event('collab_message', { text: '共享给同伴' }),
    event('warning', { text: '证据路径缺失' }),
    event('turn_ended', { turn_id: 't1', stop_reason: 'end_turn', at: '2026-11-10T02:01:10Z' }),
  ])
  assert.equal(obs.totals.turns, 2)
  assert.equal(obs.totals.tools, 2)
  assert.equal(obs.totals.toolFailures, 1)
  assert.equal(obs.totals.handoffs, 2)
  assert.equal(obs.totals.problems, 1)
  const [prelude, t1] = obs.turns
  assert.equal(prelude.id, '')
  assert.equal(prelude.handoffs[0].channel, 'injected')
  assert.equal(t1.id, 't1')
  assert.equal(t1.narrative, '先探测 9520 端口，因为它是唯一未确认的服务')
  assert.equal(t1.conclusion, '9520 是人脸采集服务，已登记结论')
  assert.deepEqual(t1.states.map((s) => s.state), ['llm_request', 'tool_exec'])
  assert.equal(t1.stopReason, 'end_turn')
  assert.equal(t1.tools[0].result?.ok, false)
  assert.equal(t1.problems[0].tone, 'warn')
})

test('buildObservation 无 turn_started 时全部事件落一个轮次，不丢数据', () => {
  const obs = buildObservation([
    event('message', { role: 'assistant', text: '一轮' }),
    event('tool_call', { tool: 'bash', call_id: 'c9' }),
    event('tool_result', { call_id: 'c9', ok: true }),
  ])
  assert.equal(obs.turns.length, 1)
  assert.equal(obs.totals.tools, 1)
  assert.equal(obs.turns[0].narrative, '一轮')
  assert.equal(obs.turns[0].conclusion, '一轮')
})

// ---- 过程视图（docs/04 §7：结论先行、一轮=一步、想法一句话+全文折叠）----

test('buildProcess 把结论锚进对应步骤：晚于某步开始且早于下一步的落该步，前提与无时间的落摘要', () => {
  // 失败原因：结论和过程混在一条时间线上，想快速知道「干成了什么」得从头
  // 滚到尾；过程视图需要把每条事实归到产出它的那一步。
  // 边界：晚于 turn_ended 但早于下一步开始的事实仍归上一步；早于全部步骤
  // 开始（前提）与没有时间戳的行不得假装属于任何步骤。
  const obs = buildProcess(
    [
      event('turn_started', { turn_id: 't1', at: '2026-11-10T02:00:05Z' }),
      event('tool_call', { tool: 'bash', call_id: 'c1' }),
      event('turn_ended', { turn_id: 't1', at: '2026-11-10T02:01:00Z' }),
      event('turn_started', { turn_id: 't2', at: '2026-11-10T02:05:00Z' }),
      event('turn_ended', { turn_id: 't2', at: '2026-11-10T02:06:00Z' }),
    ],
    [
      { id: 'f_pre', kind: 'host', title: '前提：授权范围', withdrawn: false, version: 1, evidence: 0, role: 'premise', createdAt: '2026-11-10T01:00:00Z' },
      { id: 'f_1', kind: 'host', title: '步骤一的结论', withdrawn: false, version: 1, evidence: 2, role: 'declared', createdAt: '2026-11-10T02:01:30Z' },
      { id: 'f_2', kind: 'host', title: '步骤二的结论', withdrawn: false, version: 1, evidence: 1, role: 'declared', createdAt: '2026-11-10T02:05:30Z' },
      { id: 'f_none', kind: 'note', title: '无时间戳结论', withdrawn: false, version: 1, evidence: 0, role: 'declared', createdAt: '' },
    ],
  )
  assert.equal(obs.steps.length, 2)
  assert.deepEqual(obs.steps[0].facts.map((f) => f.id), ['f_1'])
  assert.deepEqual(obs.steps[1].facts.map((f) => f.id), ['f_2'])
  assert.deepEqual(obs.summaryFacts.map((f) => f.id), ['f_pre', 'f_none'])
})

test('buildProcess 无 turn 标记的 journal 落一个兜底步骤，事实锚进该步', () => {
  // 兜底轮以首个事件的时间开场，晚于它的事实仍可锚定；比它更早的才落摘要。
  const obs = buildProcess([event('message', { role: 'assistant', text: '一轮' })], [
    { id: 'f_x', kind: 'host', title: '结论', withdrawn: false, version: 1, evidence: 1, role: 'declared', createdAt: '2026-11-10T02:00:30Z' },
    { id: 'f_pre', kind: 'host', title: '前提', withdrawn: false, version: 1, evidence: 0, role: 'premise', createdAt: '2026-11-10T01:00:00Z' },
  ])
  assert.equal(obs.steps.length, 1)
  assert.deepEqual(obs.steps[0].facts.map((f) => f.id), ['f_x'])
  assert.deepEqual(obs.summaryFacts.map((f) => f.id), ['f_pre'])
})

test('stepIdea 取叙述首个非空行为一句引言：剥 markdown 标记、超长截断', () => {
  // 失败原因：模型叙述是大段 markdown，直接怼在步骤头让人读不下去。
  assert.equal(stepIdea('### 探测网段存活\n先确认哪些主机在线'), '探测网段存活')
  assert.equal(stepIdea('  \n > 引用行\n正文'), '引用行')
  assert.equal(stepIdea('x'.repeat(90)), `${'x'.repeat(80)}…`)
  assert.equal(stepIdea(''), '')
  assert.equal(stepIdea('   \n \n'), '')
})
