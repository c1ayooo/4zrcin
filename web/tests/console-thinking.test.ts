// commander 对话的「思考中」占位（2026-12-12）：
//
// 失败原因：从点击发送到第一段回复之间，页面只有操作员自己那条消息。实测最近
// 四轮首字前分别等了 19.5／33.4／60.1／74.3 秒（journal 的 input 到第一条
// message_delta），而原先把「助手思考中…」绑在 POST 的 sending 上，POST 一返回
// 就消失，留下的正是最长的那段静默。边界：只补等待的可见性，不改回合协议，
// 不伪造进度；真实回复、失败与草案照旧从 run journal 流进来。
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const read = (rel: string) => readFile(fileURLToPath(new URL(`../src/${rel}`, import.meta.url)), 'utf8')

test('等待从点击开始：POST 返回的 run id 立刻接管事件流', async () => {
  const source = await read('console/ConsoleView.tsx')
  assert.match(source, /setAwaitingRound\(\{ since: startedAt \}\)/, '点击即进入等待，不等 POST')
  assert.match(source, /const out = await api\.consoleMessage\(/, '发送返回回合 id')
  assert.match(source, /setAwaitingRound\(\{ runID: out\.run_id, since: startedAt \}\)/, 'run id 落到等待状态')
  assert.match(source, /sentRunID \?\? newestRound\?\.id \?\? null/, '事件流优先接刚发出的回合')
  assert.match(source, /setAwaitingRound\(null\)/, '发送失败清掉等待')
})

test('回合开口才结束等待：旧回合的事件不能误判为新回合的回复', async () => {
  const source = await read('console/ConsoleView.tsx')
  // send 已经等过 runs.reload：发送的回合出现在 runs 列表里，才说明屏幕上的
  // 事件流属于这一轮；在那之前它可能还是上一轮的回放。
  assert.match(
    source,
    /const roundSettled = sentRunID !== undefined && rounds\.some\(\(r\) => r\.id === sentRunID\)/,
    '发送的回合入列后才认领事件',
  )
  assert.match(source, /roundSettled &&\s*\n?\s*streamEvents\.some\(/, '回复判定以回合入列为前提')
  assert.match(source, /e\.kind === 'message_delta' \|\| \(e\.kind === 'message' && \(!e\.role \|\| e\.role === 'assistant'\)\)/, '首段增量或最终 message 都算开口')
  assert.match(source, /roundFailed = roundSettled && streamEvents\.some\(\(e\) => e\.kind === 'error'\)/, '失败回合也结束等待')
})

test('占位渲染在对话流末尾，并且是唯一的等待提示', async () => {
  const source = await read('console/ConsoleView.tsx')
  assert.match(source, /empty=\{commanderEvents\.length === 0 && !awaitingReply\}/, '等待时不说「还没有对话」')
  assert.match(source, /waitingSince=\{awaitingReply \? awaitingRound\?\.since : undefined\}/, '等待状态传进对话流')
  assert.match(source, /\{waitingSince !== undefined && <ThinkingRow since=\{waitingSince\} \/>\}/, '占位排在最后一条消息之后')
  assert.match(source, /commander思考中/, '文案说清谁在思考')
  assert.match(source, /秒|s</, '显示已等待时长')
  assert.match(source, /role="status" aria-live="polite"/, '对读屏器只播报一次状态')
  assert.doesNotMatch(source, /助手思考中…/, '旧的 composer 行删除，避免两个提示')
  assert.doesNotMatch(source, /思考中.*\d+%/, '不伪造进度百分比')
})

test('等待属于这一页的发送：切换会话不串提示', async () => {
  const source = await read('console/ConsoleView.tsx')
  // 占位只在 commander 选中态渲染；执行会话、意图视图不读这份状态。
  assert.match(source, /\{selected\.kind === 'commander' && \(\s*\n\s*<FlowView/, '只有 commander 对话渲染等待占位')
})
