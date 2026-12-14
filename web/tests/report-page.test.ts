// 报告页重做（列表 + 预览）的渲染契约。脚手架照 report-stage1：
// vite SSR 加载真实视图，mock api 后用 react-test-renderer 断言。
// - 列表行标题用 Meta.Title（旧报告按项目名与生成日期拼显示标题），rp_ 编号降为小字。
// - 等级计数带色点按 SeverityCounts 分开；缺字段只显示总条数。
// - 状态只留一处：stale 只有一个「已过期」状态灯，悬停带变更明细。
// - 校验收成一句，点击打开预览并落在校验明细页签。
// - 页头没有「预检」面板：可入报告计数在页头，明细在浮层里。
// - 预览按十段渲染（ vuln 键），步骤卡与证据可点开 EvidencePreview；
//   旧报告（无 vuln 键）按四项渲染，不摆十段空节。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { installFormElementShim } from './helpers/dom.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let Reports: React.ComponentType<any>
let ProjectChromeContext: React.Context<any>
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
    plugins: [
      // Radix 的 Sheet/Popover 在测试 DOM shim 下开不了 portal：按仓库测试惯例
      // stub 成原生元素（Popover 直渲染内容，触发器自己可点）；EvidencePreview
      // 换成只回显 contentURL 的桩，证据预览的断言落在打开动作与地址上。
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
      },
      {
        name: 'zrcin-test:inline-popover',
        enforce: 'pre',
        transform(_, id) {
          if (!id.endsWith('/packages/ui/src/popover.tsx')) return
          return `
            import { createElement } from 'react'
            export const Popover = ({ children }) => createElement('div', null, children)
            export const PopoverTrigger = ({ children }) => children
            export const PopoverClose = 'button'
            export const PopoverContent = ({ children }) => createElement('div', { 'data-testid': 'popover-content' }, children)
          `
        },
      },
      {
        name: 'zrcin-test:stub-evidence-preview',
        enforce: 'pre',
        transform(_, id) {
          if (!id.endsWith('/src/components/EvidencePreview.tsx')) return
          return `
            import { createElement } from 'react'
            export const EvidencePreview = ({ file }) =>
              file ? createElement('div', { 'data-testid': 'evidence-preview' }, file.contentURL) : null
          `
        },
      },
    ],
  })
  Reports = (await server.ssrLoadModule('/src/views/Reports.tsx')).Reports
  ProjectChromeContext = (await server.ssrLoadModule('/src/components/Page.tsx')).ProjectChromeContext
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

function mockPage(reports: unknown[]) {
  api.reports = async () => reports
  api.reportPrecheck = async () => ({ reportable: 4, running: false })
  api.runs = async () => []
  api.reportSettings = async () => ({ auto_report: false })
  api.setReportSettings = async (on: boolean) => ({ auto_report: on })
}

async function openPreview(): Promise<string> {
  await act(async () => {}) // findings 等嵌套加载
  await act(async () => {})
  return renderedText(renderer!.toJSON())
}

// ---- 列表 ----

test('列表行标题用 Meta.Title，rp_ 编号降为行内小字', async () => {
  mockPage([
    { id: 'rp_titled', status: 'ready', created_at: '2026-12-08T10:00:00Z', source_digest: 'd1', findings: 4, title: '华润 渗透测试报告（2026-12-08）' },
  ])
  await act(async () => { renderer = create(React.createElement(Reports)) })

  const opener = renderer!.root.findAllByType('button').find((n) => renderedText(n).includes('华润 渗透测试报告（2026-12-08）'))
  assert.ok(opener, '标题是行上打开预览的入口')
  assert.equal(opener.props['aria-expanded'], false, '行标题按钮带展开语义')
  const idButton = renderer!.root.findAllByType('button').find((n) => renderedText(n) === 'rp_titled')
  assert.ok(!idButton, 'rp_ 编号不再是行上的可点标题')
  assert.ok(renderedText(renderer!.toJSON()).includes('rp_titled'), '编号仍以小字可见')
})

test('旧报告没有标题时按项目名与生成日期在界面拼显示标题', async () => {
  const row = { id: 'rp_old', status: 'ready', created_at: '2026-12-08T10:00:00Z', source_digest: 'd1', findings: 1 }
  mockPage([row])

  // 项目名与页头眉题同源（ProjectChromeContext），不另发请求也不走 props。
  const chrome = (name: string | undefined) =>
    React.createElement(ProjectChromeContext.Provider, { value: { projectName: name } }, React.createElement(Reports))
  await act(async () => { renderer = create(chrome('华润')) })
  const withName = renderer!.root.findAllByType('button').find((n) => renderedText(n).includes('华润 渗透测试报告（2026-12-08）'))
  assert.ok(withName, `有项目名时拼出「项目名 渗透测试报告（日期）」，得到 ${renderedText(renderer!.toJSON()).slice(0, 400)}`)

  await act(async () => { renderer!.update(chrome(undefined)) })
  const withoutName = renderer!.root.findAllByType('button').find((n) => renderedText(n).includes('渗透测试报告（2026-12-08）'))
  assert.ok(withoutName, '没有项目名时只带日期，不猜名字')
})

test('等级计数带色点按 SeverityCounts 分开，缺字段只显示总条数', async () => {
  mockPage([
    { id: 'rp_counts', status: 'ready', created_at: '2026-12-08T10:00:00Z', source_digest: 'd1', findings: 4, severity_counts: { high: 2, medium: 1, low: 1 } },
    { id: 'rp_legacy', status: 'ready', created_at: '2026-12-08T10:00:00Z', source_digest: 'd1', findings: 4 },
  ])
  await act(async () => { renderer = create(React.createElement(Reports)) })

  const text = renderedText(renderer!.toJSON())
  assert.ok(text.includes('高危 2'), `高危 2 应出现在行上：${text.includes('高危 2')}`)
  assert.ok(text.includes('中危 1'), '中危 1 应出现在行上')
  assert.ok(text.includes('低危 1'), '低危 1 应出现在行上')
  assert.ok(text.includes('4 条结论'), '总条数仍在')
  // 色点用 format.ts 既有的 severityDot 色系，不引入新颜色。
  const dots = renderer!.root.findAll((n) => typeof n.type === 'string' && typeof n.props.className === 'string' && n.props.className.includes('bg-caution'))
  assert.ok(dots.length >= 1, '高危色点用 severityDot 的 caution 色')
})

test('缺 SeverityCounts 的旧报告不显示等级计数', async () => {
  mockPage([
    { id: 'rp_legacy', status: 'ready', created_at: '2026-12-08T10:00:00Z', source_digest: 'd1', findings: 4 },
  ])
  await act(async () => { renderer = create(React.createElement(Reports)) })

  const text = renderedText(renderer!.toJSON())
  assert.ok(!text.includes('高危') && !text.includes('中危'), '没有计数就不摆等级，不造零')
  assert.ok(text.includes('4 条结论'), '只显示总条数')
})

test('状态只留一处：stale 行只有一个「已过期」，悬停列出变更明细', async () => {
  mockPage([
    {
      id: 'rp_stale', status: 'stale', created_at: '2026-12-08T10:00:00Z', source_digest: 'd0', findings: 2,
      changed_facts: [
        { fact: 'f_1', title: '越权读订单', report_version: 1, ledger_version: 2 },
        { fact: 'f_2', title: '弱口令', report_version: 1, removed: true },
      ],
    },
  ])
  await act(async () => { renderer = create(React.createElement(Reports)) })

  const text = renderedText(renderer!.toJSON())
  assert.ok(!text.includes('账本变更后过期'), '左侧的过期徽标删除，状态只剩右侧一处')
  const titled = renderer!.root.findAllByType('span').filter((n) => typeof n.props.title === 'string' && n.props.title.includes('越权读订单：报告 v1 / 账本 v2'))
  assert.equal(titled.length, 1, '悬停文字逐条列出断言版本已变的结论')
  assert.ok(renderedText(titled[0]).includes('已过期'), '状态灯即唯一状态呈现')
  assert.ok(titled[0].props.title.includes('弱口令：账本中已不存在'), '不在账本的事实写账本中已不存在')
})

test('校验收成一句：全过与未过，未定位引用追加在句尾', async () => {
  mockPage([
    {
      id: 'rp_pass', status: 'ready', created_at: '2026-12-08T10:00:00Z', source_digest: 'd1', findings: 1,
      checks: [
        { rule: 'findings_json', ok: true },
        { rule: 'fact_exists', ok: true },
        { rule: 'finding_claim_versions', ok: true },
        { rule: 'evidence_inside', ok: true },
        { rule: 'steps_consistent', ok: true, steps_total: 1 },
        { rule: 'counts_consistent', ok: true },
        { rule: 'evidence_quotes', ok: true, quotes_total: 2, quotes_unmatched: 1 },
      ],
    },
    {
      id: 'rp_fail', status: 'incomplete', created_at: '2026-12-08T10:00:00Z', source_digest: 'd1', findings: 1,
      checks: [
        { rule: 'findings_json', ok: true },
        { rule: 'evidence_inside', ok: false, detail: 'f_1 证据不存在 evidence/gone.txt' },
      ],
    },
  ])
  await act(async () => { renderer = create(React.createElement(Reports)) })

  const text = renderedText(renderer!.toJSON())
  assert.ok(text.includes('校验 7 项全过'), `收成一句：${text.match(/校验[^"]*/)?.[0]}`)
  assert.ok(text.includes('引用核验 2 段 1 未定位'), '有未定位段落时追加一句，数字来自结构化字段')
  assert.ok(text.includes('1 项未过'), '未过的按句显示')
  assert.ok(!text.includes('finding_claim_versions'), '内部规则名不平铺在列表上')
  assert.ok(!text.includes('evidence_quotes'), '内部规则名不平铺在列表上')

  const failButton = renderer!.root.findAllByType('button').find((n) => renderedText(n).includes('1 项未过'))
  assert.ok(failButton, '校验一句可点')
  assert.ok(String(failButton!.props.className).includes('text-destructive'), '未过的一句用判负色')
})

test('点校验一句打开预览并直接落在校验明细页签，未过的排前面', async () => {
  mockPage([
    {
      id: 'rp_fail', status: 'incomplete', created_at: '2026-12-08T10:00:00Z', source_digest: 'd1', findings: 1,
      checks: [
        { rule: 'findings_json', ok: true },
        { rule: 'fact_exists', ok: true },
        { rule: 'evidence_inside', ok: false, detail: 'f_1 证据不存在 evidence/gone.txt' },
        { rule: 'evidence_quotes', ok: true, quotes_total: 1, quotes_unmatched: 0 },
      ],
    },
  ])
  await act(async () => { renderer = create(React.createElement(Reports)) })

  const failButton = renderer!.root.findAllByType('button').find((n) => renderedText(n).includes('1 项未过'))!
  await act(async () => { failButton.props.onClick() })
  await act(async () => {})

  const tabs = renderer!.root.findAll((n) => n.props?.role === 'tab')
  assert.ok(tabs.length >= 2, '预览有两个页签')
  const checksTab = tabs.find((n) => renderedText(n).includes('校验明细'))!
  assert.equal(checksTab.props['data-state'], 'active', '直接落在校验明细页签')
  const pane = renderer!.root.findAll((n) => n.props?.['data-testid'] === 'report-checks-pane')
  assert.equal(pane.length, 1, '校验明细内容可见')

  const rows = renderer!.root.findAll((n) => n.props?.['data-testid'] === 'report-check')
  assert.ok(rows.length === 4, `每条规则一行，得到 ${rows.length}`)
  assert.ok(renderedText(rows[0]).includes('evidence_inside'), '未过的排前面')
  assert.ok(renderedText(rows[0]).includes('f_1 证据不存在 evidence/gone.txt'), '原因原文可见')
  // 结构化计数与结果都在行上。
  assert.ok(renderedText(rows[3]).includes('引用核验 1 段 0 未定位'), 'evidence_quotes 的计数来自结构化字段')
})

// ---- 自动报告开关 ----

// 自动出稿的开关在报告页（项目清单字段），不在通知通道里：默认关，打开写回
// 服务端后开关状态跟着返回的值走，不靠本地猜。
test('自动报告开关默认关闭，切换后写回服务端并跟随返回值', async () => {
  mockPage([])
  const calls: boolean[] = []
  api.setReportSettings = async (on: boolean) => { calls.push(on); return { auto_report: on } }
  await act(async () => { renderer = create(React.createElement(Reports)) })

  const find = () => renderer!.root.findAll((n) => typeof n.props?.onCheckedChange === 'function')
  assert.ok(find().length >= 1, '报告页有自动生成报告开关')
  assert.equal(find()[0].props.checked, false, '默认关闭（手动生成）')

  await act(async () => { find()[0].props.onCheckedChange(true) })
  assert.deepEqual(calls, [true], '切换一次只提交一个值')
  assert.equal(find()[0].props.checked, true, '开关跟随服务端返回值')
})

// 读不到开关时不能把它显示成「关闭」——那会把读取失败伪装成一个有效设置。
test('读不到自动报告开关时开关锁住并说出原因', async () => {
  mockPage([])
  api.reportSettings = async () => { throw new Error('boom') }
  await act(async () => { renderer = create(React.createElement(Reports)) })
  await act(async () => {})

  const sw = renderer!.root.findAll((n) => typeof n.props?.onCheckedChange === 'function')
  assert.equal(sw[0].props.disabled, true, '读不到时开关不可操作')
  assert.ok(renderedText(renderer!.toJSON()).includes('读取自动报告开关失败'), '失败原因可见')
})

// ---- 页头 ----

test('页头没有预检面板：可入报告计数在页头，明细在浮层里', async () => {
  mockPage([])
  api.reportPrecheck = async () => ({
    reportable: 4, running: false, withdrawn: 1,
    unreported: {
      total: 2, limit: 20,
      items: [{ fact: 'f_never', title: '示例：从未进过报告的结论' }],
      note: '只按 ready 报告算差',
      unreadable: ['rep_bad'],
      uncounted: ['rep_failed'],
    },
  })
  await act(async () => { renderer = create(React.createElement(Reports)) })

  const text = renderedText(renderer!.toJSON())
  assert.ok(!text.includes('生成前先看这次会写进什么'), '右上角的说明文字删除')
  assert.ok(!text.includes('预检'), '「预检」面板不再占一块')
  assert.ok(text.includes('可入报告'), '页头有可入报告计数')
  assert.ok(text.includes('4'), '计数是 4')
  assert.ok(text.includes('未进过报告的事实'), '明细承载在浮层：未进过报告的事实清单可见')
  const link = renderer!.root.findAllByType('a').find((node) => String(node.props.href).includes('fact=f_never'))
  assert.ok(link, '未进过报告的事实行带记录地址')
  assert.equal(link!.props.href, '?view=graph&fact=f_never')
  assert.ok(text.includes('rep_bad'), '读不出来的报告点名，不当成零')
  assert.ok(text.includes('rep_failed'), '未通过校验的报告点名')
  assert.ok(text.includes('已撤回'), '已撤回计数在明细里')
})

// ---- 预览 ----

const NEW_REPORT = {
  id: 'rp_new', status: 'ready', created_at: '2026-12-08T10:00:00Z', source_digest: 'd1',
  findings: 1, title: '华润 渗透测试报告（2026-12-08）', severity_counts: { high: 1 }, has_replay: true,
}
const NEW_FINDING = {
  fact: 'f_idor', fact_claim_version: 2, title: '订单接口越权读取他人订单',
  description: '订单接口未按会话归属过滤。\n\n```http\nGET /api/orders/order-88 HTTP/1.1\n```\n\n依据 [抓包](evidence/e_1-proof.txt) 判定。',
  reproduction: '见复现步骤。',
  evidence: ['evidence/e_1-proof.txt'],
  vuln: {
    severity: 'high',
    severity_note: '越权读取他人订单，属数据面危害',
    vuln_type: '越权访问（IDOR）', cwe: 'CWE-639',
    assets: ['api.demo.test'],
    urls: ['https://api.demo.test/api/orders/88'],
    impact: '任意用户可读取全部他人订单',
    accounts: '双账号隔离会话',
    steps: [{
      title: '以 user-b 的会话请求他人订单',
      context: 'user-b 已登录普通账号',
      request: 'GET /api/orders/order-88 HTTP/1.1',
      result: '200 返回他人订单全文',
      evidence: ['evidence/e_1-proof.txt'],
    }],
    harms: ['他人订单可批量拉取'],
    fixes: ['对象级鉴权：校验会话归属'],
  },
  review: { verdict: 'pass', claim_version: 2, at: '2026-12-08T10:00:00Z' },
}

function mockReadyReport(findings: unknown[], report = NEW_REPORT) {
  mockPage([report])
  api.reportFindings = async () => findings
}

test('新报告预览按十段渲染，请求块与语言标注成文档，无原始 Markdown 标记', async () => {
  mockReadyReport([NEW_FINDING])
  window.location.search = '?report=rp_new'
  await act(async () => { renderer = create(React.createElement(Reports)) })
  const text = await openPreview()

  for (const section of ['等级与依据', '类型', '影响资产', 'URL', '描述', '测试账号与会话上下文', '复现步骤', '危害', '修复建议']) {
    assert.ok(text.includes(section), `十段的自然标题在：${section}`)
  }
  assert.ok(text.includes('越权读取他人订单，属数据面危害'), '定级依据逐字可见')
  assert.ok(text.includes('任意用户可读取全部他人订单'), '一句话终局危害在等级段里（首屏判决书）')
  assert.ok(text.includes('以 user-b 的会话请求他人订单'), '步骤卡的标题在')
  assert.ok(text.includes('GET /api/orders/order-88 HTTP/1.1'), '请求块内容在')
  assert.ok(!text.includes('```'), `没有未渲染的 Markdown 围栏标记`)
  assert.ok(!text.includes('[抓包]'), '没有未渲染的 Markdown 链接标记')
  // 有结构化步骤时不再重复渲染复现方式的成文（两者是同一段的两种形态）。
  assert.ok(!text.includes('见复现步骤'), '步骤卡替代复现方式成文，不双份')
  // 概况：等级计数一行。
  assert.ok(text.includes('高危 1'), '概况里有各等级结论数')
})

test('步骤与条目的证据、正文里的证据链接都可点开 EvidencePreview', async () => {
  mockReadyReport([NEW_FINDING])
  window.location.search = '?report=rp_new'
  await act(async () => { renderer = create(React.createElement(Reports)) })
  await openPreview()

  const previewButtons = renderer!.root.findAllByType('button').filter((n) => n.props.title === '预览证据')
  assert.ok(previewButtons.length >= 2, `步骤卡与证据文件区都有入口，得到 ${previewButtons.length}`)
  await act(async () => { previewButtons[0].props.onClick() })
  assert.ok(
    renderedText(renderer!.toJSON()).includes('/api/reports/rp_new/file?path=evidence%2Fe_1-proof.txt'),
    '证据入口按报告内相对路径打开 EvidencePreview',
  )

  // 正文描述里的 [抓包](evidence/…) 链接走同一个预览入口。
  const proseLink = renderer!.root.findAllByType('button').find((n) => renderedText(n) === '抓包')
  assert.ok(proseLink, '描述里的证据链接渲染为入口')
  await act(async () => { proseLink!.props.onClick() })
  assert.ok(
    renderedText(renderer!.toJSON()).includes('path=evidence%2Fe_1-proof.txt'),
    '正文链接同样打开报告内证据',
  )
})

test('旧报告照常渲染成文档，不硬套十段', async () => {
  mockReadyReport([{
    fact: 'f_old', fact_claim_version: 1, title: '旧四项体例的结论',
    description: '管理端口暴露。\n\n```bash\ncurl http://10.0.0.5:9000/actuator/env\n```',
    reproduction: 'curl -s http://10.0.0.5:9000/actuator/env',
    evidence: ['evidence/e_9-actuator.txt'],
    review: { verdict: 'pass', claim_version: 1, at: '2026-12-08T10:00:00Z' },
  }])
  window.location.search = '?report=rp_new'
  await act(async () => { renderer = create(React.createElement(Reports)) })
  const text = await openPreview()

  assert.ok(text.includes('管理端口暴露。'), '描述照常渲染')
  assert.ok(text.includes('curl -s http://10.0.0.5:9000/actuator/env'), '复现方式照常渲染')
  assert.ok(!text.includes('```'), '没有未渲染的围栏标记')
  for (const absent of ['等级与依据', '影响资产', '修复建议', '复现步骤']) {
    assert.ok(!text.includes(absent), `旧体例不摆十段空节：${absent}`)
  }
  assert.ok(text.includes('描述'), '旧四项的段名在')
  assert.ok(text.includes('复现方式'), '旧四项的段名在')
  assert.ok(text.includes('pass（通过）'), '核验记录照常')
})

test('预览左列有目录：概况与每条漏洞，点击滚动', async () => {
  mockReadyReport([
    NEW_FINDING,
    {
      fact: 'f_old', title: '旧四项体例的结论', description: '旧描述', reproduction: '旧复现',
      evidence: [], fact_claim_version: 1,
    },
  ])
  window.location.search = '?report=rp_new'
  await act(async () => { renderer = create(React.createElement(Reports)) })
  await openPreview()

  const toc = renderer!.root.findAll((n) => n.props?.['data-testid'] === 'report-toc')
  assert.equal(toc.length, 1, '目录在')
  const tocText = renderedText(toc[0])
  assert.ok(tocText.includes('概况'), '目录有概况')
  assert.ok(tocText.includes('订单接口越权读取他人订单'), '目录有每条漏洞（新格式）')
  assert.ok(tocText.includes('旧四项体例的结论'), '目录有每条漏洞（旧格式）')

  const overviewEntry = toc[0].findAllByType('button').find((n) => renderedText(n) === '概况')
  await act(async () => { overviewEntry!.props.onClick() })
})

test('正文读取被交付门拦下时给原因，校验明细仍可读', async () => {
  // stale 报告的 findings 在就绪门处被拒，界面给原因；校验页签从列表数据渲染。
  mockPage([{
    id: 'rp_stale2', status: 'stale', created_at: '2026-12-08T10:00:00Z', source_digest: 'd0', findings: 1,
    checks: [{ rule: 'fact_exists', ok: true }],
  }])
  api.reportFindings = async () => {
    const err = new Error('报告已过期')
    ;(err as any).status = 409
    throw err
  }
  window.location.search = '?report=rp_stale2'
  await act(async () => { renderer = create(React.createElement(Reports)) })
  const text = await openPreview()

  assert.ok(text.includes('报告已过期'), '409 的原因原样上屏')
  // 两个页签都在：校验明细页签来自列表携带的 checks（其内容由上一条测试覆盖），
  // 正文被交付门拦下不影响它。
  const tabs = renderer!.root.findAll((n) => n.props?.role === 'tab')
  assert.ok(tabs.some((n) => renderedText(n).includes('校验明细')), '校验明细页签在')
})
