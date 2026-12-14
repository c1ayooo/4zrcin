// 指挥官轮次的折叠（lib/commander-round.ts）。
//
// 2026-12-14，操作员要求对话在回复之前显示思考中、实时滚动模型文本。引擎一直在流式
// 输出增量，控制面此前把它折掉不进日志；现在指挥官轮次的日志里有 message_delta
// （role 为 reasoning 或 assistant）。这里锁住：推理与正文按轮次分开累加、最后动作取
// 日志原话、只有发给操作员的消息才算回复、轮次在对话里的位置，以及「这一轮是不是在
// 回应操作员」——只有被操作员的话唤起的轮次才算。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { foldRound, latestCommanderRound, latestRoundWake, roundAnswers, roundIndex } from '../src/lib/commander-round.ts'
import type { Event, Run } from '../src/lib/types.ts'

const delta = (role: string, text: string, turn = 't1'): Event => ({ kind: 'message_delta', role, text, turn_id: turn, at: '2026-12-14T01:00:00Z' })

test('推理与正文分开累加，最后动作取日志原话', () => {
  const view = foldRound([
    delta('reasoning', '先看'),
    delta('reasoning', '账本'),
    { kind: 'http', text: 'GET /api/runs', at: '' },
    delta('assistant', '准备', 't1'),
    delta('assistant', '派发', 't1'),
    { kind: 'artifact', tool: 'spray', text: 'web', at: '' },
    { kind: 'http', text: 'POST /api/intents/in_a/run', at: '' },
    delta('reasoning', '第二轮', 't2'),
  ])
  assert.deepEqual(view.reasoning, ['先看账本', '第二轮'])
  assert.deepEqual(view.text, ['准备派发'])
  assert.equal(view.lastAction, 'POST /api/intents/in_a/run')
  // artifact 是一次 http 调用的随附产物，不另算一个动作。
  assert.equal(view.actions, 2)
  assert.equal(view.chars, '先看账本'.length + '准备派发'.length + '第二轮'.length)
  assert.equal(view.replied, false)
})

test('只有发给操作员的消息才算回复', () => {
  const toExecutor = { kind: 'collab_message', text: '提示', to: 'pt_in_x', at: '' } as unknown as Event
  assert.equal(foldRound([toExecutor]).replied, false)
  assert.equal(foldRound([{ ...toExecutor, to: 'operator' }]).replied, true)
  // 发给别人的消息也算一个动作，动作文字照实写收件人。
  assert.equal(foldRound([toExecutor]).lastAction, '发消息给 pt_in_x')
})

test('轮次排在它开始之后的第一条消息之前；没有就更靠后', () => {
  const at = ['2026-12-14T01:00:00Z', '2026-12-14T01:05:00Z', '2026-12-14T01:20:00Z']
  assert.equal(roundIndex(at, '2026-12-14T01:10:00Z'), 2)
  assert.equal(roundIndex(at, '2026-12-14T01:30:00Z'), 3)
  // 开始时间读不出来：当作没有可比较的时刻，放在末尾。
  assert.equal(roundIndex(at, ''), 3)
})

test('只认最近的一轮指挥官运行', () => {
  const run = (id: string, purpose: string, started_at: string): Run => ({ id, purpose, started_at, status: 'done', intent_id: '', events: 0 } as unknown as Run)
  const runs = [run('r_old', 'commander', '2026-12-14T01:00:00Z'), run('r_new', 'commander', '2026-12-14T02:00:00Z'), run('r_exec', '', '2026-12-14T03:00:00Z')]
  assert.equal(latestCommanderRound(runs)?.id, 'r_new')
  assert.equal(latestCommanderRound([runs[2]]), null)
})

test('只有被操作员的话唤起的那一轮才进对话', () => {
  const started = '2026-12-14T01:10:00Z'
  const run = { started_at: started } as Run
  const after = [{ side: 'operator', createdAt: '2026-12-14T01:00:00Z' }]
  assert.equal(roundAnswers(run, after, 'message'), true)
  assert.equal(roundAnswers(run, after, 'operator'), true)
  // 账本变化、心跳、截止时间唤醒的轮次是在看项目，不是在回操作员的话：
  // 2026-12-14 实测，一条消息之后的 5 轮都被显示成了「思考中」。
  for (const wake of ['ledger', 'heartbeat', 'deadline', 'idle', 'handoff', undefined, '']) {
    assert.equal(roundAnswers(run, after, wake as string | undefined), false, `wake ${wake}`)
  }
  // 操作员还没说过话：没有人可回。
  assert.equal(roundAnswers(run, [], 'message'), false)
  assert.equal(roundAnswers(run, [{ side: 'commander', createdAt: '2026-12-14T01:00:00Z' }], 'message'), false)
  // 轮次开始之后操作员又发了消息：这一轮回应不了那条。
  assert.equal(roundAnswers(run, [{ side: 'operator', createdAt: '2026-12-14T01:30:00Z' }], 'message'), false)
})

test('最近一轮的唤醒原因：在跑的看现场，跑完的看上一轮', () => {
  assert.equal(latestRoundWake({ activity: { phase: 'model', wake: 'message' }, last_wake: 'ledger' }), 'message')
  assert.equal(latestRoundWake({ activity: { phase: 'idle', wake: 'idle' }, last_wake: 'idle' }), 'idle')
  assert.equal(latestRoundWake({ activity: { phase: 'idle', wake: 'idle' } }), 'idle')
  assert.equal(latestRoundWake(undefined), undefined)
})
