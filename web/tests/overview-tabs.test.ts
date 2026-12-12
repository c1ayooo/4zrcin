// 运行态势是概览页的第二个 tab，不再是一个独立视图。
//
// 失败原因：态势此前只有 `?view=situation` 和页头一个纯图标按钮，操作员在概览
// 里找不到它；把 tab 加回去但忘记归一旧 URL、dock/侧栏仍按独立视图判断，或
// 把态势页留在概览分支外，都会让「同一个大屏」出现两种外壳状态。边界：只锁
// 路由与外壳判断，大屏内部版式由 tests/situation-page.test.ts 负责。
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const read = (rel: string) =>
  readFile(fileURLToPath(new URL(`../src/${rel}`, import.meta.url)), 'utf8')

test('概览页有「概览 / 运行态势」两个页级 tab', async () => {
  const shell = await read('views/GraphView.tsx')
  assert.match(shell, /const OVERVIEW_TABS = \['overview', 'situation'\]/, 'tab 白名单')
  assert.match(shell, /\{ id: 'overview', label: '概览' \}/, '第一个 tab 是概览')
  assert.match(shell, /\{ id: 'situation', label: '运行态势' \}/, '第二个 tab 是运行态势')
  assert.match(shell, /overview: \{ tabs: OVERVIEW_TABS, default: 'overview' \}/, '概览组默认停在概览')
  assert.match(shell, /panelId="overview-panel"/, 'tab 条绑定概览面板')
})

test('旧 ?view=situation 归一到概览的态势 tab', async () => {
  const shell = await read('views/GraphView.tsx')
  assert.match(
    shell,
    /situation: \{ view: 'overview', tab: 'situation' \}/,
    '独立视图别名改成概览 tab',
  )
  assert.doesNotMatch(shell, /view === 'situation'/, '外壳不再把态势当独立视图渲染')
})

test('态势 tab 渲染同一块大屏，概览 tab 渲染概览页', async () => {
  const shell = await read('views/GraphView.tsx')
  assert.match(shell, /tab === 'situation' \? \([\s\S]{0,200}<Situation/, '态势 tab 渲染 Situation')
  assert.match(shell, /\) : \(\s*<Overview/, '另一个 tab 渲染 Overview')
  assert.match(shell, /onImmersiveChange=\{setSituationImmersive\}/, '全屏状态仍上报外壳')
})

test('外壳按「概览里开着态势」处理 dock、侧栏与标题', async () => {
  const shell = await read('views/GraphView.tsx')
  assert.match(shell, /const situationActive = view === 'overview' && tab === 'situation'/)
  assert.match(shell, /const showDock = view !== 'graph' && !situationActive/, '态势 tab 不占底部 dock')
  assert.match(shell, /situationActive && situationImmersive \? null :/, '全屏时隐藏侧栏')
  assert.match(shell, /situationActive \? '运行态势' :/, '浏览器标题用大屏名字')
})

// 失败原因：资产构成曾只留在资产页，项目概览拿不到「这台项目有多少 IP / 域名 /
// 接口地址」的第一眼读数；放错卡片流还会把它压到项目状态之后。边界：只锁
// 概览页的挂载位置与数据源，三类归并由 asset-graph.test.ts 负责。
test('概览页在漏洞日历后、项目状态前展示资产构成', async () => {
  const overview = await read('views/Overview.tsx')
  const calendarAt = overview.indexOf('<VulnCalendar')
  const assetsAt = overview.indexOf('data-testid="overview-assets"')
  const statusAt = overview.indexOf('<ProjectStatusSection')
  assert.ok(calendarAt >= 0, '漏洞日历仍在概览页')
  assert.ok(assetsAt > calendarAt, '资产构成在漏洞日历之后')
  assert.ok(statusAt > assetsAt, '资产构成在项目状态之前')
  assert.match(overview, /usePoll\(api\.assetMembers, 60000\)/, '只读项目面资产库')
  assert.match(overview, /overviewAssetComposition\(assets\.data\?\.groups \?\? \[\]\)/, '三类归并来自纯函数')
})
