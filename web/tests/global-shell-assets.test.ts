// 资产库是项目所属的（docs/assets.md）：全局导航不再有「资产库」这一项，
// /g/?view=assets 这种旧深链接落到默认页（态势），而不是一个还读实例库的
// 全局页。此前全局壳有 8 项导航与对应的 PAGE_LOADERS / 渲染分支；撤掉入口
// 后，任何遗漏（导航项还在、加载器还在、渲染分支还在）都会在这里现形。
// 通知中心后来并入应用目录，导航收成 7 项，旧 ?view=notifications 做别名。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { confirmYesPlugin } from './helpers/confirm-yes.ts'
import { installFormElementShim } from './helpers/dom.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let GlobalShell: React.ComponentType
let api: any
const storage = new Map<string, string>()

function renderedText(node: any): string {
  if (typeof node === 'string') return node
  return ((node?.children ?? []) as any[]).map(renderedText).join('')
}

async function renderShell(search: string): Promise<string> {
  window.location.search = search
  await act(async () => {
    renderer?.unmount()
    renderer = create(React.createElement(GlobalShell))
  })
  // 懒加载的分片与页面自己的数据加载各让一轮。
  for (let i = 0; i < 4; i++) await act(async () => { await new Promise(resolve => setTimeout(resolve, 30)) })
  return renderedText(renderer!.toJSON())
}

before(async () => {
  installFormElementShim()
  // 全局壳 lazy 挂载漏洞库页：VulnSheet 的「按证据补写」走 useConfirm，测试
  // DOM shim 开不了 Radix portal，确认框 stub 成 resolve(true)（helpers/confirm-yes.ts）。
  server = await createTestServer({
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [{ ...confirmYesPlugin }],
  })
  GlobalShell = (await server.ssrLoadModule('/src/views/GlobalShell.tsx')).GlobalShell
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

test('全局壳：导航没有「资产库」，view=assets 落到态势而不是库页', async () => {
  api.projectIndex = async () => ({ projects: [], skipped_projects: [] })
  api.fleet = async () => ({ projects: [] })

  const text = await renderShell('?view=assets')

  assert.ok(!text.includes('资产库'), '全局导航不应再有资产库入口')
  assert.ok(!text.includes('库里还没有资产'), 'view=assets 不该落到资产库页')
  assert.ok(!text.includes('模型连接'), 'view=assets 也不该落到设置页（兜底分支错位）')
})

test('全局壳：相邻导航项的落点不变', async () => {
  api.projectIndex = async () => ({ projects: [], skipped_projects: [] })
  api.vulns = async () => ({ vulns: [], total: 0, matched: 0 })

  const vulns = await renderShell('?view=vulns')
  assert.ok(!vulns.includes('库里还没有资产'), 'view=vulns 不该落到资产库')
  assert.ok(!vulns.includes('模型连接'), 'view=vulns 不该落到设置页')

  const fleet = await renderShell('?view=fleet')
  assert.ok(!fleet.includes('库里还没有资产'), 'view=fleet 不该落到资产库')
})

// 应用目录从项目壳升为实例级页面（MCP 注册表按 scan 节点共享，不属于任何
// engagement）。它曾经是项目壳的第 16 项、全局壳没有入口，操作员在 /g/ 里
// 点不开。这条测试钉住四件事：导航项在、加载器与渲染分支在、工具 tab 在、
// MCP 面板在 `?tab=mcp` 下可达——只加导航项不加分支会落到设置页，只加分支
// 不加导航项则点不到。
//
// 工具目录按项目读取（/p/<项目>/api/tools），实例面没有这条路由：它曾经在
// 没选项目时直接请求 /api/tools，每 10 秒收一个 404。没选项目时只给选项目的
// 控件，不发请求；带了项目才读目录。
test('全局壳：应用目录是实例级页面，工具目录选定项目后才读取', async () => {
  const requested: string[] = []
  api.projectIndex = async () => ({ projects: [{ id: 'p_x', name: '示例项目', created: '', intents: 0, facts: 0, evidence: 0 }], skipped_projects: [] })
  api.fleet = async () => ({ projects: [] })
  api.settings = async () => ({
    base_url: '', model: '', api_key_set: false, configured: false, path: '',
    mcp_servers: undefined, search_has_key: false, search_key_count: 0,
  })
  api.tools = async (project?: string) => {
    requested.push(`tools:${project ?? ''}`)
    return { leaderboard: [], runs_scanned: 0, arsenal: [], catalog: [], recent_calls: [], tool_roots: [] }
  }
  api.runtimeTools = async (project?: string) => {
    requested.push(`runtime:${project ?? ''}`)
    return { state: 'unavailable', commands: [], checked_at: '' }
  }

  const text = await renderShell('?view=apps')

  assert.ok(text.includes('应用目录'), text)
  assert.ok(text.includes('选一个项目'), '没选项目时先选项目')
  assert.ok(!text.includes('宿主能力目录'), '没选项目时不渲染目录')
  assert.deepEqual(requested, [], '没选项目时不请求工具目录')
  assert.ok(text.includes('MCP'), text)
  assert.ok(!text.includes('MCP 服务器配置'), '默认工具 tab 不该同时渲染 MCP 面板')
  assert.ok(!text.includes('外部 Agent'), '接入清单已删除')

  // 旧工具箱书签从项目壳跳过来时带着 ?project=：直接读那个项目的目录。
  const picked = await renderShell('?view=apps&project=p_x')
  assert.ok(picked.includes('宿主能力目录'), picked)
  assert.deepEqual([...new Set(requested)].sort(), ['runtime:p_x', 'tools:p_x'])

  const mcp = await renderShell('?view=apps&tab=mcp')
  assert.ok(mcp.includes('MCP 服务器配置'), 'tab=mcp 应渲染表单面板')
  assert.ok(mcp.includes('添加服务器'), mcp)
  assert.ok(mcp.includes('分享配置'), mcp)

  // 旧 ?tab=apps（接入清单）不再是合法值，退回默认工具 tab 而不是空页。
  const legacy = await renderShell('?view=apps&tab=apps&project=p_x')
  assert.ok(legacy.includes('宿主能力目录'), legacy)
})

test('全局壳：通知中心并入应用目录，旧 view=notifications 落到消息 tab', async () => {
  api.projectIndex = async () => ({ projects: [], skipped_projects: [] })
  api.fleet = async () => ({ projects: [] })
  api.notifyMeta = async () => ({
    enabled: true, base_url: '', digest_minutes: 30,
    stats: { pending: 0, sent: 0, failed: 0, dropped: 0 },
    event_kinds: [], channel_kinds: [], event_details: {},
  })
  // api.notifyChannels 已 unwrap 成数组，mock 必须同形。
  api.notifyChannels = async () => []
  api.notifyDeliveries = async () => ({ deliveries: [] })

  const text = await renderShell('?view=notifications')
  assert.ok(text.includes('应用目录'), '旧路由落进应用目录')
  assert.ok(text.includes('通知通道'), text)
  assert.ok(text.includes('全局设置'), text)
  assert.ok(!text.includes('外部 Agent'), '消息 tab 不该同时渲染接入清单')

  const shell = await renderShell('?view=apps')
  assert.ok(!shell.includes('通知中心'), '全局导航不再单列通知中心')
  const tab = await renderShell('?view=apps&tab=notifications')
  assert.ok(tab.includes('通知通道'), 'tab=notifications 直达消息面板')
})
