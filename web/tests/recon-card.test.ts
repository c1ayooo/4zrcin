// The recon card's header: the badge and the engine's status sentence must not
// repeat each other. Unconfigured, the sentence「未配置：填入至少
// 一个来源的密钥后，passive 测绘才可用」says it all; the「未配置」badge goes.
// Configured, the badge carries the count and the sentence carries the list.
// The rest of the file pins the card's shape: one row anatomy for every source
// and a card that fills the tab instead of sitting in its left half.
import { after, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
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

test('the card states the online apply path and the clear-key exception', async () => {
  const text = await mount({ hunter_key_set: false, tavily_key_set: false })
  assert.ok(text.includes('保存后在线应用'), text)
  assert.ok(text.includes('清空密钥需重启本机宿主'), text)
})

test('every source shares one row anatomy: label, key field, clear button', async () => {
  // 旧版一张卡里两种行：hunter/tavily 是「标签在上 + 文字清除 + 各自的眼睛」，
  // 引擎来源是「11px 等宽小标签 + 只有图标」，且只有前两行能显示明文。
  // 现在每行都是标签 + 密钥框 + 行尾清除，明文开关只留一个、作用于所有行。
  const text = await mount({
    hunter_key_set: true, tavily_key_set: true,
    source: '已配置：hunter、tavily、fofa',
    sources: [{ name: 'fofa', key_set: true }],
  })
  for (const label of ['Hunter API Key', 'Tavily Key', 'fofa']) {
    assert.ok(text.includes(`"aria-label":"${label}"`), `${label} needs a key field: ${text}`)
    assert.ok(text.includes(`"aria-label":"清除 ${label}"`), `${label} needs the same clear button`)
  }
  assert.equal((text.match(/"aria-label":"显示新输入的密钥"/g) ?? []).length, 1,
    'one reveal toggle for the whole list, not one per row')
})

test('the recon panel fills the tab and groups transport apart from keys', async () => {
  // 旧版把整张卡放在 tab 的两列网格里，1440px 下只占左半列、右侧空着，凭据、
  // 代理、限额顺着一条竖线排。现在卡片占满两列，内部两段并列。
  const source = await readFile(fileURLToPath(new URL('../src/views/Settings.tsx', import.meta.url)), 'utf8')
  const panel = source.slice(source.indexOf('title="测绘源"'), source.indexOf('title="测绘源"') + 320)
  assert.match(panel, /@min-\[70rem\]:col-span-2/, 'the recon card must span both tab columns')
  assert.match(source, /aria-label="来源密钥"/)
  assert.match(source, /aria-label="出网与限额"/)
})
