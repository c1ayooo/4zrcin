// 报告侧第一阶段（评分 / 复现包 / 过期明细）的渲染契约。脚手架照 vulns-ui：
// vite SSR 加载真实视图，mock api 后用 react-test-renderer 断言。
// - has_replay 为假（或缺省）的 ready 行不渲染「复现包」下载项；为真才渲染。
// - stale 徽标的悬停文字列出断言版本已变的结论（报告版本对账本版本）。
// - 评分输入失焦才保存：保存走 api.vulnSetVector，非法向量的原因上屏且输入
//   原样保留（不静默清空）。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { confirmYesPlugin } from './helpers/confirm-yes.ts'
import { installFormElementShim } from './helpers/dom.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let Reports: React.ComponentType
let Vulns: React.ComponentType
let api: any
const storage = new Map<string, string>()

function renderedText(node: any): string {
  if (typeof node === 'string') return node
  return ((node?.children ?? []) as any[]).map(renderedText).join('')
}

before(async () => {
  installFormElementShim()
  server = await createTestServer({
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [// VulnSheet 的「按证据补写」走 useConfirm：Radix Dialog 在测试 DOM shim
      // 下开不了 portal，确认框 stub 成 resolve(true)（helpers/confirm-yes.ts）。
      {
        ...confirmYesPlugin,
      },,
      {
      name: 'zrcin-test:inline-sheet',
      enforce: 'pre',
      transform(_, id) {
        if (!id.endsWith('/packages/ui/src/sheet.tsx')) return
        return `
          import { createElement } from 'react'
          export const Sheet = ({open, children}) => open ? children : null
          export const SheetTrigger = 'button'
          export const SheetClose = 'button'
          export const SheetContent = ({children}) => createElement('div', null, children)
          export const SheetHeader = 'header'
          export const SheetFooter = 'footer'
          export const SheetTitle = 'h2'
          export const SheetDescription = 'p'
        `
      },
    }],
  })
  Reports = (await server.ssrLoadModule('/src/views/Reports.tsx')).Reports
  Vulns = (await server.ssrLoadModule('/src/views/Vulns.tsx')).Vulns
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  // Radix Tabs 的挂载路径用到 rAF；node 测试进程里没有，给一个同步垫片。
  Object.defineProperty(globalThis, 'requestAnimationFrame', { configurable: true, value: (cb: (t: number) => void) => { cb(0); return 0 } })
  Object.defineProperty(globalThis, 'cancelAnimationFrame', { configurable: true, value: () => {} })
  const listeners = new Map<string, Set<() => void>>()
  const applyURL = (url: string) => {
    const next = new URL(url, 'http://console.test')
    window.location.pathname = next.pathname
    window.location.search = next.search
    window.location.hash = next.hash
  }
  Object.defineProperty(globalThis, 'window', { configurable: true, value: {
    location: { pathname: '/p/fixture/', search: '', hash: '', origin: 'http://console.test' },
    history: { pushState(_s: unknown, _t: string, url: string) { applyURL(url) }, replaceState(_s: unknown, _t: string, url: string) { applyURL(url) } },
    sessionStorage: { getItem: (key: string) => storage.get(key) ?? null, setItem: (key: string, value: string) => storage.set(key, value) },
    setTimeout, clearTimeout, setInterval, clearInterval,
    addEventListener(type: string, fn: () => void) {
      const set = listeners.get(type) ?? new Set<() => void>()
      set.add(fn)
      listeners.set(type, set)
    },
    removeEventListener(type: string, fn: () => void) { listeners.get(type)?.delete(fn) },
    dispatchEvent(event: { type: string }) { for (const fn of listeners.get(event.type) ?? []) fn(); return true },
  }})
  Object.defineProperty(globalThis, 'document', { configurable: true, value: {
    visibilityState: 'visible', addEventListener() {}, removeEventListener() {},
  }})
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
  storage.clear()
  window.location.search = ''
})

after(async () => {
  const descriptor = Object.getOwnPropertyDescriptor(globalThis, 'window')
  if (descriptor && 'configurable' in descriptor) {
    Object.defineProperty(globalThis, 'window', { configurable: true, value: undefined })
    Reflect.deleteProperty(globalThis, 'window')
  }
  await server.close()
})

const replayRow = {
  id: 'rp_replay', status: 'ready', created_at: '2026-12-09T00:00:00Z',
  source_digest: 'd1', findings: 1, has_replay: true,
}
const plainRow = {
  id: 'rp_plain', status: 'ready', created_at: '2026-12-09T00:00:00Z',
  source_digest: 'd1', findings: 1,
}
const staleRow = {
  id: 'rp_stale', status: 'stale', created_at: '2026-12-09T00:00:00Z',
  source_digest: 'd0', findings: 2,
  changed_facts: [
    { fact: 'f_1', title: '越权读订单', report_version: 1, ledger_version: 2 },
    { fact: 'f_2', title: '弱口令', report_version: 1, removed: true },
  ],
}

test('复现包下载项只在 has_replay 为真的行出现', async () => {
  api.reports = async () => [replayRow, plainRow]
  api.reportPrecheck = async () => ({})
  api.runs = async () => []
  await act(async () => { renderer = create(React.createElement(Reports)) })

  const hrefs: string[] = []
  for (const node of renderer!.root.findAllByType('a')) hrefs.push(node.props.href ?? '')
  const replayHrefs = hrefs.filter((h) => h.includes('/replay.zip'))
  assert.equal(replayHrefs.length, 1, `只有 has_replay 的行给复现包链接，得到 ${hrefs.join(' | ')}`)
  assert.ok(replayHrefs[0].includes('rp_replay'), '链接指向 has_replay 那一行')
})

test('stale 行状态只留一处：状态灯即唯一呈现，悬停列出断言版本已变的结论', async () => {
  api.reports = async () => [staleRow]
  api.reportPrecheck = async () => ({})
  api.runs = async () => []
  await act(async () => { renderer = create(React.createElement(Reports)) })

  const text = JSON.stringify(renderer!.toJSON())
  assert.ok(!text.includes('账本变更后过期'), '左侧的过期徽标删除，状态只剩右侧一处')
  const titled = renderer!.root.findAllByType('span').filter(
    (node) => typeof node.props.title === 'string' && node.props.title.includes('越权读订单：报告 v1 / 账本 v2'),
  )
  assert.equal(titled.length, 1, '状态灯的悬停逐条列出变版本的事实')
  assert.ok(renderedText(titled[0]).includes('已过期'), '状态灯文字是唯一的过期呈现')
  assert.ok(titled[0].props.title.includes('弱口令：账本中已不存在'), '不在账本的事实写账本中已不存在，不用 0 占位')
})

const vectorEntry = {
  id: 'gv_1', project_id: 'p_1', source_id: 'f_1', title: '越权读订单',
  created_at: '2026-12-09T00:00:00Z', updated_at: '2026-12-09T00:00:00Z',
}

test('评分：失焦保存走 vulnSetVector，非法向量的原因上屏且输入保留', async () => {
  const calls: Array<{ id: string; vector: string }> = []
  api.vulns = async () => ({ vulns: [vectorEntry], total: 1, matched: 1 })
  api.vulnSetVector = async (id: string, vector: string) => {
    calls.push({ id, vector })
    throw new Error('CVSS 向量无效：度量值非法')
  }
  window.location.search = '?vuln=gv_1'
  await act(async () => { renderer = create(React.createElement(Vulns)) })

  // 评分点开才编辑（vuln-profile 折叠契约）：先展开评分卡。
  const scoreToggle = renderer!.root.findAllByType('button').find((n) => renderedText(n).includes('评分'))
  assert.ok(scoreToggle, '评分卡默认折叠，有展开入口')
  await act(async () => { scoreToggle.props.onClick({}) })
  const input = renderer!.root.findAllByType('input').find((node) => node.props['aria-label'] === 'CVSS 向量')
  assert.ok(input, '展开后有 CVSS 向量输入框')
  await act(async () => { input.props.onChange({ target: { value: 'CVSS:4.0/AV:x' } }) })
  await act(async () => { input.props.onBlur() })

  assert.deepEqual(calls, [{ id: 'gv_1', vector: 'CVSS:4.0/AV:x' }], '失焦保存调用 vulnSetVector')
  const text = JSON.stringify(renderer!.toJSON())
  assert.ok(text.includes('CVSS 向量无效：度量值非法'), '错误原因上屏')
  assert.ok(text.includes('CVSS:4.0/AV:x'), '非法输入原样保留，不静默清空')
})

let FactClaimDetail: React.ComponentType<any>

// report-S5：报告结论明细按来源事实 id 读侧 join 漏洞库的评分三件套——
// 与漏洞库条目详情同一套渲染（分数 .zrcin-nums mono、等级 Badge），只显示、
// 不进 findings.json 与报告模板。报告详情打开时按项目取一次列表。
const cvssReport = {
  id: 'rp_cvss', status: 'ready', created_at: '2026-12-09T00:00:00Z',
  source_digest: 'd1', findings: 2,
}
const cvssEntry = {
  id: 'gv_1', project_id: 'fixture', source_id: 'f_1', title: '越权读订单',
  cvss_vector: 'CVSS:4.0/AV:N/AC:L', cvss_score: 8.7, cvss_rating: 'high',
  created_at: '2026-12-09T00:00:00Z', updated_at: '2026-12-09T00:00:00Z',
}

function mockReadyReport(findings: unknown[]) {
  api.reports = async () => [cvssReport]
  api.reportPrecheck = async () => ({})
  api.runs = async () => []
  api.reportFileText = async () => '# 报告\n正文'
  api.reportFindings = async () => findings
}

async function openReportDetail(): Promise<string> {
  window.location.search = '?report=rp_cvss'
  await act(async () => { renderer = create(React.createElement(Reports)) })
  await act(async () => {}) // 明细与漏洞库的嵌套加载
  await act(async () => {})
  return JSON.stringify(renderer!.toJSON())
}

test('报告结论按来源事实显示漏洞库的分数与等级，按项目取一次列表', async () => {
  const vulnCalls: Array<Record<string, unknown>> = []
  api.vulns = async (params: Record<string, unknown>) => {
    vulnCalls.push(params)
    return { vulns: [cvssEntry], total: 1, matched: 1 }
  }
  mockReadyReport([
    { fact: 'f_1', title: '越权读订单', description: '越权描述', reproduction: '越权复现', evidence: [], fact_claim_version: 2 },
    { fact: 'f_9', title: '没有入库的结论', description: '另一条', reproduction: '复现', evidence: [] },
  ])
  const text = await openReportDetail()

  assert.ok(text.includes('8.7'), '结论标题行显示与漏洞库同一份分数')
  assert.ok(text.includes('高危'), '等级徽标用现有 severityLabel 文案')
  assert.ok(text.includes('越权描述'), '结论明细本身照常渲染')
  assert.deepEqual(vulnCalls, [{ project: 'fixture', limit: 200 }], '按本项目取一次漏洞库列表')
})

test('无向量或账本无对应条目的结论不显示评分', async () => {
  api.vulns = async () => ({
    vulns: [{ id: 'gv_2', project_id: 'fixture', source_id: 'f_1', title: '越权读订单', created_at: '2026-12-09T00:00:00Z', updated_at: '2026-12-09T00:00:00Z' }],
    total: 1, matched: 1,
  })
  mockReadyReport([
    { fact: 'f_1', title: '条目无向量', description: 'd', reproduction: 'r', evidence: [] },
    { fact: 'f_9', title: '条目不在库', description: 'd', reproduction: 'r', evidence: [] },
  ])
  const text = await openReportDetail()

  // 只断言评分两件套（分数与等级文案）不出现。
  for (const gone of ['8.7', '高危', '中危', '低危']) {
    assert.ok(!text.includes(gone), `无评分时不显示 ${gone}`)
  }
  assert.ok(text.includes('条目无向量'), '结论明细照常渲染，没有占位')
})

test('漏洞库读取失败时结论明细照常渲染、无评分、无新横幅', async () => {
  api.vulns = async () => { throw new Error('漏洞库读取失败') }
  mockReadyReport([
    { fact: 'f_1', title: '越权读订单', description: '越权描述', reproduction: '越权复现', evidence: [] },
  ])
  const text = await openReportDetail()

  assert.ok(text.includes('越权描述'), '结论明细照常渲染')
  assert.ok(!text.includes('高危') && !text.includes('8.7'), '读取失败只是不显示评分')
  assert.ok(!text.includes('漏洞库读取失败'), '错误不弹新横幅')
})

test('地址里没有项目时不取漏洞库列表：project 缺省的查询是整库，不拿别的项目的条目顶替', async () => {
  // 复现：projectID() 在项目壳之外返回空串，旧写法把它收窄成 undefined 发出去，
  // 服务端按无项目过滤整库——同 id 的条目可能来自别的项目。
  const vulnCalls: Array<Record<string, unknown>> = []
  api.vulns = async (params: Record<string, unknown>) => {
    vulnCalls.push(params)
    return { vulns: [cvssEntry], total: 1, matched: 1 }
  }
  mockReadyReport([
    { fact: 'f_1', title: '越权读订单', description: '越权描述', reproduction: '越权复现', evidence: [] },
  ])
  window.location.pathname = '/console/'
  try {
    const text = await openReportDetail()
    assert.equal(vulnCalls.length, 0, '没有项目就不发漏洞库请求')
    assert.ok(text.includes('越权描述'), '结论明细照常渲染')
    assert.ok(!text.includes('8.7'), '没有项目范围就没有评分')
  } finally {
    window.location.pathname = '/p/fixture/'
  }
})

test('复核记录的引用核验：逐条渲染与 Badge 映射，matched 行尾可开证据原文', async () => {
  FactClaimDetail = (await server.ssrLoadModule('/src/components/FactClaimDetail.tsx')).FactClaimDetail
  const fact = {
    id: 'f_1', kind: 'vuln', title: '越权', claim_version: 2, declaration_id: 'd1',
    observed_at: '2026-12-09T00:00:00Z',
  }
  const reviews = [{
    id: 'rv_1', fact_id: 'f_1', verdict: 'pass', created_at: '2026-12-09T00:00:00Z',
    claim_version: 2,
    quote_check: {
      matched: 1, unmatched: 1, not_checked: 1,
      items: [
        { quote: 'admin visible', verdict: 'matched', evidence_id: 'ev_9', start: 15, end: 27 },
        { quote: 'curl http://nowhere.example/none', verdict: 'unmatched' },
        { quote: 'curl', verdict: 'not_checked' },
      ],
    },
  }]
  let previewed: string | undefined
  await act(async () => {
    renderer = create(React.createElement(FactClaimDetail, {
      fact, reviews, onPreviewEvidenceByID: (id: string) => { previewed = id },
    }))
  })
  const text = JSON.stringify(renderer!.toJSON())
  assert.ok(text.includes('admin visible'), '命中的引用原文渲染')
  for (const label of ['匹配', '未匹配', '未核验']) {
    assert.ok(text.includes(label), `结论 Badge：${label}`)
  }
  const openButtons = renderer!.root.findAllByType('button').filter(
    (node) => node.props.title === '打开命中的证据原文',
  )
  assert.equal(openButtons.length, 1, '只有命中行有证据原文入口')
  await act(async () => { openButtons[0].props.onClick() })
  assert.equal(previewed, 'ev_9', '入口按 evidence_id 打开预览')
})

test('没有 quote_check 的旧复核记录不渲染引用区', async () => {
  const fact = { id: 'f_1', kind: 'vuln', title: '越权', claim_version: 1 }
  const reviews = [{
    id: 'rv_old', fact_id: 'f_1', verdict: 'pass', created_at: '2026-12-01T00:00:00Z',
    claim_version: 1,
  }]
  await act(async () => {
    renderer = create(React.createElement(FactClaimDetail, { fact, reviews }))
  })
  const text = JSON.stringify(renderer!.toJSON())
  assert.ok(!text.includes('引用核验'), '旧记录不出现引用核验区')
  assert.ok(text.includes('没有核验记录') === false, '核验记录本身照常渲染')
})

test('报告页校验收成一句，点开落到校验页签：引用核验文案与未匹配原文都在', async () => {
  api.reports = async () => [{
    id: 'rp_quotes', status: 'ready', created_at: '2026-12-09T00:00:00Z',
    source_digest: 'd1', findings: 1,
    checks: [
      { rule: 'findings_json', ok: true },
      {
        rule: 'evidence_quotes', ok: true,
        detail: '引用核验：2 段，1 段未在证据中定位；比对的是报告内证据副本；未匹配：curl http://nowhere.example/none',
        quotes_total: 2, quotes_unmatched: 1,
      },
    ],
  }]
  api.reportPrecheck = async () => ({})
  api.runs = async () => []
  await act(async () => { renderer = create(React.createElement(Reports)) })

  // 列表上是一句收成：数字来自结构化字段，有未定位段落时追加一句；规则名不上列表。
  const sentence = renderer!.root.findAllByType('button').find((node) => renderedText(node).includes('校验 2 项全过'))
  assert.ok(sentence, '校验收成一句')
  assert.ok(renderedText(sentence!).includes('引用核验 2 段 1 未定位'), '追加未定位句，数字来自结构化字段')
  const listText = JSON.stringify(renderer!.toJSON())
  assert.ok(!listText.includes('evidence_quotes'), '内部规则名不平铺在列表上')

  // 点这句直接落到校验页签：detail 原文可见（含未匹配引用），不再依赖悬停。
  await act(async () => { sentence!.props.onClick() })
  await act(async () => {})
  const tabs = renderer!.root.findAll((node) => node.props?.role === 'tab')
  assert.ok(tabs.some((node) => renderedText(node).includes('校验明细')), '预览有校验明细页签')
  const text = JSON.stringify(renderer!.toJSON())
  assert.ok(text.includes('引用核验：2 段，1 段未在证据中定位'), 'detail 原文可见')
  assert.ok(text.includes('curl http://nowhere.example/none'), '未匹配引用原文可见')
})

test('复测按钮与状态徽标：进行中禁用且徽标注状态，点击触发回调', async () => {
  FactClaimDetail = (await server.ssrLoadModule('/src/components/FactClaimDetail.tsx')).FactClaimDetail
  const fact = { id: 'f_1', kind: 'vuln', title: '越权', claim_version: 3 }

  // 进行中：徽标「复测中」，按钮禁用。
  let renderer2 = create(React.createElement(FactClaimDetail, {
    fact,
    retest: { id: 'rt_1', fact_id: 'f_1', assertion_version: 3, status: 'in_progress', started_at: '2026-12-09T00:00:00Z' },
    onRetest: () => {},
  }))
  let text = JSON.stringify(renderer2.toJSON())
  assert.ok(text.includes('复测中'), '进行中徽标')
  const disabled = renderer2.root.findAllByType('button').find((node) => renderedText(node).includes('发起复测'))
  assert.ok(disabled?.props.disabled, '进行中按钮禁用')
  await act(async () => { renderer2.unmount() })

  // 已有结论：徽标「仍可复现」（danger 语义），按钮可点并触发回调。
  let fired = false
  renderer2 = create(React.createElement(FactClaimDetail, {
    fact,
    retest: {
      id: 'rt_2', fact_id: 'f_1', assertion_version: 3, status: 'reproduced',
      started_at: '2026-12-09T00:00:00Z', finished_at: '2026-12-09T00:01:00Z', assertion_changed: true,
    },
    retestBusy: false,
    onRetest: () => { fired = true },
  }))
  text = JSON.stringify(renderer2.toJSON())
  assert.ok(text.includes('仍可复现'), '结论徽标')
  assert.ok(text.includes('断言已变'), '悬停提示断言变化')
  const enabled = renderer2.root.findAllByType('button').find((node) => renderedText(node).includes('发起复测'))
  assert.ok(enabled && !enabled.props.disabled, '出结论后按钮可点')
  await act(async () => { enabled!.props.onClick() })
  assert.ok(fired, '点击触发 onRetest')
})

test('没有复测过的事实只显示发起按钮', async () => {
  FactClaimDetail = (await server.ssrLoadModule('/src/components/FactClaimDetail.tsx')).FactClaimDetail
  const fact = { id: 'f_1', kind: 'vuln', title: '越权', claim_version: 1 }
  await act(async () => {
    renderer = create(React.createElement(FactClaimDetail, { fact, onRetest: () => {} }))
  })
  const text = JSON.stringify(renderer!.toJSON())
  assert.ok(text.includes('发起复测'), '按钮渲染')
  for (const gone of ['复测中', '仍可复现', '已修复', '无法确认']) {
    assert.ok(!text.includes(gone), `没有复测行时不显示 ${gone}`)
  }
})

test('发起复测被拒（409）有错误处理：startRetest 捕获并把原因写进面板 note', () => {
  const panel = readFileSync(
    fileURLToPath(new URL('../src/components/graph/GraphNodePanel.tsx', import.meta.url)),
    'utf8',
  )
  // 防的失败：startRetest 只有 try/finally 时，409 是 unhandled rejection，
  // 操作员看不到「项目暂停」「复核/复测互斥」的原因，只发现按钮没反应。
  assert.match(panel, /startRetest[\s\S]{0,400}catch \(e\) \{[\s\S]{0,260}setNote\(/)
  assert.match(panel, /e instanceof ApiError \? e\.message : String\(e\)/)
})
