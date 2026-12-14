import { after, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import type { SettingsView } from '../src/lib/types.ts'

// MCP 配置迁移到应用目录页后的可见性模型：未配置为「未启用」而不是错误；
// 已配置的服务器显示数量，并说明它是 scan 节点进程级、所有会话共享的注册表。
// 这些是操作员第一次启用 MCP 前需要看到的心智模型，不能因为迁页而丢。

let server: Awaited<ReturnType<typeof createTestServer>>
let McpServersPanel: React.ComponentType<any>
let renderer: ReactTestRenderer | undefined

function settingsView(over: Partial<SettingsView> = {}): SettingsView {
  return {
    base_url: 'http://gw/v1', model: 'm', api_key_set: true, configured: true, path: 'x',
    mcp_servers: undefined, search_has_key: false, search_key_count: 0,
    ...over,
  }
}

function asyncState(data: SettingsView, error?: string): any {
  return {
    data, error, loading: false, refreshing: false, updatedAt: Date.now(),
    reload() {}, setData() {}, revalidate() {},
  }
}

after(async () => {
  await act(async () => { renderer?.unmount() })
  await server?.close()
})

async function mount(data: SettingsView | undefined, error?: string) {
  if (!server) {
    server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
    McpServersPanel = (await server.ssrLoadModule('/src/views/Applications.tsx')).McpServersPanel
  }
  await act(async () => {
    renderer?.unmount()
    renderer = create(React.createElement(McpServersPanel, { settings: asyncState(data as SettingsView, error) }))
  })
  return JSON.stringify(renderer!.toJSON())
}

test('configured MCP servers show their count and the node-wide visibility rule', async () => {
  const text = await mount(settingsView({
    mcp_servers: {
      playwright: { command: 'npx', args: ['-y', '@playwright/mcp'] },
      idamcp: { url: 'https://mcp.example/sse' },
    },
  }))
  assert.ok(text.includes('已配置 2 个'), text)
  assert.ok(text.includes('commander 与 executor 共享这些服务器'), text)
  // 编辑面是逐服务器表单（而不是一整段 JSON）：两行、加行入口与分享片段都在。
  assert.ok(text.includes('服务器 1'), text)
  assert.ok(text.includes('服务器 2'), text)
  assert.ok(text.includes('添加服务器'), text)
  assert.ok(text.includes('分享配置'), text)
})

test('no MCP configuration is shown as disabled instead of an error', async () => {
  const text = await mount(settingsView())
  assert.ok(text.includes('MCP 未启用'), text)
  assert.ok(text.includes('commander 与 executor 共享这些服务器'), text)
  assert.ok(!text.includes('已配置 0 个'), text)
  assert.ok(!text.includes('text-destructive'), text)
})

// 读取失败曾与「没有配置」共用同一个空草稿：徽标写「MCP 未启用」，操作员会
// 以为注册表是空的而去重配。失败必须自报失败，并给重试。
test('a failed settings read says 读取失败 instead of 未启用', async () => {
  const text = await mount(undefined, 'permission denied')
  assert.ok(text.includes('读取失败'), text)
  assert.ok(text.includes('permission denied'), text)
  assert.ok(!text.includes('MCP 未启用'), text)
})
