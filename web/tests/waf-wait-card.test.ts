// WAF 停驻在等人工卡上的样子：控制面登记的等待（kind waf）出 WAF 徽标，按钮
// 写明「风险已解除」；执行者自己的人工请求保持原样。
import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let OperatorWaitCard: React.ComponentType<any>

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  OperatorWaitCard = (await server.ssrLoadModule('/src/components/OperatorWaitCard.tsx')).OperatorWaitCard
})
after(async () => { await server?.close() })

const htmlOf = (request: Record<string, unknown>) => renderToStaticMarkup(
  React.createElement(OperatorWaitCard, {
    item: { intent_id: 'in_1', title: '枚举只读接口面', status: 'waiting', request },
    onComplete() {},
  }),
)

test('a WAF stop shows its reason as the badge and asks for the one answer it has', () => {
  for (const [reason, label] of [['blocked', 'WAF 封禁'], ['challenge', 'WAF 挑战'], ['rate_limited', 'WAF 限流']]) {
    const html = htmlOf({ id: 'op_1', kind: 'waf', reason, request: 'WAF 封禁：已确认目标 example.test 的防护阻断了这次访问。' })
    assert.match(html, new RegExp(label), `${reason} must read ${label}`)
    assert.match(html, /风险已解除，继续派发/)
    assert.doesNotMatch(html, /等你操作/, 'a WAF stop is not a generic ask')
    assert.doesNotMatch(html, /已完成，继续/)
  }
})

test('an executor human request keeps its own wording', () => {
  const html = htmlOf({ id: 'op_1', request: '请核对后收口。' })
  assert.match(html, /等你操作/)
  assert.match(html, /已完成，继续/)
  assert.doesNotMatch(html, /风险已解除/)
  assert.doesNotMatch(html, /WAF/)
})
