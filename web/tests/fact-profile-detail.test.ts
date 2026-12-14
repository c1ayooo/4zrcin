// 事实详情里的写稿剖面：图谱右侧事实面板（GraphNodePanel）对带 profile 的
// vuln 事实渲染十段剖面（VulnProfileSections，与漏洞库详情共用同一套呈现），
// 只渲染有内容的段；定级依据（severity_note）与等级同段出现；步骤证据引用
// 是账本证据 id，命中详情原件清单的可以点开预览，不中的照录。
// 非 vuln 事实、没有 profile 的事实：一个剖面标题都不出现——「还没写」不是
// 「没有危害」，更不摆十个空标题。
//
// 脚手架照 graph-fact-doc.test.ts：vite SSR 加载真实面板，mock api 后用
// react-test-renderer 断言。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let NodePanel: React.ComponentType<any>
let api: any
let renderer: ReactTestRenderer | undefined
const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const originalDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  NodePanel = (await server.ssrLoadModule('/src/components/graph/GraphNodePanel.tsx')).GraphNodePanel
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  // The panel's neighbours: nothing here is about them, they just must not fetch.
  api.facts = async () => []
  api.children = async () => []
  api.intentUsage = async () => null
  api.intentReadiness = async () => null
  api.factRetests = async () => []
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: { location: { pathname: '/p/fixture/', search: '', hash: '' }, setInterval, clearInterval },
  })
  Object.defineProperty(globalThis, 'document', {
    configurable: true,
    value: {
      visibilityState: 'visible',
      addEventListener() {},
      removeEventListener() {},
      getElementById() {
        return null
      },
    },
  })
})

after(async () => {
  if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  if (originalDocument) Object.defineProperty(globalThis, 'document', originalDocument)
  else Reflect.deleteProperty(globalThis, 'document')
  await server?.close()
})

afterEach(async () => {
  await act(async () => {
    renderer?.unmount()
    renderer = undefined
  })
})

const dock = { width: 360, min: 300, max: 760, resizing: false, onResizeStart() {}, onResizeKey() {} }

const panelProps = {
  facts: [],
  runs: [],
  dock,
  onSelectFact() {},
  onClose() {},
  onChanged() {},
}

function factRecord(id: string, over: Record<string, unknown> = {}) {
  return { id, title: `事实 ${id}`, kind: 'note', declared_confidence: 'observed', created_at: '', ...over }
}

/** A fact node as the graph builds it: the record, not the detail read. */
function factNode(id: string, over: Record<string, unknown> = {}) {
  return { id: `f:${id}`, type: 'fact', label: `事实 ${id}`, meta: { fact: factRecord(id, over) } }
}

function mountedJSON(): string {
  return JSON.stringify(renderer!.toJSON())
}

async function flush() {
  await act(async () => {
    await new Promise((resolve) => setImmediate(resolve))
    await new Promise((resolve) => setImmediate(resolve))
  })
}

async function renderPanel(node: any) {
  await act(async () => {
    renderer = create(React.createElement(NodePanel, { ...panelProps, node }))
  })
  await flush()
}

const EV_ID = 'e_7'

function detailOf(record: Record<string, unknown>, evidence: any[] = []) {
  return { fact: record, evidence, reviews: [] }
}

const FULL_PROFILE = {
  vuln_type: '越权访问（IDOR）',
  assets: ['10.0.0.5'],
  impact: '全库订单数据可被任意用户拉取。',
  steps: [
    { title: '普通用户读取他人订单', request: 'GET /api/orders?uid=2', result: 'HTTP/1.1 200 OK', evidence: [EV_ID, 'e_missing'] },
  ],
  harms: ['他人订单数据批量可读'],
  fixes: ['校验会话归属后再返回订单'],
}

test('带剖面的 vuln 事实在详情里按十段分节渲染，定级依据与等级同段', async () => {
  api.fact = async () => detailOf(factRecord('a', {
    kind: 'vuln',
    severity: 'high',
    severity_note: '未授权读取他人业务数据，实测成立。',
    profile: FULL_PROFILE,
  }), [{ id: EV_ID, uri: 'in_1/proof.html', name: 'proof.html' }])
  await renderPanel(factNode('a', { kind: 'vuln' }))
  const html = mountedJSON()
  for (const section of ['等级与依据', '类型', '影响资产', '复现步骤', '危害', '修复建议']) {
    assert.ok(html.includes(section), `section ${section} renders`)
  }
  // 定级依据原文与等级同段出现。
  assert.ok(html.includes('未授权读取他人业务数据，实测成立。'), 'severity_note renders beside the grade')
  // 只渲染有内容的段：这份剖面没有 urls 与 accounts，段就不出现。
  assert.equal(html.includes('测试账号与会话上下文'), false, 'an absent section renders as absent')
  // 步骤证据引用命中详情原件清单：给预览入口；不中的照录纯文本。
  assert.ok(html.includes('预览这份证据原件'), 'a resolvable citation offers the evidence preview')
  assert.ok(html.includes('e_missing'), 'an unresolvable citation is shown verbatim')
})

test('空槽位不冒充内容：只有复现步骤的剖面不摆等级与类型段', async () => {
  api.fact = async () => detailOf(factRecord('b', {
    kind: 'vuln',
    profile: { steps: [{ title: '复现请求', evidence: [] }] },
  }))
  await renderPanel(factNode('b', { kind: 'vuln' }))
  const html = mountedJSON()
  assert.ok(html.includes('复现步骤'), 'the step section renders')
  assert.equal(html.includes('等级与依据'), false, 'no grade, no grade section')
  assert.equal(html.includes('类型'), false, 'no vuln_type, no type section')
  assert.equal(html.includes('危害'), false, 'no harms, no harm section')
})

test('没有 profile 的 vuln 事实与非 vuln 事实都不渲染剖面标题', async () => {
  api.fact = async () => detailOf(factRecord('c', { kind: 'vuln' }))
  await renderPanel(factNode('c', { kind: 'vuln' }))
  assert.equal(mountedJSON().includes('复现步骤'), false, 'a profile-less fact offers no profile sections')

  api.fact = async () => detailOf(factRecord('d', {
    kind: 'note',
    profile: FULL_PROFILE,
  }))
  await renderPanel(factNode('d', { kind: 'note' }))
  assert.equal(mountedJSON().includes('复现步骤'), false, 'a non-vuln fact never renders the write-up profile')
})

test('剖面渲染不依赖图谱记录携带 profile（详情读取是唯一来源）', async () => {
  api.fact = async () => detailOf(factRecord('e', {
    kind: 'vuln',
    profile: FULL_PROFILE,
  }))
  // 图谱记录（node.meta.fact）没有 profile：轻量记录不该带着全文跑。
  await renderPanel(factNode('e', { kind: 'vuln' }))
  assert.ok(mountedJSON().includes('普通用户读取他人订单'), 'the profile comes from the detail read alone')
})
