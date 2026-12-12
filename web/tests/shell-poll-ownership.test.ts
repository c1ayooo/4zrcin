// One poll per shared endpoint.
//
// The shell owns the board (App.tsx) and the operator inbox (GraphView.tsx). A
// page that polled the same endpoint itself sent two requests per period, and
// the two copies could disagree for a moment (the rail badge vs the inbox
// card). Pages receive the state as a prop and refresh through the shell's
// reload instead, so this test pins the ownership rather than a behaviour that
// only shows up in a network trace.
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const read = (rel: string) =>
  readFile(fileURLToPath(new URL(`../src/${rel}`, import.meta.url)), 'utf8')

test('the board is polled once, in the shell', async () => {
  const app = await read('App.tsx')
  assert.match(app, /usePoll\(api\.board,/, 'App.tsx must own the board poll')
  for (const page of ['views/Overview.tsx', 'console/ConsoleView.tsx']) {
    const source = await read(page)
    assert.doesNotMatch(source, /api\.board\b/, `${page} must render the shell's board, not poll it`)
  }
})

test('the operator inbox is polled once, in the shell', async () => {
  const shell = await read('views/GraphView.tsx')
  assert.match(shell, /usePoll\(api\.operatorInbox,/, 'GraphView must own the inbox poll')
  for (const page of ['views/Overview.tsx', 'views/Access.tsx', 'views/CommanderInbox.tsx']) {
    const source = await read(page)
    assert.doesNotMatch(source, /api\.operatorInbox\b/, `${page} must render the shell's inbox, not poll it`)
  }
})

test('导航这一页叫「会话」：rail 标签与页面标题一致，旧名「运行」不再出现', async () => {
  const shell = await read('views/GraphView.tsx')
  // NAV 里 runs 这一项的标签；页面标题（ConsoleView 的 Page title）必须
  // 与它同字，否则 rail 与页头各叫一个名字。
  assert.match(shell, /\{ id: 'runs', label: '会话', icon: Activity \}/, 'NAV 的 runs 项标签是「会话」')
  assert.doesNotMatch(shell, /label: '运行'/, '旧标签「运行」不再出现')
  assert.doesNotMatch(shell, /the 运行 page/, 'NAV 注释里的旧页名同步改掉')
  const page = await read('console/ConsoleView.tsx')
  assert.match(page, /<Page title="会话" scroll=\{false\} className="@container">/, '页面标题是「会话」')
  assert.doesNotMatch(page, /<Page title="运行"/, '页面标题不再是「运行」')
})

test('the pages that used to poll receive the shell state as props', async () => {
  const shell = await read('views/GraphView.tsx')
  // Forwarding, not copying: the same AsyncState object reaches every page.
  assert.match(shell, /<CommanderView[\s\S]{0,400}?inbox=\{inbox\}/)
  assert.match(shell, /<DocsHub[\s\S]{0,200}?inbox=\{inbox\}/)
  // A manual refresh covers the inbox too, so 刷新 on any page cannot leave the
  // badge on an older read than the card next to it.
  assert.match(shell, /function refresh\(\)[\s\S]{0,400}?inbox\.reload\(\)/)
})
