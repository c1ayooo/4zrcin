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

test('工具目录默认打开全部工具，调用记录留在执行环境的工具调用页', () => {
  // 失败原因：AI 工具没有 `!`/`/skill:` 前缀，旧版只按宿主命令分类时永远看不到
  // github_search；调用排行只有次数，看不到工具实际返回了什么。目录与记录分属
  // 实例页和项目页，两个断言各自锁住一个页面，不要求同一文件里都有。
  const directory = readFileSync(new URL('../src/views/ToolDirectory.tsx', import.meta.url), 'utf8')
  assert.match(directory, /useState<CommandKind>\('tools'\)/)
  assert.match(directory, /label: '全部工具'/)
  assert.match(directory, /filterCatalog\(catalog, query\)/)
  assert.match(directory, /github_search/)
  assert.doesNotMatch(directory, /call\.result/, '实例目录不渲染项目调用结果')

  const calls = readFileSync(new URL('../src/views/ToolCalls.tsx', import.meta.url), 'utf8')
  assert.match(calls, /调用记录/)
  // 每条记录可展开：参数与完整结果都在详情里，summary 只留一行概况。
  assert.match(calls, /<details [^>]*data-testid="tool-call-record"/)
  assert.match(calls, /prettyArguments\(call\.arguments\)/)
  assert.match(calls, /\{call\.result\}/)
  assert.match(calls, /项目调用排行/)
})
