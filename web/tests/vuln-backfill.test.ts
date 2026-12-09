// 按证据补写（第 4 批）的界面契约。脚手架照 vuln-profile：
// vite SSR 加载真实视图，mock api 后用 react-test-renderer 断言。
// - 详情动作区有「按证据补写」outline 按钮，只在未撤回、未 orphaned 的条目
//   出现；点击先过确认框，文案讲清两次代价（真实模型运行；断言版本更新、
//   已有核验记录不再生效）。
// - 发起走项目面 facts 接口（漏洞库是实例级的，行上带 project_id）。
// - 补写后条目回到未核验是如实呈现：核验记录带「证明 vX」徽标，绑定版本与
//   条目当前断言版本不一致时标「旧断言」。
// - 失败原因可读地显示在详情里。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { installFormElementShim } from './helpers/dom.ts'
import { confirmYesPlugin } from './helpers/confirm-yes.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let Vulns: React.ComponentType
let ConfirmProvider: React.ComponentType<any>
let api: any
const storage = new Map<string, string>()

function renderedText(node: any): string {
  if (typeof node === 'string') return node
  return ((node?.children ?? []) as any[]).map(renderedText).join('')
}

const ENTRY = {
  id: 'v_old',
  project_id: 'p_alpha',
  project: 'alpha',
  source_id: 'f_1',
  title: '旧条目（英文摘要）',
  summary: 'The attacker can read arbitrary orders because the API trusts uid.',
  claim_version: 2,
  created_at: '2026-12-01T00:00:00Z',
  updated_at: '2026-12-01T00:00:00Z',
}

before(async () => {
  installFormElementShim()
  server = await createTestServer({
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [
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
        // Radix Dialog 在测试 DOM shim 下开不了 portal：确认框按
        // optional-tools-panel.test.ts 的先例 stub 成 resolve(true)，
        // 「点按证据补写 = 已确认」由源码文案断言锁住代价说明。
        ...confirmYesPlugin,
      },
    ],
  })
  Vulns = (await server.ssrLoadModule('/src/views/Vulns.tsx')).Vulns
  ConfirmProvider = (await server.ssrLoadModule('/packages/ui/src/index.ts')).ConfirmProvider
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

async function mountWith(entries: any[]) {
  // 先卸载上一份挂载：旧实例还订阅着 navigate，同一测试内二次挂载时它会拿
  // 旧数据对新 URL 做「找不到就关详情」，把 vuln 参数删掉。
  if (renderer) {
    await act(async () => { renderer!.unmount(); renderer = undefined })
  }
  window.location.search = ''
  api.vulns = async () => ({ vulns: entries, total: entries.length, matched: entries.length })
  await act(async () => { renderer = create(React.createElement(ConfirmProvider, null, React.createElement(Vulns))) })
  for (let i = 0; i < 6; i++) {
    await act(async () => { await Promise.resolve() })
  }
}

async function openDetail(entry: any) {
  await mountWith([entry])
  const row = renderer!.root.findAllByType('button').find((n) => n.children.includes(entry.title))!
  await act(async () => { row.props.onClick({ stopPropagation() {} }) })
}

function detailButton(label: string) {
  return renderer!.root.findAllByType('button').find((n) => renderedText(n).includes(label))
}

test('详情动作区有「按证据补写」；撤回与孤儿条目不出现', async () => {
  await openDetail(ENTRY)
  const btn = detailButton('按证据补写')
  assert.ok(btn, 'the backfill button lives in the detail action area')
  assert.ok(!String(btn!.props.className).includes('bg-primary-solid'), 'the backfill button is not a solid CTA')

  // 撤回的条目：没有可补写的结论面。
  await openDetail({ ...ENTRY, id: 'v_withdrawn', withdrawn: true })
  assert.ok(!detailButton('按证据补写'), 'a withdrawn entry offers no backfill')

  // orphaned：来源项目已删，没有账本可落账。
  await openDetail({ ...ENTRY, id: 'v_orphaned', orphaned: true })
  assert.ok(!detailButton('按证据补写'), 'an orphaned entry offers no backfill')
})

test('发起前确认框讲清两次代价：真实模型运行；断言更新、核验记录不再生效', async () => {
  // 文案锁在源码上：确认框在测试 DOM shim 下不易驱动，但这两句是操作员点击
  // 前必须看到的事实，不许悄悄缩水。
  const source = readFileSync(fileURLToPath(new URL('../src/views/Vulns.tsx', import.meta.url)), 'utf8')
  assert.ok(source.includes('按证据补写'), 'the button exists')
  for (const phrase of ['真实模型运行', '新的断言版本', '核验记录不再对它生效']) {
    assert.ok(source.includes(phrase), `the confirm copy must say ${phrase}`)
  }
  const libSource = readFileSync(fileURLToPath(new URL('../src/lib/api.ts', import.meta.url)), 'utf8')
  assert.ok(libSource.includes('/api/facts/'), 'api.ts carries project-scoped fact endpoints')
})

test('发起走项目面 facts 接口：POST /p/<project>/api/facts/<fact>/backfill', async () => {
  const calls: string[] = []
  const saved = api.backfillFactInProject
  api.backfillFactInProject = async (pid: string, fid: string) => {
    calls.push(`${pid}/${fid}`)
    return { queued: true, fact_id: fid }
  }
  try {
    await openDetail(ENTRY)
    const btn = detailButton('按证据补写')!
    await act(async () => { btn.props.onClick() })
    for (let i = 0; i < 6; i++) {
      await act(async () => { await Promise.resolve() })
    }
    // 确认框按 optional-tools-panel.test.ts 的先例 stub 成 resolve(true)；
    // 代价说明由上一条测试的源码文案断言锁住。这里断言发起入口被以正确的
    // 参数调用。
    assert.deepEqual(calls, ['p_alpha/f_1'], 'the request names the project and the source fact')
  } finally {
    api.backfillFactInProject = saved
  }
})

test('api.backfillFactInProject 的 URL 形状锁在源码上', async () => {
  const source = readFileSync(fileURLToPath(new URL('../src/lib/api.ts', import.meta.url)), 'utf8')
  assert.ok(source.includes('backfillFactInProject'), 'the client method exists')
  assert.match(
    source,
    /backfillFactInProject[\s\S]*?`\/p\/\$\{encodeURIComponent\(projectId\)\}\/api\/facts\/\$\{encodeURIComponent\(factId\)\}\/backfill`/,
    'the request goes to the project-scoped fact endpoint',
  )
})

test('补写后条目回到未核验：核验记录标「旧断言」，不再冒充当前结论', async () => {
  // 条目已到 v2（补写落账），库里的核验记录还绑着 v1：记录保留但不再覆盖。
  await openDetail({
    ...ENTRY,
    review: { verdict: 'pass', notes: '旧结论复核通过', claim_version: 1, created_at: '2026-12-03T00:00:00Z' },
  })
  const text = renderedText(renderer!.root)
  assert.ok(text.includes('核验记录'), 'the review section stays')
  assert.ok(text.includes('旧断言'), 'a stale review is labelled as proving an older assertion')
})

test('绑定当前断言的核验记录不标「旧断言」', async () => {
  await openDetail({
    ...ENTRY,
    review: { verdict: 'pass', notes: '复核通过', claim_version: 2, created_at: '2026-12-03T00:00:00Z' },
  })
  const text = renderedText(renderer!.root)
  assert.ok(!text.includes('旧断言'), 'a current review is not flagged stale')
})

test('发起失败的原因可读地出现在详情里', async () => {
  const saved = api.backfillFactInProject
  api.backfillFactInProject = async () => { throw new Error('这条事实正在复核中') }
  try {
    await openDetail(ENTRY)
    const btn = detailButton('按证据补写')!
    await act(async () => { btn.props.onClick() })
    for (let i = 0; i < 6; i++) {
      await act(async () => { await Promise.resolve() })
    }
    const text = renderedText(renderer!.root)
    assert.ok(text.includes('这条事实正在复核中'), 'the refusal reason is shown verbatim')
  } finally {
    api.backfillFactInProject = saved
  }
})
