// 版本与更新页头小标 + 设置面板契约。
//
// 失败原因（两条都来自真实运行）：
//   1. 页头小标曾经打算按页渲染，七个全局页各挂一份，漏一个就有一页不提示；
//      现在外壳只注入一处 `GlobalChromeContext`，`Page` 留固定槽渲染。
//   2. 检查失败时小标曾经显示「已是最新」，把上游失败伪装成没有更新；现在
//      小标对失败静默，原始原因只在设置面板上屏。产物只下载校验，不声称
//      停机/替换/重启已经发生——那归部署流程。
// 边界：源码契约锁注入点与静默规则，渲染锁面板展示与两个动作的去向。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { installFormElementShim } from './helpers/dom.ts'

interface Node {
  type: string | ((props: unknown) => unknown)
  props: Record<string, unknown>
  children: (Node | string)[] | null
}

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let SettingsPage: any, ConfirmProvider: any, api: any
const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const originalDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')

function renderedText(node: Node | string): string {
  if (typeof node === 'string') return node
  return ((node.children ?? []) as (Node | string)[]).map(renderedText).join('')
}

async function mountUpdate(check: Record<string, unknown>) {
  api.settings = async () => ({ base_url: '', model: '', api_key_set: false, configured: false, path: '' })
  api.runtimeSettings = async () => ({ auxiliary_concurrency: 1, max_auxiliary_concurrency: 8, max_runs: null, max_workers: null })
  api.llmRoute = async () => ({ connections: [], keys: [], run: {}, managed: false, current: { configured: false } })
  api.updateCheck = async () => check
  api.updatePrepare = async () => ({ ...check, state: 'update_available', prepared: '/data/update/staging/zrcin-linux-amd64', verified: true })
  await act(async () => {
    renderer = create(React.createElement(ConfirmProvider, null, React.createElement(SettingsPage, { tab: 'update' })))
  })
  await act(async () => { await new Promise(resolve => setTimeout(resolve, 20)) })
  return renderer!.root.findByProps({ 'data-testid': 'version-update' }) as Node
}

before(async () => {
  installFormElementShim()
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  SettingsPage = (await server.ssrLoadModule('/src/views/Settings.tsx')).SettingsPage
  ConfirmProvider = (await server.ssrLoadModule('@cyber/ui')).ConfirmProvider
  ;({ api } = await server.ssrLoadModule('/src/lib/api.ts'))
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      location: { pathname: '/g/', search: '', hash: '', origin: 'http://console.test' },
      sessionStorage: { getItem: () => null, setItem: () => {} },
      addEventListener() {}, removeEventListener() {},
      setInterval, clearInterval, setTimeout, clearTimeout,
      requestAnimationFrame: (cb: (now: number) => void) => setTimeout(() => cb(performance.now()), 0) as unknown as number,
      cancelAnimationFrame: (id: number) => clearTimeout(id),
    },
  })
  Object.defineProperty(globalThis, 'document', { configurable: true, value: { visibilityState: 'visible', addEventListener() {}, removeEventListener() {} } })
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
})

after(async () => {
  if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  if (originalDocument) Object.defineProperty(globalThis, 'document', originalDocument)
  else Reflect.deleteProperty(globalThis, 'document')
  await server?.close()
})

test('the header badge is injected once by the shell and stays silent on failure', async () => {
  const page = await readFile(fileURLToPath(new URL('../src/components/Page.tsx', import.meta.url)), 'utf8')
  const shell = await readFile(fileURLToPath(new URL('../src/views/GlobalShell.tsx', import.meta.url)), 'utf8')

  assert.ok(page.includes('GlobalChromeContext'), 'Page reserves a global header slot')
  assert.ok(page.includes('data-testid="global-header-badge"'), 'the slot has a stable test handle')
  assert.ok(shell.includes('<GlobalChromeContext.Provider value={headerChrome}>'), 'the shell injects one slot for every page')
  // 槽位先写当前构建（一次 api.version），更新标只追加在它后面。
  assert.match(shell, /useLoad\(api\.version, \[\]\)/, 'the shell reads the running build once')
  assert.ok(shell.includes('data-testid="global-version"'), 'the build identity has a stable test handle')
  // 失败不伪装成「已是最新」：只有一个 warning 分支和一个 verified 分支。
  assert.match(shell, /update\.data\?\.state === 'update_available'/, 'badge shows only for a real update')
  assert.match(shell, /update\.data\?\.verified/, 'the other badge state is a verified artifact')
  assert.doesNotMatch(shell, /check_failed[\s\S]{0,40}已是最新/, 'a failed check never claims up to date')
  assert.match(shell, /navigate\('\/g\/\?view=settings&tab=update'\)/, 'the badge deep-links to the update tab')
})

test('the update tab is parsed by the shell so the badge link lands on it', async () => {
  const shell = await readFile(fileURLToPath(new URL('../src/views/GlobalShell.tsx', import.meta.url)), 'utf8')
  const settings = await readFile(fileURLToPath(new URL('../src/views/Settings.tsx', import.meta.url)), 'utf8')
  assert.match(shell, /'update'/ , 'the shell knows the update tab id')
  assert.match(shell, /<SettingsPage tab=\{settingsTab\} onTab=\{selectSettingsTab\} \/>/, 'tab state flows into the settings page')
  assert.match(settings, /id: 'update', label: '版本与更新'/, 'the settings page renders the tab')
  assert.match(settings, /id="settings-panel-update"/, 'the panel id matches the tab')
})

test('the panel shows current build, latest release and release notes', async () => {
  const panel = await mountUpdate({
    state: 'update_available', update_available: true,
    current: { tag: 'v1.0.0', commit: 'abc123', build_time: '2026-12-01T00:00:00Z', dirty: false },
    latest: { tag: 'v1.1.0', url: 'https://github.com/c1ayooo/4zrcin/releases/tag/v1.1.0', published_at: '2026-12-10T00:00:00Z', notes: 'release body text' },
    checked_at: '2026-12-12T00:00:00Z',
  })
  const text = renderedText(panel as unknown as Node)
  assert.match(text, /当前构建/, text)
  assert.match(text, /v1\.0\.0/, 'current tag')
  assert.match(text, /abc123/, 'current commit')
  assert.match(text, /v1\.1\.0/, 'latest tag')
  assert.match(text, /release body text/, 'release notes')
})

test('a failed check shows its raw reason and not a fabricated up-to-date', async () => {
  const panel = await mountUpdate({
    state: 'check_failed', update_available: false,
    current: { tag: 'dev' }, reason: 'GitHub 502: upstream refused',
  })
  const text = renderedText(panel as unknown as Node)
  assert.match(text, /GitHub 502: upstream refused/, 'upstream reason is shown verbatim')
  assert.doesNotMatch(text, /已是最新/, 'a failed check is never rendered as up to date')
  assert.match(text, /开发版本/, 'dev build is labelled as dev')
})

test('the prepare action stops at checksum verification and claims no restart', async () => {
  const panel = await mountUpdate({
    state: 'update_available', update_available: true,
    current: { tag: 'v1.0.0' }, latest: { tag: 'v1.1.0' },
  })
  const text = renderedText(panel as unknown as Node)
  assert.match(text, /检查更新/, 'refresh action present')
  assert.match(text, /下载并校验/, 'prepare action present')
  assert.match(text, /替换与重启由部署流程执行/, 'the panel does not claim apply/restart')
  assert.doesNotMatch(text, /已重启/, 'no restart is claimed')
})
