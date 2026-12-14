// 两类等你回答的请求，在操作员点开的地方就能回答。
//
// 复现（2026-12-11）：意图等人工时，概览「等你操作」那一行点开的是会话页，
// redesign 后那里只有只读的过程视图，左栏还把这条意图归在「等待结果」里；
// 「已完成，继续」只在「访问与交接」页。commander请你决定时，那一行只有
// 「标记已处理」，发出去的是一句固定话，决定本身没有入口；点标题到访问页，
// 又被指回概览。项目因此挂了十个小时，操作员以为它停了或在空转。
import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { createTestServer } from './helpers/vite.ts'

const root = fileURLToPath(new URL('..', import.meta.url))
let server: Awaited<ReturnType<typeof createTestServer>>
let model: { groupOfIntent: (intent: unknown) => string; groupGroups: (groups: unknown[]) => Record<string, unknown[]>; GROUP_LABEL: Record<string, string> }
let OperatorWaitCard: React.ComponentType<any>
let answer: { AuthorizationAnswer: React.ComponentType<any>; resolutionOf: (text: string) => string }

const read = (rel: string) => readFile(fileURLToPath(new URL(`../src/${rel}`, import.meta.url)), 'utf8')

before(async () => {
  server = await createTestServer({ root })
  model = await server.ssrLoadModule('/src/console/model.ts')
  OperatorWaitCard = (await server.ssrLoadModule('/src/components/OperatorWaitCard.tsx')).OperatorWaitCard
  answer = await server.ssrLoadModule('/src/components/AuthorizationAnswer.tsx')
})

after(async () => {
  await server?.close()
})

test('等你操作：等人工的意图单独成组，其余等待仍是等待结果', () => {
  const base = { id: 'in_1', title: '只读接口面枚举', created_at: '2026-12-11T00:56:48+08:00' }
  const waitingOperator = { ...base, status: 'waiting', wait: { operator: { id: 'op_1', request: '请核对后收口' } } }
  assert.equal(model.groupOfIntent(waitingOperator), 'operator')
  assert.equal(model.GROUP_LABEL.operator, '等你操作')
  // 边界：回执已交的等待、等子意图的等待，都不进这一组。
  assert.equal(
    model.groupOfIntent({ ...waitingOperator, wait: { operator: { id: 'op_1', request: 'x', completed_at: '2026-12-11T01:00:00+08:00' } } }),
    'waiting',
  )
  assert.equal(model.groupOfIntent({ ...base, status: 'waiting', wait: { children: ['in_2'] } }), 'waiting')
  assert.equal(model.groupOfIntent({ ...base, status: 'waiting' }), 'waiting')
})

test('等你操作：卡片带请求原文和两个答案，不假设请求是扫码登录', () => {
  const html = renderToStaticMarkup(
    React.createElement(OperatorWaitCard, {
      item: {
        intent_id: 'in_1',
        title: '只读接口面枚举',
        status: 'waiting',
        request: { id: 'op_1', request: '只读验证与证据登记已就绪，请核对后收口。' },
      },
      onComplete() {},
    }),
  )
  assert.match(html, /请核对后收口/)
  assert.match(html, /已完成，继续/)
  assert.match(html, /无法完成 \/ 跳过/)
  assert.doesNotMatch(html, /准备登录浏览器/, '不挂浏览器入口：这张卡不假设请求是扫码登录')
  assert.doesNotMatch(html, /已扫码/, '占位文案不假设是扫码')
})

test('commander提问：写下的决定原样提交，留空才只标记已处理', () => {
  assert.equal(answer.resolutionOf('  选 ①：按现有证据收口  '), '选 ①：按现有证据收口')
  assert.equal(answer.resolutionOf('   '), '操作员已处理')
  const html = renderToStaticMarkup(React.createElement(answer.AuthorizationAnswer, { request: { id: 'or_1' } }))
  assert.match(html, /aria-label="处理说明"/)
  assert.match(html, /提交处理/)
})

test('三处接线：会话页、收件箱、访问页都通到回答', async () => {
  const session = await read('console/ConsoleView.tsx')
  assert.match(session, /operatorWaitOf\(selectedIntent\)/, '会话页按意图的等待条件挂卡片')
  assert.match(session, /<OperatorWaitCard/, '会话页渲染共用的等你操作卡')

  const inbox = await read('components/OperatorInboxCard.tsx')
  assert.doesNotMatch(inbox, /resolveOperatorRequest\(id, '操作员已处理'\)/, '不再只有一句固定话')
  assert.match(inbox, /<AuthorizationAnswer\s+inline\s+request=\{req\}/, 'commander提问那一行能写回答')

  const access = await read('views/Access.tsx')
  assert.doesNotMatch(access, /去概览收件箱处理/, '访问页不再把人指回概览')
  assert.match(access, /<AuthorizationAnswer request=\{focusedRequest\}/, '授权请求记录页直接回答')
  assert.match(access, /<OperatorWaitCard/, '人工操作请求用共用的卡片')
})
