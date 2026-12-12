// MCP 配置表单的复现测试。
//
// 失败原因：注册表原来只有一个 JSON 文本框，操作员看不出 command/url 互斥、
// 参数与环境变量怎么分行，保存失败也只能对着整段 JSON 找问题。改成逐服务器
// 表单后，表单必须与 PUT 契约保持同一形状，且不能把两种「空工具列表」状态
// （nil = 挂载全部，[] = 一个也不挂载）坍缩成一种。
// 边界：空行、别名缺失/重复、KEY=VALUE 写坏、非整数超时、掩码密钥 ***。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { blankMcpRow, buildMcpServers, mcpFormRows, mcpShareJSON } from '../src/lib/mcp-form.ts'
import type { MCPServerConfig } from '../src/lib/types.ts'

const saved: Record<string, MCPServerConfig> = {
  playwright: { command: 'npx', args: ['-y', '@playwright/mcp'], tools: null },
  idamcp: {
    url: 'https://mcp.example/sse',
    headers: { Authorization: 'Bearer ***' },
    tools: ['search'],
    startupTimeoutSeconds: 15,
    timeoutSeconds: 60,
  },
}

test('已保存的注册表读成表单再提交，形状不变', () => {
  const rows = mcpFormRows(saved)
  assert.equal(rows.length, 2)
  assert.equal(rows[0].mode, 'command')
  assert.equal(rows[0].args, '-y\n@playwright/mcp')
  assert.equal(rows[0].toolsMode, 'all')
  assert.equal(rows[1].mode, 'url')
  assert.equal(rows[1].headers, 'Authorization=Bearer ***')
  assert.equal(rows[1].toolsMode, 'only')
  assert.deepEqual(buildMcpServers(rows).value, saved)
})

test('「全部工具」写 null（继承全部），「指定工具」留空写 []（一个也不挂载）', () => {
  const all = { ...blankMcpRow('a'), alias: 'all', command: 'npx' }
  const none = { ...blankMcpRow('b'), alias: 'none', command: 'npx', toolsMode: 'only' as const }
  const built = buildMcpServers([all, none])
  assert.deepEqual(built.value, {
    all: { command: 'npx', tools: null },
    none: { command: 'npx', tools: [] },
  })
})

test('新加的空行不提交，别名缺失的行在行内报错', () => {
  const valid = { ...blankMcpRow('a'), alias: 'ok', command: 'npx' }
  const built = buildMcpServers([valid, blankMcpRow('new-1')])
  assert.deepEqual(built.value, { ok: { command: 'npx', tools: null } })

  const nameless = { ...blankMcpRow('b'), command: 'npx' }
  const problem = buildMcpServers([nameless])
  assert.equal(problem.value, null)
  assert.equal(problem.problem?.rowKey, 'b')
  assert.match(problem.problem?.message ?? '', /别名/)
})

test('重复别名只拒绝后一行', () => {
  const first = { ...blankMcpRow('a'), alias: 'same', command: 'npx' }
  const second = { ...blankMcpRow('b'), alias: 'same', command: 'npx' }
  const built = buildMcpServers([first, second])
  assert.equal(built.value, null)
  assert.equal(built.problem?.rowKey, 'b')
  assert.match(built.problem?.message ?? '', /重复/)
})

test('环境变量与请求头按 KEY=VALUE 逐行解析，写坏的行指名报错', () => {
  const command = {
    ...blankMcpRow('a'),
    alias: 'cmd',
    command: 'npx',
    env: 'API_KEY=abc\nDEBUG=1',
  }
  assert.deepEqual(buildMcpServers([command]).value, {
    cmd: { command: 'npx', env: { API_KEY: 'abc', DEBUG: '1' }, tools: null },
  })

  const brokenEnv = { ...command, env: 'NO_EQUALS' }
  const envProblem = buildMcpServers([brokenEnv])
  assert.equal(envProblem.problem?.rowKey, 'a')
  assert.match(envProblem.problem?.message ?? '', /KEY=VALUE/)

  const remote = { ...blankMcpRow('b'), alias: 'r', mode: 'url' as const, url: 'https://mcp.example/sse', headers: 'X=1\nbad' }
  const headerProblem = buildMcpServers([remote])
  assert.equal(headerProblem.problem?.rowKey, 'b')
  assert.match(headerProblem.problem?.message ?? '', /请求头/)
})

test('超时只接受非负整数秒', () => {
  const row = { ...blankMcpRow('a'), alias: 't', command: 'npx', startupTimeout: '1.5' }
  const built = buildMcpServers([row])
  assert.equal(built.value, null)
  assert.equal(built.problem?.rowKey, 'a')
  assert.match(built.problem?.message ?? '', /非负整数/)
})

test('URL 形状仍走同一份校验：非 HTTP(S) 在页级报错', () => {
  const row = { ...blankMcpRow('a'), alias: 'u', mode: 'url' as const, url: 'ftp://mcp.example/sse' }
  const built = buildMcpServers([row])
  assert.equal(built.value, null)
  assert.equal(built.problem, undefined)
  assert.match(built.error ?? '', /HTTP\(S\)/)
})

test('分享片段是可直接复用的 mcpServers JSON', () => {
  const built = buildMcpServers(mcpFormRows({ one: { command: 'npx', tools: null } }))
  const text = mcpShareJSON(built.value!)
  assert.equal(JSON.parse(text).one.command, 'npx')
  assert.match(text, /"one": \{/)
})
