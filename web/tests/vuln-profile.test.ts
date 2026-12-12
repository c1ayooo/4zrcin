// 漏洞内容按骨架补齐（第 1 批）的渲染契约。脚手架照 report-stage1：
// vite SSR 加载真实视图，mock api 后用 react-test-renderer 断言。
// - 列表行 = 等级色条 + 等级 + 分数｜目标 + 标题 + 一行影响｜状态徽标｜时间；
//   有 profile 的行显示 impact 一行影响，旧条目（profile 为空）回退两行摘要。
// - 证据收成计数小标：32 位哈希文件名不再出现在列表；行内核验按钮删。
// - 「复核未通过：…」整行说明删，理由收进徽标悬停。
// - 详情有 profile 时按十段自然标题分节，数据里缺的段整段不渲染；
//   元信息默认折叠；评分点开才出现输入框。
// - 复现步骤里的证据引用走面板现有的 EvidencePreview 预览。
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
let Vulns: React.ComponentType
let api: any
const storage = new Map<string, string>()

function renderedText(node: any): string {
  if (typeof node === 'string') return node
  return ((node?.children ?? []) as any[]).map(renderedText).join('')
}

const PROFILED = {
  id: 'v_profiled',
  project_id: 'p_alpha',
  project: 'alpha',
  source_id: 'f_1',
  title: '订单接口越权读取他人数据',
  summary: '这是很长的旧摘要文本，不应该出现在有 profile 的列表行里。',
  severity: 'high',
  severity_note: '可枚举他人订单，属越权',
  cvss_score: 8.1,
  created_at: '2026-12-01T00:00:00Z',
  updated_at: '2026-12-01T00:00:00Z',
  evidence: ['evidence/p_alpha/e1f2a3b4c5d6e7f8a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6e7f8a1b2c3d4e5f6/resp.txt', 'evidence/p_alpha/0f1e2d3c4b5a6978/req.txt'],
  profile: {
    vuln_type: '越权（IDOR）',
    cwe: 'CWE-639',
    assets: ['api.example.com'],
    urls: ['https://api.example.com/v1/orders/1001'],
    impact: '任意用户可枚举全部订单数据',
    accounts: '测试角色：自建买家两个（注册页获取）',
    steps: [
      {
        title: '普通用户读他人订单',
        context: '使用乙账号登录',
        request: 'GET /v1/orders/1001 HTTP/1.1',
        result: '200 返回甲的订单',
        evidence: ['evidence/p_alpha/e1f2a3b4c5d6e7f8a1b2c3d4e5f6a7b8c9d0e1f2a3b4c5d6e7f8a1b2c3d4e5f6/resp.txt'],
      },
    ],
    harms: ['可读任意订单，已实测 3 条'],
    fixes: ['对象级鉴权校验归属'],
  },
}

const LEGACY = {
  id: 'v_legacy',
  project_id: 'p_alpha',
  project: 'alpha',
  source_id: 'f_2',
  title: '旧条目（无 profile）',
  summary: '旧条目的一行长摘要第一行。\n第二行还有内容。',
  created_at: '2026-12-02T00:00:00Z',
  updated_at: '2026-12-02T00:00:00Z',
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
  Vulns = (await server.ssrLoadModule('/src/views/Vulns.tsx')).Vulns
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  const listeners = new Map<string, Set<() => void>>()
  const applyURL = (url: string) => {
    const next = new URL(url, 'http://console.test')
    window.location.pathname = next.pathname
    window.location.search = next.search
    window.location.hash = next.hash
  }
  Object.defineProperty(globalThis, 'window', { configurable: true, value: {
    location: { pathname: '/g/', search: '', hash: '', origin: 'http://console.test' },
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
})

after(async () => {
  const descriptor = Object.getOwnPropertyDescriptor(globalThis, 'window')
  if (descriptor && 'configurable' in descriptor) {
    Object.defineProperty(globalThis, 'window', { configurable: true, value: undefined })
    Reflect.deleteProperty(globalThis, 'window')
  }
  await server.close()
})

async function mountWith(entries: any[], props: Record<string, unknown> = {}) {
  // 每次挂载都是一次全新加载：上一个测试留在 URL 里的 ?vuln= 不能把详情带进来。
  // 同一个用例里第二次挂载要先卸掉前一个实例：残留实例仍订阅导航事件，会把
  // 新实例写进 URL 的 ?vuln= 当成「列表里没有这条」而清掉。
  await act(async () => { renderer?.unmount(); renderer = undefined })
  window.location.search = ''
  api.vulns = async () => ({ vulns: entries, total: entries.length, matched: entries.length })
  await act(async () => { renderer = create(React.createElement(Vulns, props)) })
}

test('有 profile 的列表行显示目标 + 一行影响；旧条目回退两行摘要', async () => {
  await mountWith([PROFILED, LEGACY])
  const text = renderedText(renderer!.root)
  // 一行影响上屏；长摘要不再占列表行。
  assert.ok(text.includes('api.example.com'), 'the primary asset is the row target')
  assert.ok(text.includes('任意用户可枚举全部订单数据'), 'the one-line impact shows')
  assert.ok(!text.includes('这是很长的旧摘要文本'), 'a profiled row does not fall back to the summary')
  // 旧条目诚实使用旧槽位：摘要两行 clamp 仍在。
  assert.ok(text.includes('旧条目的一行长摘要第一行。'), 'a legacy row keeps its summary slot')
})

test('列表行标题单行截断、悬停显全文；一行影响两行截断；详情不截断', async () => {
  await mountWith([PROFILED])
  // 标题按钮：单行截断类 + 悬停带全文。
  const titleBtn = renderer!.root.findAllByType('button').find((n) => renderedText(n).includes(PROFILED.title))!
  assert.ok(titleBtn.props.className.includes('truncate'), 'the list title truncates to one line')
  assert.strictEqual(titleBtn.props.title, PROFILED.title, 'the hover carries the full title')
  // 一行影响：两行截断。
  const impact = renderer!.root.findAllByType('div').find((n) => renderedText(n) === PROFILED.profile.impact)
  assert.ok(impact, 'the impact line renders')
  assert.ok(impact!.props.className.includes('line-clamp-2'), 'the impact line clamps to two lines')
  // 详情抽屉不截断：完整标题照常上屏（SheetTitle 不带截断类）。
  await act(async () => { titleBtn.props.onClick({ stopPropagation() {} }) })
  const h2 = renderer!.root.findAllByType('h2').find((n) => renderedText(n).includes(PROFILED.title))
  assert.ok(h2, 'the sheet opens with the full title')
  assert.ok(!String(h2!.props.className ?? '').includes('truncate'), 'the sheet title is not truncated')
})

test('列表里 32 位哈希证据文件名不再出现；证据收成计数小标，点开详情', async () => {
  await mountWith([PROFILED])
  const text = renderedText(renderer!.root)
  assert.ok(!text.includes('e1f2a3b4'), 'the hash filename must not reach the list')
  assert.ok(text.includes('证据 2'), 'evidence collapses into a count chip')
  // 点击计数小标打开详情，而不是预览文件。
  const chip = renderer!.root.findAllByType('button').find((n) => renderedText(n).includes('证据 2'))!
  await act(async () => { chip.props.onClick({ stopPropagation() {} }) })
  assert.ok(String(window.location.search).includes('vuln=v_profiled'), 'the count chip opens the detail')
})

test('行内没有核验按钮；页头一键核验是 outline', async () => {
  await mountWith([PROFILED])
  assert.ok(!renderedText(renderer!.root).includes('缺失证据'), 'the dropped-evidence line is gone')
  // 页头一键核验只在项目作用域出现（批量接口是项目级的）：锁定项目挂载。
  await mountWith([PROFILED], { lockedProject: 'p_alpha' })
  const header = renderer!.root.findAllByType('button').find((n) => renderedText(n).includes('一键核验'))
  assert.ok(header, 'the header batch verify button stays')
  // 降级后的按钮是 outline：CSS 变体类直接可断言。
  assert.ok(!String(header!.props.className).includes('bg-primary-solid'), 'the batch verify button is no longer the solid CTA')
  // 锁定项目挂载下，行内仍然没有核验按钮（动作收进详情）。
  const rowButtons = renderer!.root.findAllByType('button').map(renderedText)
  assert.ok(!rowButtons.some((t) => t === '核验'), 'the in-row verify button is gone')
})

test('「复核未通过」只以徽标出现，整行说明文字删除', async () => {
  await mountWith([{
    ...PROFILED,
    id: 'v_reviewed',
    review: { verdict: 'needs_evidence', notes: '证据里没有响应原文，无法定位', created_at: '2026-12-03T00:00:00Z' },
  }])
  const text = renderedText(renderer!.root)
  assert.ok(text.includes('复核未通过'), 'the badge stays in the status slot')
  assert.ok(!text.includes('复核未通过：'), 'the inline explanation line is gone')
  const badge = renderer!.root.findAllByType('span').find((n) => renderedText(n) === '复核未通过')!
  assert.ok(badge.props.title.includes('证据里没有响应原文'), 'the reason rides the badge hover')
})

test('详情有 profile 时按十段自然标题分节，缺的段不渲染；评分与元信息折叠', async () => {
  await mountWith([PROFILED])
  const chip = renderer!.root.findAllByType('button').find((n) => renderedText(n).includes('证据 2'))!
  await act(async () => { chip.props.onClick({ stopPropagation() {} }) })
  const text = renderedText(renderer!.root)
  for (const want of ['等级与依据', '类型', '影响资产', 'URL', '描述', '测试账号与会话上下文', '复现步骤', '危害', '修复建议']) {
    assert.ok(text.includes(want), `the detail sheet misses the section ${want}`)
  }
  assert.ok(text.includes('可枚举他人订单，属越权'), 'the severity rationale shows')
  assert.ok(text.includes('CWE-639'), 'the CWE shows')
  assert.ok(text.includes('普通用户读他人订单'), 'the step titles show')
  // 评分输入框点开才出现：折叠时没有输入框。
  const inputsBefore = renderer!.root.findAllByType('input').filter((n) => n.props['aria-label'] === 'CVSS 向量')
  assert.equal(inputsBefore.length, 0, 'the CVSS input stays collapsed by default')
  // 元信息折叠：来源事实 id 不直接出现在渲染文本里（在 details 里）。
  assert.ok(!text.includes('来源事实 id'), 'meta stays collapsed by default')
})

test('证据一打开详情就内联展示，步骤引用切换同一份而不是叠开第二层抽屉', async () => {
  // 详情打开即内联第一份证据（Burp raw 风格由 http-raw 解析），证据按钮成了
  // 切换器；复现步骤里在库内的引用切到那份，库外的才回退 EvidencePreview。
  // 源码锁住「默认内联 + 切换 + 回退」三个入口，防止退回二次点击套娃。
  const source = readFileSync(fileURLToPath(new URL('../src/views/Vulns.tsx', import.meta.url)), 'utf8')
  assert.ok(source.includes('InlineEvidence'), '第一份证据在详情里内联渲染')
  assert.ok(source.includes('setActiveEvidence(p)'), '证据列表切换选中副本')
  assert.ok(source.includes('inLibrary ? setActiveEvidence(libPath) : onPreviewEvidence(libPath)'), '步骤引用在库内切换、库外回退预览')
  await mountWith([PROFILED])
  const chip = renderer!.root.findAllByType('button').find((n) => renderedText(n).includes('证据 2'))!
  await act(async () => { chip.props.onClick({ stopPropagation() {} }) })
  const text = renderedText(renderer!.root)
  assert.ok(text.includes('证据'), 'the step row exposes an evidence entry')
})

test('旧条目详情按现状布局，不摆十个空段', async () => {
  await mountWith([LEGACY])
  const row = renderer!.root.findAllByType('button').find((n) => renderedText(n).includes('旧条目（无 profile）'))!
  await act(async () => { row.props.onClick({ stopPropagation() {} }) })
  const text = renderedText(renderer!.root)
  assert.ok(text.includes('摘要'), 'the legacy detail keeps its summary section')
  const headings = renderer!.root.findAllByType('h3').map((n) => renderedText(n))
  for (const gone of ['影响资产', '复现步骤', '修复建议']) {
    assert.ok(!headings.includes(gone), `the legacy detail must not render an empty ${gone} section`)
  }
  // 缺的是剖面就说缺剖面，并指到底部「按证据补写」；不假装已写全。
  assert.ok(text.includes('这条条目没有写剖面'), 'the missing write-up is named, not faked')
  // 旧空态的解释后半句删除：只回答为什么空、下一步哪里。
  assert.ok(!text.includes('复现命令和请求/响应包都该在这里'), 'the explanatory tail of the empty-doc copy is gone')
})

test('旧条目有定级依据时照常显示等级与依据', async () => {
  await mountWith([{ ...LEGACY, id: 'v_legacy_graded', severity: 'critical', severity_note: '匿名即可读出 flag' }])
  const row = renderer!.root.findAllByType('button').find((n) => renderedText(n).includes('旧条目（无 profile）'))!
  await act(async () => { row.props.onClick({ stopPropagation() {} }) })
  const text = renderedText(renderer!.root)
  assert.ok(text.includes('等级与依据'), 'the grade section shows for a profile-less entry')
  assert.ok(text.includes('匿名即可读出 flag'), 'the declared rationale is not dropped')
})

test('没有等级时标题区明说未标注，而不是留空', async () => {
  await mountWith([LEGACY])
  const row = renderer!.root.findAllByType('button').find((n) => renderedText(n).includes('旧条目（无 profile）'))!
  await act(async () => { row.props.onClick({ stopPropagation() {} }) })
  assert.ok(renderedText(renderer!.root).includes('未标注等级'), 'an ungraded entry says so')
})

test('详情默认落在步骤引用的证据上，而不是列表第一份', async () => {
  const cited = PROFILED.evidence[0]!
  await mountWith([{
    ...PROFILED,
    id: 'v_cited_later',
    evidence: ['evidence/p_alpha/first.txt', cited],
    evidence_by_source: { 'raw/resp.txt': cited },
    profile: {
      ...PROFILED.profile,
      steps: [{ ...PROFILED.profile.steps[0]!, evidence: ['raw/resp.txt'] }],
    },
  }])
  const chip = renderer!.root.findAllByType('button').find((n) => renderedText(n).includes('证据 2'))!
  await act(async () => { chip.props.onClick({ stopPropagation() {} }) })
  const tabs = renderer!.root.findAllByType('button').filter((n) => n.props.role === 'tab')
  assert.equal(tabs.length, 2, 'every copy has a tab')
  const selected = tabs.filter((n) => n.props['aria-selected'] === true)
  assert.equal(selected.length, 1, 'exactly one copy is selected')
  assert.equal(renderedText(selected[0]!), 'raw/resp.txt', 'the step-cited copy is the one opened')
})

