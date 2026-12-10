// GitHub 情报页三 tab 契约。失败原因：查询、线索、令牌、规则、设置堆在一页时，
// 线索列表被压到长滚动之后，规则与令牌也要一路翻页才能找到。现在页内按
// 情报 / 规则 / 设置切换，默认落在情报；tab 走 ?tab=，刷新与返回都保得住。
// 边界：这里是源码契约 + TabBar 真实渲染，不跑整页数据请求。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let TabBar: any

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  TabBar = (await server.ssrLoadModule('/src/components/TabBar.tsx')).TabBar
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
})

after(async () => {
  await server?.close()
})

test('tab 条按情报 / 规则 / 设置渲染，默认情报被选中', () => {
  const tabs = [
    { id: 'intel', label: '情报' },
    { id: 'rules', label: '规则' },
    { id: 'settings', label: '设置' },
  ] as const
  renderer = create(React.createElement(TabBar, {
    tabs,
    tab: 'intel',
    onTab: () => {},
    ariaLabel: 'GitHub 情报',
    panelId: 'github-panel',
  }))
  const buttons = renderer.root.findAllByType('button')
  assert.deepEqual(buttons.map((button) => button.props.children), ['情报', '规则', '设置'])
  assert.deepEqual(buttons.map((button) => button.props['aria-selected']), [true, false, false])
  assert.equal(buttons[0]!.props.id, 'github-panel-tab-intel')
  assert.equal(buttons[1]!.props['aria-controls'], 'github-panel')
})

test('三 tab 只渲染各自面板，默认落点由外壳 URL 决定', async () => {
  const view = await readFile(fileURLToPath(new URL('../src/views/GitHub.tsx', import.meta.url)), 'utf8')
  const shell = await readFile(fileURLToPath(new URL('../src/views/GlobalShell.tsx', import.meta.url)), 'utf8')

  assert.match(view, /export type GithubTab = 'intel' \| 'rules' \| 'settings'/)
  const tabIDs = [...view.matchAll(/\{ id: '(intel|rules|settings)', label: '[^']+' \}/g)].map((m) => m[1])
  assert.deepEqual(tabIDs, ['intel', 'rules', 'settings'])
  assert.ok(view.includes('tabs={<TabBar tabs={GITHUB_TABS}'))
  assert.ok(!view.includes('\n      <TabBar tabs={GITHUB_TABS}'), 'tab strip must stay outside the scroll body')
  assert.match(view, /id="github-panel"[^\n]*|id="github-panel"/)

  const settingsStart = view.indexOf("tab === 'settings'")
  const intelStart = view.indexOf("tab === 'intel'")
  const rulesStart = view.indexOf("tab === 'rules'")
  const intel = view.slice(intelStart, view.indexOf("tab === 'settings'", intelStart))
  const rules = view.slice(rulesStart, view.indexOf("tab === 'settings'", rulesStart))
  const settingsHead = view.slice(settingsStart, intelStart) + view.slice(view.indexOf("tab === 'settings'", settingsStart), rulesStart)
  const settingsTail = view.slice(view.indexOf("tab === 'settings'", rulesStart))
  assert.match(intel, /title="线索"/)
  assert.match(rules, /title="检测规则"/)
  assert.match(settingsHead, /title="查询"/)
  assert.match(settingsHead, /title="令牌池"/)
  assert.match(settingsTail, /title="设置"/)
  assert.doesNotMatch(intel, /title="查询"/)
  assert.doesNotMatch(rules, /title="令牌池"/)
  assert.doesNotMatch(intel, /title="令牌池"/)
  assert.doesNotMatch(rules, /title="线索"/)

  assert.match(shell, /GITHUB_TAB_IDS = \['intel', 'rules', 'settings'\]/)
  assert.match(shell, /GITHUB_TAB_IDS\.find\(\(id\) => id === initialParams\.get\('tab'\)\) \?\? 'intel'/)
  assert.match(shell, /<GithubView tab=\{githubTab\} onTab=\{selectGithubTab\} \/>/)
  assert.match(shell, /navigate\(`\/g\/\?view=github&tab=\$\{next\}`\)/)
})
