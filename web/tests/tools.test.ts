import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { commandKind, filterCatalog, filterCommands } from '../src/lib/tools.ts'

test('host command categories follow the protocol and include newly registered tools', () => {
  assert.equal(commandKind({ name: '!new-scanner' }), 'native')
  assert.equal(commandKind({ name: '/skill:custom' }), 'skill')
  assert.equal(commandKind({ name: '/compact' }), 'runtime')
})

test('catalogue search matches descriptions and usage within the selected category', () => {
  const commands = [
    { name: '!new-scanner', description: 'Web discovery', usage: '!new-scanner --target URL' },
    { name: '/skill:recon', description: 'Web discovery' },
  ]
  assert.deepEqual(filterCommands(commands, 'native', ' WEB '), [commands[0]])
  assert.deepEqual(filterCommands(commands, 'native', '--target'), [commands[0]])
  assert.deepEqual(filterCommands(commands, 'skill', 'web'), [commands[1]])
  assert.deepEqual(filterCommands(commands, 'runtime', ''), [])
})

test('全部工具按证据列出，AI 工具没有命令前缀也能搜到', () => {
  const catalog = [
    { name: 'bash', source: 'journal', calls: 120 },
    { name: 'github_search', source: 'journal', calls: 34, description: 'GitHub code search' },
    { name: '/compact', source: 'command', usage: '/compact' },
  ]
  assert.deepEqual(filterCatalog(catalog, '').map((entry) => entry.name), ['bash', 'github_search', '/compact'])
  assert.deepEqual(filterCatalog(catalog, ' GITHUB ').map((entry) => entry.name), ['github_search'])
  assert.deepEqual(filterCatalog(catalog, 'code search').map((entry) => entry.name), ['github_search'])
})

test('工具页默认打开全部工具，并把调用结果渲染在记录里', () => {
  // 失败原因：AI 工具没有 `!`/`/skill:` 前缀，旧版只按宿主命令分类时永远看不到
  // github_search；调用排行只有次数，看不到工具实际返回了什么。
  const source = readFileSync(new URL('../src/views/Toolbox.tsx', import.meta.url), 'utf8')
  assert.match(source, /useState<CommandKind>\('tools'\)/)
  assert.match(source, /label: '全部工具'/)
  assert.match(source, /filterCatalog\(catalog, query\)/)
  assert.match(source, /调用记录/)
  assert.match(source, /call\.result\.slice\(0, 240\)/)
  assert.match(source, /github_search/)
})
