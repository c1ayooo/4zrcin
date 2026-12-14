// 事实页签（证据 group）的渲染契约：意图登记的事实过去只能在图谱里看到，
// 操作员没有一处能按类型、撤回状态或来源意图翻账本。
//
// 失败原因：新增页签若只挂在路由表里，容器不渲染、深链表不对，链接就是死路。
// 边界：这一页只读——列表与抽屉都原样显示账本行，不派生核验结论、不补默认值；
// 断言版本与复核记录仍留在图谱的事实面板，页签只给入口。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { installFormElementShim } from './helpers/dom.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let Facts: React.ComponentType
let EvidenceHub: React.ComponentType<{ tab: string; onTab: (tab: string) => void }>
let api: any
let fmtTime: (iso?: string) => string
const storage = new Map<string, string>()

function renderedText(node: any): string {
  if (typeof node === 'string' || typeof node === 'number') return String(node)
  return ((node?.children ?? []) as any[]).map(renderedText).join('')
}

/** 整棵树的可见文本；数字子节点也要串起来（「证据 2」是文本 + 数字两段）。 */
const shownText = () => renderedText(renderer!.toJSON())

const readSrc = (p: string) => readFileSync(new URL(`../${p}`, import.meta.url), 'utf8')

before(async () => {
  installFormElementShim()
  server = await createTestServer({
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [{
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
  Facts = (await server.ssrLoadModule('/src/views/Facts.tsx')).Facts
  EvidenceHub = (await server.ssrLoadModule('/src/views/EvidenceHub.tsx')).EvidenceHub
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  fmtTime = (await server.ssrLoadModule('/src/lib/format.ts')).fmtTime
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
    requestAnimationFrame: (fn: () => void) => setTimeout(fn, 0),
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

const row = (over: Record<string, unknown> = {}) => ({
  id: 'f_alpha',
  intent_id: 'in_beta7x',
  kind: 'vuln',
  title: '管理端未授权读取',
  summary: '管理接口返回了未授权也能读到的账号列表。',
  declared_confidence: 'observed',
  severity: 'high',
  evidence_ids: ['e1', 'e2'],
  refs: [{ scheme: 'url', locator: 'https://target.test/admin' }],
  observed_at: '2026-12-09T03:04:05Z',
  created_at: '2026-12-09T03:05:00Z',
  withdrawn: false,
  ...over,
})

const page = (rows: unknown[], over: Record<string, unknown> = {}) => ({
  facts: rows,
  total: rows.length,
  has_more: false,
  next_cursor: '',
  snapshot_version: { epoch: '1', seq: 1 },
  ...over,
})

const evidenceRow = {
  id: 'e1',
  run_id: 'r_1',
  intent_id: 'in_beta7x',
  uri: '.evidence/objects/aa11',
  name: '响应.txt',
  mime: 'text/plain',
  size: 42,
  created_at: '2026-12-09T03:04:00Z',
}

async function mountFacts() {
  await act(async () => { renderer = create(React.createElement(Facts)) })
  await act(async () => {})
}

const rowButton = (title: string) =>
  renderer!.root.findAllByType('button').find((node) => node.props.title === title)

const submitFilters = async () => {
  const form = renderer!.root.findAllByType('form')[0]
  assert.ok(form, '筛选表单存在')
  await act(async () => { form.props.onSubmit({ preventDefault() {} }) })
  await act(async () => {})
}

test('证据 group 注册事实页签，深链 facts 落到 tab=facts', () => {
  const hub = readSrc('src/views/EvidenceHub.tsx')
  // 资产已升为一级页；漏洞是证据的结论面，作为第四个页签并进来。
  assert.match(hub, /export type EvidenceTab = 'evidence' \| 'facts' \| 'traffic' \| 'vulns'/)
  assert.ok(!hub.includes("'assets'"), '资产不再是证据组页签')
  assert.match(hub, /\{ id: 'facts', label: '事实' \}/)
  assert.match(hub, /\{ id: 'traffic', label: '流量' \}/)
  assert.match(hub, /\{ id: 'vulns', label: '漏洞' \}/)
  assert.ok(!hub.includes('HTTP 流量'), '页签标签只有「流量」，不再带 HTTP 前缀')
  assert.match(hub, /tab === 'facts' \? <Facts \/>/)
  assert.match(hub, /<Vulns lockedProject=/)
  const graph = readSrc('src/views/GraphView.tsx')
  assert.match(graph, /\['evidence', 'facts', 'traffic', 'vulns'\]/)
  // 旧 ?view=vulns 落到证据页的漏洞页签，不再是一级视图。
  assert.match(graph, /vulns: \{ view: 'evidence', tab: 'vulns' \}/)
  // 旧书签 ?view=evidence&tab=assets 归到资产一级页。
  assert.match(graph, /assets: \{ view: 'assets' \}/)
  assert.match(graph, /facts: \{ view: 'evidence', tab: 'facts' \}/)
})

test('容器把事实页签交给 onTab，选中时渲染事实清单并保留证据面板的 aria 归属', async () => {
  api.factsPage = async () => page([])
  const picks: string[] = []
  await act(async () => {
    renderer = create(React.createElement(EvidenceHub, { tab: 'facts', onTab: (tab: string) => picks.push(tab) }))
  })
  await act(async () => {})

  const tabs = renderer!.root.findAll((node) => node.type === 'button' && node.props.role === 'tab')
  assert.deepEqual(tabs.map((node) => renderedText(node)), ['证据', '事实', '流量', '漏洞'])
  await act(async () => { tabs[2].props.onClick() })
  assert.deepEqual(picks, ['traffic'])

  const panel = renderer!.root.findAllByProps({ id: 'evidence-panel' }).find((node) => typeof node.type === 'string')!
  assert.ok(panel, '证据面板保留 panelId')
  assert.equal(panel.props.role, 'tabpanel')
  assert.equal(panel.props['aria-labelledby'], 'evidence-panel-tab-facts')
  assert.ok(shownText().includes('账本里还没有事实'))
})

test('列表原样显示账本行：类型、撤回状态、证据计数、观察时间，没有核验判定列', async () => {
  const withdrawn = row({
    id: 'f_wd', kind: 'cred', title: '旧入口口令', severity: '',
    evidence_ids: [], withdrawn: true, retraction_reason: '口令已轮换',
    refs: [], observed_at: '',
  })
  api.factsPage = async () => page([row(), withdrawn], { total: 42 })
  await mountFacts()

  const text = shownText()
  assert.ok(text.includes('漏洞'), 'vuln 的界面名是「漏洞」')
  assert.ok(text.includes('凭据'), 'cred 的界面名是「凭据」')
  assert.ok(text.includes('高危'), 'severity 原样上屏')
  assert.ok(text.includes('管理端未授权读取'))
  assert.ok(text.includes('f_alpha'), '事实 id 可见')
  assert.ok(text.includes('意图 in_beta7x'))
  assert.ok(text.includes('证据 2'), '证据计数来自 evidence_ids')
  assert.ok(text.includes('42 条'), '总数取服务端 total')
  assert.ok(text.includes(fmtTime('2026-12-09T03:04:05Z')), '观察时间按 fmtTime 显示')
  assert.ok(text.includes('已撤回'), '撤回徽章上屏')
  assert.ok(!text.includes('核验'), '事实没有核验判定列')
  assert.ok(!text.includes('未核验') && !text.includes('已核验'))
})

test('筛选映射到 factsPage 参数并从第一页重查；清空筛选也清空输入框', async () => {
  const calls: any[] = []
  // 有关键词时返回空页，用来验证「有筛选且为空」给出清空出口。
  api.factsPage = async (params: any) => { calls.push(params); return params.q ? page([]) : page([row()]) }
  await mountFacts()
  assert.equal(calls.length, 1)
  assert.equal(calls[0].cursor, '')
  assert.equal(calls[0].q, undefined)
  assert.equal(calls[0].kind, undefined)
  assert.equal(calls[0].status, undefined)
  assert.equal(calls[0].intent, undefined)

  const q = renderer!.root.findAllByType('input').find((node) => node.props.name === 'q')!
  const kind = renderer!.root.findAllByType('select').find((node) => node.props.name === 'kind')!
  const status = renderer!.root.findAllByType('select').find((node) => node.props.name === 'status')!
  const intent = renderer!.root.findAllByType('input').find((node) => node.props.name === 'intent')!
  await act(async () => {
    q.props.onChange({ target: { value: '  管理端  ' } })
    kind.props.onChange({ target: { value: 'vuln' } })
    status.props.onChange({ target: { value: 'withdrawn' } })
    intent.props.onChange({ target: { value: 'in_beta7x' } })
  })
  assert.equal(calls.length, 1, '输入不触发查询')
  await submitFilters()

  const applied = calls.at(-1)
  assert.equal(applied.q, '管理端', '关键词去首尾空格')
  assert.equal(applied.kind, 'vuln')
  assert.equal(applied.status, 'withdrawn')
  assert.equal(applied.intent, 'in_beta7x')
  assert.equal(applied.cursor, '', '筛选后回到第一页')

  const clear = renderer!.root.findAllByType('button').find((node) => renderedText(node) === '清空筛选')
  assert.ok(clear, '有筛选且为空时给出清空出口')
  await act(async () => { clear!.props.onClick() })
  await act(async () => {})
  const cleared = calls.at(-1)
  assert.equal(cleared.q, undefined)
  assert.equal(cleared.kind, undefined)
  assert.equal(cleared.status, undefined)
  assert.equal(cleared.intent, undefined)
  assert.equal(cleared.cursor, '')
  assert.equal(renderer!.root.findAllByType('input').find((node) => node.props.name === 'q')!.props.value, '')
  assert.ok(shownText().includes('管理端未授权读取'), '清空后回到未筛选列表')
})

test('翻页只用服务端 next_cursor，页码按游标栈回退', async () => {
  const calls: any[] = []
  api.factsPage = async (params: any) => {
    calls.push(params)
    if (!params.cursor) return page([row()], { total: 250, has_more: true, next_cursor: 'c2' })
    return page([row({ id: 'f_beta', title: '第二页事实', observed_at: '2026-12-08T01:02:03Z' })], { total: 250 })
  }
  await mountFacts()
  assert.ok(shownText().includes('第 1 页'))

  const next = renderer!.root.findAllByType('button').find((node) => renderedText(node) === '下一页')!
  await act(async () => { next.props.onClick() })
  await act(async () => {})
  assert.equal(calls.at(-1).cursor, 'c2', '游标取服务端 next_cursor')
  let text = shownText()
  assert.ok(text.includes('第二页事实'))
  assert.ok(text.includes('第 2 页'))

  const previous = renderer!.root.findAllByType('button').find((node) => renderedText(node) === '上一页')!
  await act(async () => { previous.props.onClick() })
  await act(async () => {})
  assert.equal(calls.at(-1).cursor, '', '回退到第一页')
  text = shownText()
  assert.ok(text.includes('管理端未授权读取'))
})

test('行打开抽屉：详情另取证据行，引用与两个出口链接都在', async () => {
  api.factsPage = async () => page([row({ withdrawn: true, retraction_reason: '误报' })])
  const details: string[] = []
  api.fact = async (id: string) => {
    details.push(id)
    return { fact: row(), version: 3, evidence: [evidenceRow], reviews: [] }
  }
  await mountFacts()
  assert.deepEqual(details, [], '列表不背证据正文')

  const open = rowButton('点击查看全文与证据')!
  await act(async () => { open.props.onClick() })
  await act(async () => {})
  assert.deepEqual(details, ['f_alpha'])

  const text = shownText()
  assert.ok(text.includes('管理接口返回了未授权也能读到的账号列表。'), '摘要可读')
  assert.ok(text.includes('已撤回：误报'), '撤回原因写进提示')
  assert.ok(text.includes('响应.txt'), '证据行按名字渲染')
  assert.ok(text.includes('.evidence/objects/aa11'), '证据行带 uri')
  assert.ok(text.includes('url:https://target.test/admin'), '引用按 scheme:locator 显示')
  const hrefs = renderer!.root.findAllByType('a').map((node) => String(node.props.href))
  assert.ok(hrefs.includes('?view=runs&intent=in_beta7x'), '来源意图出口')
  assert.ok(hrefs.includes('?view=graph#f%3Af_alpha'), '图谱事实面板出口')
})

test('详情读取失败只影响证据区：错误带重试，标题与摘要照常可读', async () => {
  api.factsPage = async () => page([row()])
  api.fact = async () => { throw new Error('事实详情读取失败') }
  await mountFacts()

  await act(async () => { rowButton('点击查看全文与证据')!.props.onClick() })
  await act(async () => {})
  const text = shownText()
  assert.ok(text.includes('事实详情读取失败'), '错误上屏')
  assert.ok(text.includes('重试'), '错误带重试')
  assert.ok(text.includes('管理端未授权读取'), '标题仍可读')
  assert.ok(text.includes('管理接口返回了未授权也能读到的账号列表。'), '摘要仍可读')
  assert.ok(!text.includes('这条事实没有关联证据'), '读取失败不冒充空证据')
})

test('列表读取失败给出错误与重试，不渲染空态', async () => {
  let fail = true
  api.factsPage = async () => {
    if (fail) throw new Error('事实清单读取失败')
    return page([row()])
  }
  await mountFacts()
  let text = shownText()
  assert.ok(text.includes('事实清单读取失败'))
  assert.ok(!text.includes('账本里还没有事实'))

  fail = false
  const retry = renderer!.root.findAllByType('button').find((node) => renderedText(node) === '重试')!
  await act(async () => { retry.props.onClick() })
  await act(async () => {})
  text = shownText()
  assert.ok(text.includes('管理端未授权读取'))
})
