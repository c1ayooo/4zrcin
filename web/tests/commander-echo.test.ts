// 发送成功即回显：POST /api/directives 的回执里有这条已发送的记录，操作员在
// 发送成功的一瞬就该在对话里看到自己写的话；通信流的投影随后推来同一条记录时
// 按消息 id 去重，回显行把位置交还给 durable 副本，不出现两行。
//
// 失败场景（2026-12-15 实测）：消息被 50–350 秒的决策轮挡住，投影推送更晚；
// 在这之前对话里没有刚发的那条，操作员只能猜发送有没有成功。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  echoedConversationMessage,
  mergeConversationEcho,
  type ConversationMessage,
} from '../src/lib/commander-conversation.ts'

function threadRow(key: string, at: string): ConversationMessage {
  return { key, side: 'operator', body: `已投递 ${key}`, createdAt: at, status: 'delivered', statusLabel: '收件箱已接收', statusHint: '', kindLabel: '' }
}

test('回显行按回执渲染成对话行', () => {
  const row = echoedConversationMessage({
    id: 'm_app1',
    delivery_id: 'ioa-transport-9',
    text: '看一下 22 端口',
    kind: 'directive',
    status: 'saved',
    created_at: '2026-12-16T10:00:00Z',
  })
  assert.equal(row.key, 'ioa-transport-9') // 投影行的键就是传输 id
  assert.equal(row.side, 'operator')
  assert.equal(row.body, '看一下 22 端口')
  assert.equal(row.statusLabel, 'IOA 已保存')
})

test('投影还没到时，回显独占这一行', () => {
  const echo = echoedConversationMessage({
    id: 'm_app1', delivery_id: 'ioa-9', text: '原文', kind: 'directive', status: 'saved',
    created_at: '2026-12-16T10:00:00Z',
  })
  const thread = [threadRow('older', '2026-12-16T09:59:00Z')]
  const merged = mergeConversationEcho(thread, [echo])
  assert.equal(merged.length, 2)
  assert.deepEqual(merged.map((m) => m.key), ['older', 'ioa-9'])
})

test('投影推来同一条时按消息 id 去重，不出现两行', () => {
  const echo = echoedConversationMessage({
    id: 'm_app1', delivery_id: 'ioa-9', text: '原文', kind: 'directive', status: 'delivered',
    created_at: '2026-12-16T10:00:00Z',
  })
  // 投影行的键是传输 id（ioa_message_id），与回显 key 相同。
  const thread = [threadRow('older', '2026-12-16T09:59:00Z'), threadRow('ioa-9', '2026-12-16T10:00:00Z')]
  const merged = mergeConversationEcho(thread, [echo])
  assert.equal(merged.length, 2)
  assert.equal(merged.filter((m) => m.key === 'ioa-9').length, 1)
})

test('回显按时间落位，不会把历史插到最前', () => {
  const lateEcho = echoedConversationMessage({
    id: 'm_app2', delivery_id: 'ioa-2', text: '早先发的', kind: 'directive', status: 'saved',
    created_at: '2026-12-16T09:00:00Z',
  })
  const thread = [threadRow('ioa-8', '2026-12-16T10:00:00Z')]
  const merged = mergeConversationEcho(thread, [lateEcho])
  assert.deepEqual(merged.map((m) => m.key), ['ioa-2', 'ioa-8'])
})

test('重复回显同一条不叠加', () => {
  const echo = echoedConversationMessage({
    id: 'm_app1', delivery_id: 'ioa-9', text: '原文', kind: 'directive', status: 'saved',
    created_at: '2026-12-16T10:00:00Z',
  })
  const merged = mergeConversationEcho([], [echo, echo])
  assert.equal(merged.length, 1)
})
