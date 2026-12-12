// 应用目录卡片的落地契约（2026-12-12 修正）：
// - 办公协作卡的按钮不再是无处理器的死按钮：它带着平台落到通知 tab，
//   通知 tab 据 `?im=` 定位到该平台的 IM 卡片；卡片自身显示 IM 的连接状态。
// - 外部 Agent 卡不宣称本实例有对外 MCP 端点（没有），只指向 scan 节点的
//   MCP 服务器注册表，并在区标题上给出注册表的真实数量/读取失败。
// - `?im=` 只认三个办公协作平台，坏值按「没有指定」处理，不猜别的平台。
import { after, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { installFormElementShim } from './helpers/dom.ts'
import type { IMConfigView, SettingsView } from '../src/lib/types.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let CatalogView: React.ComponentType<any>
let renderer: ReactTestRenderer | undefined
async function ensureServer() {
  if (!server) {
    server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
    CatalogView = (await server.ssrLoadModule('/src/views/Applications.tsx')).CatalogView
  }
}

after(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
  await server?.close()
})

function renderedText(node: any): string {
  if (typeof node === 'string') return node
  return ((node?.children ?? []) as any[]).map(renderedText).join('')
}

function asyncState<T>(data: T | undefined, error?: string): any {
  return {
    data, error, loading: false, refreshing: false, updatedAt: Date.now(),
    reload() {}, setData() {}, revalidate() {},
  }
}

function imView(over: Partial<IMConfigView> = {}): IMConfigView {
  const platform = { enabled: false }
  return {
    feishu: { ...platform }, dingtalk: { ...platform }, telegram: { ...platform }, wecom: { ...platform },
    bindings: {}, status: {}, projects: [],
    ...over,
  } as IMConfigView
}

function settingsView(over: Partial<SettingsView> = {}): SettingsView {
  return {
    base_url: 'http://gw/v1', model: 'm', api_key_set: true, configured: true, path: 'x',
    mcp_servers: undefined, search_has_key: false, search_key_count: 0,
    ...over,
  }
}

async function mount(im: any, settings: any, onOpen: (app: any) => void) {
  await ensureServer()
  await act(async () => {
    renderer?.unmount()
    renderer = create(React.createElement(CatalogView, { im, settings, onOpen }))
  })
  return renderer!
}

test('办公协作卡显示 IM 状态，按钮带着平台落到通知 tab', async () => {
  const opened: any[] = []
  const root = await mount(
    asyncState(imView({
      feishu: { enabled: true } as any,
      status: { feishu: '连接中' },
    })),
    asyncState(settingsView()),
    (app) => opened.push(app),
  )
  const text = renderedText(root.toJSON())
  assert.ok(text.includes('已连接'), text)
  assert.ok(text.includes('未启用'), text)

  const buttons = root.root.findAllByType('button').filter((node) => renderedText(node).includes('配置接入'))
  assert.equal(buttons.length, 3, '三个办公协作卡各有一个可点的配置按钮')
  await act(async () => { buttons[0]!.props.onClick() })
  assert.equal(opened.length, 1, '点击真的调用了落地回调，不再是死按钮')
  assert.equal(opened[0].id, 'feishu')
  assert.equal(opened[0].platform, 'feishu')
  const { appsHref } = await server.ssrLoadModule('/src/lib/app-catalog.ts')
  assert.equal(appsHref(opened[0]), '/g/?view=apps&tab=notifications&im=feishu')
})

test('外部 Agent 卡指向 MCP 注册表，区标题给出注册表真实数量', async () => {
  const opened: any[] = []
  const root = await mount(
    asyncState(imView()),
    asyncState(settingsView({
      mcp_servers: {
        playwright: { command: 'npx', args: ['-y', '@playwright/mcp'] },
        idamcp: { url: 'https://mcp.example/sse' },
      },
    })),
    (app) => opened.push(app),
  )
  const text = renderedText(root.toJSON())
  assert.ok(text.includes('注册表 2 个服务器'), text)
  // 不再出现「读账本事实」这类本实例没有对外端点的说法。
  assert.ok(!text.includes('读账本事实'), text)

  const buttons = root.root.findAllByType('button').filter((node) => renderedText(node).includes('MCP 配置'))
  assert.ok(buttons.length >= 12, '外部 Agent 卡都有可点的 MCP 入口')
  await act(async () => { buttons[0]!.props.onClick() })
  const { appsHref } = await server.ssrLoadModule('/src/lib/app-catalog.ts')
  assert.equal(appsHref(opened[0]), '/g/?view=apps&tab=mcp')
})

test('注册表与 IM 读取失败都说失败，不冒充 0 或空状态', async () => {
  const root = await mount(
    asyncState(imView(), 'HTTP 500'),
    asyncState(undefined, '连接被拒绝'),
    () => {},
  )
  const text = renderedText(root.toJSON())
  assert.ok(text.includes('注册表读取失败'), text)
  assert.ok(text.includes('连接状态读取失败'), text)
})

test('?im= 只认办公协作平台', async () => {
  const { imFocus } = await server.ssrLoadModule('/src/lib/app-catalog.ts')
  assert.equal(imFocus('feishu'), 'feishu')
  assert.equal(imFocus('dingtalk'), 'dingtalk')
  assert.equal(imFocus('wecom'), 'wecom')
  assert.equal(imFocus('telegram'), null)
  assert.equal(imFocus(''), null)
  assert.equal(imFocus(null), null)
})

test('通知 tab 按 ?im= 高亮对应平台的 IM 卡片，其它平台不动', async () => {
  installFormElementShim()
  await ensureServer()
  const api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  api.notifyMeta = async () => ({
    enabled: true, base_url: '', digest_minutes: 30,
    event_kinds: [], channel_kinds: [], event_details: {},
    stats: { pending: 0, sent: 0, failed: 0, dropped: 0 },
  })
  api.notifyChannels = async () => []
  api.notifyDeliveries = async () => []
  api.notifyIM = async () => imView({ wecom: { enabled: true } as any, status: { wecom: '等待回调' } })
  const Notifications = (await server.ssrLoadModule('/src/views/Notifications.tsx')).Notifications
  const ConfirmProvider = (await server.ssrLoadModule('@cyber/ui')).ConfirmProvider
  await act(async () => {
    renderer?.unmount()
    renderer = create(React.createElement(ConfirmProvider, null, React.createElement(Notifications, { focus: 'wecom' })))
  })
  // 数据到达 → 草稿初始化 → 定位 effect，三段都在微任务里，逐拍推进。
  for (let i = 0; i < 3; i += 1) {
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)) })
  }

  const highlighted = renderer!
    .root
    .findAll((node) => typeof node.props?.className === 'string' && node.props.className.includes('ring-2 ring-ring/60'))
  assert.equal(highlighted.length, 1, '只高亮被点的那一个平台')
  assert.ok(renderedText(highlighted[0]).includes('企业微信'), renderedText(highlighted[0]))
  assert.ok(renderedText(highlighted[0]).includes('Corp ID'), renderedText(highlighted[0]))
})

