// 应用目录改成实例能力面后的契约：
// - tab 是 MCP / 技能 / 工具 / 消息，接入清单（办公协作、外部 Agent）不再存在。
// - 工具页只给目录与宿主能力；调用记录留在执行环境的「工具调用」页。
// - 技能页合并实例技能库与宿主声明的 /skill: 命令。
import { after, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined

async function ensureServer() {
  if (!server) server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  return server
}

after(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
  await server?.close()
})

function renderedText(node: any): string {
  if (typeof node === 'string') return node
  return ((node?.children ?? []) as any[]).map(renderedText).join('')
}

function asyncState<T>(data: T): any {
  return {
    data, error: '', loading: false, refreshing: false, updatedAt: Date.now(),
    reload() {}, setData() {}, revalidate() {},
  }
}

const toolsResponse = {
  leaderboard: [{ tool: 'bash', calls: 3, runs: 2, completed: 2, failures: 1 }],
  runs_scanned: 2,
  arsenal: [{ name: 'gogo', version: 'v2', source: 'harness', size: 12 }],
  catalog: [
    { name: 'bash', source: 'journal', calls: 3 },
    { name: '/skill:recon', source: 'command' },
  ],
  recent_calls: [{
    tool: 'bash', run_id: 'r1', at: '2026-01-01T00:00:00Z', call_id: 'c1',
    arguments: 'id', result: 'uid=0(root)', ok: true, duration_ms: 12,
  }],
  tool_roots: [{ path: '/data/.cyber/arsenal', bin: '/data/.cyber/arsenal/bin', source: 'harness', exists: true }],
  tool_roots_note: '按 harness 数据目录规则推导',
}

const runtimeResponse = {
  state: 'connected',
  agent_id: 'a1',
  commands: [
    { name: '!nmap', description: '端口扫描' },
    { name: '/skill:recon', description: '侦察技能', usage: '/skill:recon <target>' },
  ],
  checked_at: '2026-01-01T00:00:00Z',
}

test('应用目录只剩 MCP / 技能 / 工具 / 消息 四个 tab', async () => {
  const s = await ensureServer()
  const { APPLICATIONS_TABS } = await s.ssrLoadModule('/src/views/Applications.tsx')
  assert.deepEqual(APPLICATIONS_TABS.map((tab: any) => [tab.id, tab.label]), [
    ['mcp', 'MCP'],
    ['skills', '技能'],
    ['tools', '工具'],
    ['notifications', '消息'],
  ])
})

test('接入清单不再出现：没有办公协作、外部 Agent 与卡片换算', () => {
  const source = readFileSync(new URL('../src/views/Applications.tsx', import.meta.url), 'utf8')
  assert.doesNotMatch(source, /办公协作/)
  assert.doesNotMatch(source, /外部 Agent/)
  assert.doesNotMatch(source, /CatalogView|AppCard|appsHref/)
  assert.doesNotMatch(source, /'apps'/)
})

test('工具页是目录，调用记录只出现在执行环境的工具调用页', async () => {
  const s = await ensureServer()
  const { ToolDirectoryView } = await s.ssrLoadModule('/src/views/ToolDirectory.tsx')
  const { ToolCallsView } = await s.ssrLoadModule('/src/views/ToolCalls.tsx')

  await act(async () => {
    renderer = create(React.createElement(ToolDirectoryView, {
      data: asyncState(toolsResponse),
      runtime: asyncState(runtimeResponse),
    }))
  })
  const directory = renderedText(renderer!.toJSON())
  assert.ok(directory.includes('全部工具'), directory)
  assert.ok(directory.includes('gogo'), '目录列出本机工具文件')
  assert.ok(directory.includes('/skill:recon'), '全部工具包含宿主声明的技能命令')
  assert.ok(!directory.includes('运行 r1'), '实例目录不渲染调用记录行')
  assert.ok(!directory.includes('uid=0(root)'), '实例目录不渲染调用结果')

  await act(async () => {
    renderer!.unmount()
    renderer = create(React.createElement(ToolCallsView, { data: asyncState(toolsResponse) }))
  })
  const calls = renderedText(renderer!.toJSON())
  assert.ok(calls.includes('调用记录'), calls)
  assert.ok(calls.includes('uid=0(root)'), '调用记录带结果预览')
  assert.ok(calls.includes('项目调用排行'), calls)
})

test('技能页的宿主部分只列 /skill: 命令', async () => {
  const s = await ensureServer()
  const { HostSkillsView } = await s.ssrLoadModule('/src/views/Skills.tsx')
  await act(async () => {
    renderer = create(React.createElement(HostSkillsView, {
      runtime: asyncState(runtimeResponse),
      query: '',
      onQuery() {},
    }))
  })
  const text = renderedText(renderer!.toJSON())
  assert.ok(text.includes('/skill:recon'), text)
  assert.ok(!text.includes('!nmap'), '原生命令不属于技能页')
})

test('执行环境以工具调用取代工具与能力，旧链接跳到应用目录', () => {
  const runtime = readFileSync(new URL('../src/views/ExecutionEnv.tsx', import.meta.url), 'utf8')
  assert.match(runtime, /label: '工具调用'/)
  assert.match(runtime, /<ToolCalls \/>/)
  assert.doesNotMatch(runtime, /toolbox|工具与能力/)

  const shell = readFileSync(new URL('../src/views/GraphView.tsx', import.meta.url), 'utf8')
  // 带上当前项目：应用目录在实例面，工具目录却按项目读取。
  assert.match(shell, /window\.location\.replace\('\/g\/\?view=apps&tab=tools&project=' \+ encodeURIComponent\(projectID\(\)\)\)/)
  assert.match(shell, /legacy === 'toolbox'/)
})
