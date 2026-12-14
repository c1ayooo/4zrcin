// 会话页指挥官对话的纯函数（lib/commander-conversation.ts）。
//
// 失败场景：操作员给意图的直发混进指挥官对话；控制面注入消息的寻址头被当成
// 正文显示；没解析出参与者的地址被猜成指挥官；已读集合与全局提醒数的不是同
// 一批消息，两处未读数对不上。这里锁住线程只收操作员与指挥官之间的消息、
// 寻址头被剥掉、无法解析的地址留在线程之外、收件箱键集合与线程同源。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  attachmentLine,
  bodySegments,
  commanderConversation,
  composeMessage,
  conversationKindLabel,
  deliveryLabel,
  insertMention,
  mentionQuery,
  operatorInboxKeys,
  splitAddressingHeader,
  unseenForOperator,
} from '../src/lib/commander-conversation.ts'
import type { IOAProjectedMessage } from '../src/lib/types.ts'

function message(fields: Partial<IOAProjectedMessage> & Pick<IOAProjectedMessage, 'ioa_message_id'>): IOAProjectedMessage {
  return { status: 'saved', ...fields }
}

test('寻址头被剥掉，正文从换行之后开始', () => {
  const collab = splitAddressingHeader('[collab] from=commander to=operator kind=say message_id=m_1 in_reply_to=m_0\n第一行\n第二行')
  assert.equal(collab.body, '第一行\n第二行')
  assert.deepEqual(collab.header, { from: 'commander', to: 'operator', kind: 'say', messageId: 'm_1', inReplyTo: 'm_0' })

  // 控制台投递在 from= 后面带来源说明，读的时候去掉。
  const inbox = splitAddressingHeader('[消息] from=操作员（控制台） kind=say message_id=m_2\n原文')
  assert.equal(inbox.body, '原文')
  assert.equal(inbox.header?.from, '操作员')

  const redelivered = splitAddressingHeader('[重投] [collab] from=commander to=operator kind=note message_id=m_3\n再投一次')
  assert.equal(redelivered.body, '再投一次')
  assert.equal(redelivered.header?.messageId, 'm_3')
})

test('不是本控制面写的头，原文一字不动', () => {
  for (const text of [
    '普通消息没有头',
    '[collab] 这行没有可识别字段\n正文保持完整',
    '[机械通知] 没有事实指针\n正文保持完整',
    '[别的东西] from=commander\n不是我们的标记',
  ]) {
    assert.deepEqual(splitAddressingHeader(text), { header: null, body: text })
  }
  // 换行缺失：头在而正文为空，正文就是空串，不把头当正文。
  assert.deepEqual(splitAddressingHeader('[collab] from=commander to=operator kind=say message_id=m_9'), {
    header: { from: 'commander', to: 'operator', kind: 'say', messageId: 'm_9', inReplyTo: '' },
    body: '',
  })
})

test('线程只收操作员与指挥官之间的消息，按时间先后', () => {
  const thread = commanderConversation([
    message({ ioa_message_id: 'm_late', from: 'commander', to: 'operator', text: '收到，下一轮处理', created_at: '2026-12-14T02:00:00Z' }),
    message({ ioa_message_id: 'm_intent', from: 'operator', to: 'pt_in_a', text: '给意图的直发', created_at: '2026-12-14T01:30:00Z' }),
    message({ ioa_message_id: 'm_exec', from: 'pt_in_a', to: 'commander', text: '执行者上报', created_at: '2026-12-14T01:40:00Z' }),
    message({ ioa_message_id: 'm_early', from: 'operator', to: 'commander', text: '把日志审计也纳入范围', created_at: '2026-12-14T01:00:00Z', status: 'delivered' }),
    message({ ioa_message_id: 'm_notice', from: 'ledger', to: 'operator', text: '[机械通知] fact=f_1 v2 message_id=n_1', created_at: '2026-12-14T01:50:00Z' }),
    message({ ioa_message_id: 'm_unresolved', from: 'sess_unknown', to: 'operator', text: '来源没解析出参与者', created_at: '2026-12-14T01:55:00Z' }),
  ])
  assert.deepEqual(
    thread.map((row) => [row.key, row.side, row.body]),
    [
      ['m_early', 'operator', '把日志审计也纳入范围'],
      ['m_late', 'commander', '收到，下一轮处理'],
    ],
  )
  // 投递位置说的是记录在哪，不是对方读过。
  assert.deepEqual(thread.map((row) => row.statusLabel), ['收件箱已接收', 'IOA 已保存'])
  assert.equal(thread[0].statusHint, '创建时指挥官正在运行，harness 已把它交给指挥官的收件箱')
  assert.equal(thread[1].statusHint, '创建时指挥官不在运行，下一次运行才开始读')
})

test('控制台直投没有来源会话：寻址头里的 from 认出发件人', () => {
  const thread = commanderConversation(
    [message({ ioa_message_id: 'm_console', to: 'commander', text: '[消息] from=operator kind=say message_id=m_console\n先只做只读验证', created_at: '2026-12-14T01:00:00Z' })],
    { commander: { id: 'commander', kind: 'commander', title: '指挥官' } },
  )
  assert.deepEqual(thread.map((row) => [row.side, row.body]), [['operator', '先只做只读验证']])
})

test('参与者的会话地址经参与者表认出指挥官', () => {
  const thread = commanderConversation(
    [message({ ioa_message_id: 'm_session', from: 'sess_cmd', to: 'operator', text: '需要你确认范围', created_at: '2026-12-14T01:00:00Z' })],
    { sess_cmd: { id: 'commander', kind: 'commander', title: '指挥官', session: 'sess_cmd' } },
  )
  assert.deepEqual(thread.map((row) => row.side), ['commander'])
})

test('没有正文的消息写明没有正文，不留空行', () => {
  const thread = commanderConversation([message({ ioa_message_id: 'm_empty', from: 'commander', to: 'operator', text: '   ', created_at: '2026-12-14T01:00:00Z' })])
  assert.equal(thread[0].body, '（无正文）')
})

test('时间相同或缺失时保持 IOA 给出的顺序', () => {
  const thread = commanderConversation([
    message({ ioa_message_id: 'a', from: 'operator', to: 'commander', text: '甲', created_at: '2026-12-14T01:00:00Z' }),
    message({ ioa_message_id: 'b', from: 'commander', to: 'operator', text: '乙' }),
    message({ ioa_message_id: 'c', from: 'commander', to: 'operator', text: '丙', created_at: '2026-12-14T01:00:00Z' }),
  ])
  assert.deepEqual(thread.map((row) => row.key), ['a', 'b', 'c'])
  // 没有消息 id 的行也有稳定的键，顺序由排序后的位置给出。
  assert.equal(commanderConversation([{ status: 'saved', from: 'operator', to: 'commander', text: '无 id' }])[0].key, 'conversation-row-0')
})

test('消息标记：说话与下发不加标记，其余照实写', () => {
  assert.equal(conversationKindLabel('say'), '')
  assert.equal(conversationKindLabel('directive'), '')
  assert.equal(conversationKindLabel('escalation'), '直发上报')
  assert.equal(conversationKindLabel('question'), '提问')
  // 不认识的 kind 原样显示，不猜一个名字。
  assert.equal(conversationKindLabel('handoff'), 'handoff')
  assert.equal(
    commanderConversation([message({ ioa_message_id: 'm_esc', from: 'operator', to: 'commander', kind: 'escalation', text: '操作员给意图 in_a 直发了一条消息' })])[0].kindLabel,
    '直发上报',
  )
})

test('投递位置的说法', () => {
  assert.deepEqual(deliveryLabel('delivered').label, '收件箱已接收')
  assert.equal(deliveryLabel('saved').label, 'IOA 已保存')
  assert.equal(deliveryLabel('undelivered').label, '未送达')
  assert.deepEqual(deliveryLabel(''), { label: '—', hint: 'IOA 记录的投递状态' })
})

test('发给操作员的收件键集合与线程同源：提醒、角标、对话读同一批', () => {
  const messages = [
    message({ ioa_message_id: 'm_to_op', from: 'commander', to: 'operator', text: '给你的一条' }),
    message({ ioa_message_id: 'm_to_cmd', from: 'operator', to: 'commander', text: '给指挥官的一条' }),
    // 机械通知也发给操作员：提醒会数到它，所以它必须在同一个集合里。
    message({ ioa_message_id: 'm_notice', from: 'ledger', to: 'operator', text: '[机械通知] fact=f_1 v2 message_id=n_1' }),
    message({ ioa_message_id: 'm_to_intent', from: 'operator', to: 'pt_in_a', text: '给意图的' }),
    // 没有传输层 id 的记录没有键：它数不进未读，也不冒用别的 id。
    { status: 'saved', from: 'commander', text: '[collab] from=commander to=operator kind=say message_id=h_1\n没有传输层 id' },
  ]
  assert.deepEqual(operatorInboxKeys(messages), ['m_to_op', 'm_notice'])
  assert.equal(unseenForOperator(operatorInboxKeys(messages), new Set()), 2)
  assert.equal(unseenForOperator(operatorInboxKeys(messages), new Set(['m_to_op', 'm_notice'])), 0)
  assert.equal(unseenForOperator(operatorInboxKeys(messages), new Set(['m_to_op'])), 1)
})

// 2026-12-14，操作员要求对话能 @ 意图、能带文件。两者都只是消息正文的一部分：指挥官
// 读到的就是发出的原文。这里锁住写入与读回互逆、@ 只认独立的意图 id、光标所在的
// @ 才是正在输入的引用。
test('附件行写出来的是名字、读取路径与字节数，读回成文件段', () => {
  const line = attachmentLine({ id: 'file_abc2345', name: '目标清单.txt', size: 28 })
  assert.equal(line, '- 目标清单.txt（/api/files/file_abc2345，28 字节）')
  const segments = bodySegments(`先看这个\n\n${line}`)
  assert.deepEqual(segments.filter((segment) => segment.kind !== 'text'), [
    { kind: 'file', id: 'file_abc2345', name: '目标清单.txt', size: 28 },
  ])
  // 文本段拼回去是空行之前的原文，一个字符不丢。
  assert.equal(
    segments.filter((segment) => segment.kind === 'text').map((segment) => (segment as { text: string }).text).join(''),
    '先看这个\n\n',
  )
  // 不是本控制面写的行，原样是正文。
  assert.deepEqual(bodySegments('- /api/files/file_abc2345，28 字节）'), [{ kind: 'text', text: '- /api/files/file_abc2345，28 字节）' }])
})

test('消息 = 正文加每个附件一行；只有附件时没有空行', () => {
  const files = [
    { id: 'file_aaaaaa2', name: 'a.txt', size: 3 },
    { id: 'file_bbbbbb2', name: 'b.txt', size: 5 },
  ]
  assert.equal(composeMessage('  看看这两份  ', files), '看看这两份\n\n- a.txt（/api/files/file_aaaaaa2，3 字节）\n- b.txt（/api/files/file_bbbbbb2，5 字节）')
  assert.equal(composeMessage('   \n', files), '- a.txt（/api/files/file_aaaaaa2，3 字节）\n- b.txt（/api/files/file_bbbbbb2，5 字节）')
  assert.equal(composeMessage('只有正文', []), '只有正文')
})

test('@ 只认独立的意图 id', () => {
  assert.deepEqual(bodySegments('看看 @in_abc1234 的进度'), [
    { kind: 'text', text: '看看 ' },
    { kind: 'mention', id: 'in_abc1234' },
    { kind: 'text', text: ' 的进度' },
  ])
  assert.deepEqual(bodySegments('邮箱 someone@in_abc1234.com'), [{ kind: 'text', text: '邮箱 someone@in_abc1234.com' }])
  assert.deepEqual(bodySegments('（@in_abc1234）'), [
    { kind: 'text', text: '（' },
    { kind: 'mention', id: 'in_abc1234' },
    { kind: 'text', text: '）' },
  ])
})

test('正在输入的 @：光标所在的那个，前面必须是行首或空白', () => {
  assert.deepEqual(mentionQuery('看看 @in_ab', 10), { start: 3, query: 'in_ab' })
  assert.deepEqual(mentionQuery('@', 1), { start: 0, query: '' })
  // 光标已经离开了那个 @：不是正在输入。
  assert.equal(mentionQuery('看看 @in_ab 然后呢', 16), null)
  // 词中间的 @ 不是引用。
  assert.equal(mentionQuery('someone@in', 10), null)
  // @ 之后到光标是一段没有空白的字符：可以是 id 的一部分，也可以是标题里的词。
  assert.deepEqual(mentionQuery('看 @资产', 5), { start: 2, query: '资产' })
  // @ 后面遇见空白：那段已经结束，不是正在输入的引用。
  assert.equal(mentionQuery('看 @资产 清单', 8), null)
})

test('选中一个意图：替换光标处的 @，光标落在引用之后', () => {
  assert.deepEqual(insertMention('看看 @in', 7, 'in_abc1234'), { text: '看看 @in_abc1234 ', caret: 15 })
  // 没有正在输入的 @：什么都不改。
  assert.deepEqual(insertMention('看看', 2, 'in_abc1234'), { text: '看看', caret: 2 })
})
