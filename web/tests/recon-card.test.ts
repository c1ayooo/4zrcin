// The recon card's header: the badge and the engine's status sentence must not
// repeat each other. Unconfigured, the sentence「未配置：填入至少
// 一个来源的密钥后，passive 测绘才可用」says it all; the「未配置」badge goes.
// Configured, the badge carries the count and the sentence carries the list.
import { after, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { installFormElementShim } from './helpers/dom.ts'

installFormElementShim()
import type { SettingsView } from '../src/lib/types.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let ReconCard: React.ComponentType<any>
let renderer: ReactTestRenderer | undefined

function settingsView(recon: SettingsView['recon']): SettingsView {
  return {
    base_url: 'http://gw/v1', model: 'm', provider: 'openai', api_key_set: true, configured: true,
    path: 'x', context_window: 0, max_tokens: 0,
    recon,
  }
}

function asyncState(data: SettingsView): any {
  return {
    data, error: undefined, loading: false, refreshing: false, updatedAt: Date.now(),
    reload() {}, setData(next: SettingsView) { this.data = next }, revalidate() {},
  }
}

after(async () => {
  await act(async () => { renderer?.unmount() })
  await server?.close()
})

async function mount(recon: SettingsView['recon']) {
  if (!server) {
    server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
    ReconCard = (await server.ssrLoadModule('/src/views/Settings.tsx')).ReconCard
  }
  await act(async () => {
    renderer?.unmount()
    renderer = create(React.createElement(ReconCard, { settings: asyncState(settingsView(recon)) }))
  })
  return JSON.stringify(renderer!.toJSON())
}

test('unconfigured: the sentence stands alone, no repeating badge', async () => {
  const text = await mount({
    hunter_key_set: false, tavily_key_set: false,
    source: '未配置：填入至少一个来源的密钥后，passive 测绘才可用',
  })
  assert.ok(text.includes('未配置：填入至少一个来源的密钥后'), text)
  // 徽章的整段 children 恰好是「未配置」才算在；状态句里的前缀不算。
  assert.ok(!text.includes('"children":["未配置"]'), `the bare badge must not come back: ${text}`)
})

test('configured: the badge counts the sources next to the engine list', async () => {
  const text = await mount({
    hunter_key_set: true, tavily_key_set: false,
    source: '已配置：hunter',
    sources: [{ name: 'fofa', key_set: false }],
  })
  // 「已配置 {n} 个来源」渲染成三段 children（文本/数字/文本）。
  assert.match(text, /"children":\["已配置 ","1"," 个来源"\]/)
  assert.ok(text.includes('已配置：hunter'), text)
})
