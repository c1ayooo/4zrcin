// 执行环境合并回归：节点页与执行器页曾把同一台机器列两遍（登记/凭据在
// executors.json，在线/绑定在 nodes.json），界面因此出现「节点」与「执行器」
// 两个 tab 和两套说法。失败原因：任何一处把 nodes tab 加回来、把旧链接指回
// 不存在的 tab，或让未登记的执行器（cyber-audit、手工 join 的 scan）从列表
// 里消失，都会重现这次混乱。边界：只锁 tab 表、别名与页面数据源，不锁卡片
// 的具体排版。
import test from 'node:test'
import assert from 'node:assert/strict'
import { existsSync, readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'

const env = readFileSync(new URL('../src/views/ExecutionEnv.tsx', import.meta.url), 'utf8')
const shell = readFileSync(new URL('../src/views/GraphView.tsx', import.meta.url), 'utf8')
const page = readFileSync(new URL('../src/views/Executors.tsx', import.meta.url), 'utf8')

test('执行环境只有一个执行器 tab，节点不再是页级 tab', () => {
  assert.doesNotMatch(env, /id: 'nodes'/)
  assert.match(env, /id: 'executors', label: '执行器'/)
  assert.doesNotMatch(env, /<Nodes\b/)
})

test('旧 ?view=nodes 与 ?view=executors 都落到执行器 tab', () => {
  assert.match(shell, /nodes: \{ view: 'runtime', tab: 'executors' \}/)
  assert.match(shell, /executors: \{ view: 'runtime', tab: 'executors' \}/)
  assert.match(shell, /runtime: \{ tabs: RUNTIME_TABS, default: 'executors' \}/)
})

test('执行器页同时读登记与节点快照，未登记的执行器仍出卡', () => {
  assert.match(page, /usePoll\(api\.executors/)
  assert.match(page, /usePoll\(api\.nodes/)
  assert.match(page, /unregistered/)
  assert.match(page, /cyber-audit/)
})

test('界面文案不再用「执行节点」指机器，机器只叫执行器', () => {
  const root = new URL('../src/', import.meta.url).pathname
  const bad = /执行节点|节点程序|默认节点|节点连回|节点 shell/
  const hits: string[] = []
  const walk = (dir: string) => {
    for (const entry of readdirSync(dir, { withFileTypes: true })) {
      const path = join(dir, entry.name)
      if (entry.isDirectory()) walk(path)
      else if (entry.name.endsWith('.tsx') || entry.name.endsWith('.ts')) {
        if (bad.test(readFileSync(path, 'utf8'))) hits.push(path.replace(root, ''))
      }
    }
  }
  walk(root)
  assert.deepEqual(hits, [], `这些文件仍在用旧说法指机器：${hits.join(', ')}`)
})

test('执行器卡一行两个，本机与远端同处一个网格', () => {
  assert.match(page, /grid grid-cols-1 items-stretch gap-4 @3xl:grid-cols-2/)
  assert.doesNotMatch(page, /xl:grid-cols-3/, '执行器不再三列铺满')
  assert.match(page, /<ul role="list" aria-label="执行器"/)
  assert.match(page, /<ul role="list"[\s\S]{0,600}<LocalExecutorCard/, '本机卡也在同一列表里')
})

test('每张卡都有资源占用段，远端用 — 加原因而不是编造数值', () => {
  assert.match(page, /function ResourceMeters/)
  assert.match(page, /远端执行器还不向控制面上报资源用量/)
  assert.match(page, /一次性进程不常驻，不上报资源用量/)
  assert.match(page, /label="CPU"/)
})

test('没有读数的表盘画虚线并写 —，不冒充 0%', () => {
  const gauge = readFileSync(new URL('../src/components/ResourceGauge.tsx', import.meta.url), 'utf8')
  assert.match(page, /<ResourceGauge key=\{label\} label=\{label\} percent=\{null\}/, '远端三格走无读数表盘')
  assert.match(gauge, /percent: number \| null/)
  assert.match(gauge, /strokeDasharray=\{empty \? '[^']+' : undefined\}/, '无读数时轨道是虚线')
  assert.match(gauge, /empty \? '—' :/, '中心写 — 而不是 0%')
})

test('旧的节点页已删除，不留两套机器列表', () => {
  assert.equal(existsSync(new URL('../src/views/Nodes.tsx', import.meta.url)), false)
})
