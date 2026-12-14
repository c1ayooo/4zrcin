import { test } from 'node:test'
import assert from 'node:assert/strict'
import { parsePeerDelivery, shortAddress } from '../src/lib/ioa.ts'

test('short ids stay honest', () => {
  assert.equal(shortAddress('9da4e9bb76501b6b364c7345664e6c5a'), '9da4e9bb76…')
  assert.equal(shortAddress('abc'), 'abc')
})

test('a harness peer delivery unwraps its envelope instead of leaking the tag', () => {
  // The harness wraps every peer-originated message before injecting it into a
  // session conversation; the journal records the whole wrapped text. Before
  // the parser existed the console rendered the raw <message …> tag as if the
  // executor had said it.
  const wrapped = [
    '<message origin="peer" time="2026-12-04T10:43:16+08:00" sender="3f6b24cd0cbb6a4f73261f8c3618538c" message_id="e4eaed9e2fea5832b64c0bbaffc5908f">',
    '[IOA source_session_id= target_session_id=21ef622542a5200808ec982db090c02d]',
    '共享发现变化：事实 f_ohowodz 的记录版本 v9（update）。这是机械通知，不是事实正文，也不代表授权或已读；请按事实 ID 读取当前状态、版本与证据。',
    '</message>',
  ].join('\n')
  const d = parsePeerDelivery(wrapped)
  assert.notEqual(d, null)
  assert.equal(d!.origin, 'peer')
  assert.equal(d!.sender, '3f6b24cd0cbb6a4f73261f8c3618538c')
  assert.equal(d!.time, '2026-12-04T10:43:16+08:00')
  assert.equal(d!.messageId, 'e4eaed9e2fea5832b64c0bbaffc5908f')
  assert.equal(d!.targetSessionId, '21ef622542a5200808ec982db090c02d')
  assert.equal(d!.body.startsWith('共享发现变化'), true)
  assert.equal(d!.body.includes('<message'), false)
  assert.equal(d!.body.includes('</message>'), false)
})

test('text without a peer-delivery envelope stays verbatim', () => {
  assert.equal(parsePeerDelivery('普通汇报，没有包装。'), null)
  // `<message ` without origin= is somebody else's markup, not a delivery.
  assert.equal(parsePeerDelivery('<message from="x">\nhi\n</message>'), null)
  assert.equal(parsePeerDelivery('<message origin="peer"'), null)
})

test('a delivery the journal cut short still unwraps', () => {
  // zrcin truncates a long injected message before it reaches the journal, so
  // the recorded text can end mid-body with no closing tag. The envelope is
  // still parsed: the operator sees the pointer, not the raw prefix.
  const truncated = '<message origin="peer" time="2026-12-04T10:43:16+08:00" sender="3f6b24cd0cbb6a4f73261f8c3618538c" message_id="e4eaed9e2fea5832b64c0bbaffc5908f">\n[IOA source_session_id= target_session_id=21ef622542a5200808ec982db090c02d]\n共享发现变化：事实 f_ohowodz 的记录版本 v9（update）。…'
  const d = parsePeerDelivery(truncated)
  assert.notEqual(d, null)
  assert.equal(d!.sender, '3f6b24cd0cbb6a4f73261f8c3618538c')
  assert.equal(d!.body.startsWith('共享发现变化'), true)
  assert.equal(d!.body.includes('<message'), false)
})
