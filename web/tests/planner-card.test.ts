// The planner card is the operator's window into a planning round. Before it,
// the round's reason, dropped proposals and spend lived only in the
// control-plane log: an idle planner (0 proposals) looked the same as a broken
// one, and the manual round had no entry point at all.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const read = (path: string) => readFile(fileURLToPath(new URL(path, import.meta.url)), 'utf8')
const card = await read('../src/components/PlannerCard.tsx')
const body = await read('../src/components/PlannerRoundBody.tsx')
const panel = await read('../src/components/graph/GraphPanel.tsx')
const consoleView = await read('../src/console/ConsoleView.tsx')
const api = await read('../src/lib/api.ts')
const types = await read('../src/lib/types.ts')
const css = await read('../src/app.css')

test('the card is driven by board.planner and absent without one', () => {
  assert.match(card, /const round = board\?\.planner/)
  assert.match(card, /if \(!round\) return null/)
  assert.match(types, /planner\?: PlannerRound/)
  assert.match(types, /dropped\?: \{ title: string; reason: string \}\[\]/)
})

test('the round shows why, what was proposed, what was dropped and what it cost', () => {
  assert.match(body, /round\?\.reason/)
  assert.match(body, /round\?\.dropped/)
  assert.match(body, /round\?\.model/)
  assert.match(body, /round\?\.tokens/)
  assert.match(body, /round\?\.error/)
  assert.match(body, /round\.trigger === "auto" \? "自动" : "操作员"/)
})

test('the manual round asks for dispatch and refreshes the board once it returns', () => {
  assert.match(body, /await api\.plan\(true\)/)
  assert.match(body, /onRefresh\(\)/)
  assert.match(api, /plan: \(dispatch = true\) =>/)
  assert.match(api, /api\/planner\/plan/)
})

test('the card is mounted under the commander in the graph stack', () => {
  const commanderAt = panel.indexOf('<CommanderCard board={board}')
  const plannerAt = panel.indexOf('<PlannerCard board={board}')
  assert.ok(commanderAt >= 0 && plannerAt > commanderAt, 'planner renders directly after the commander')
})

// 操作员读会话页左栏时只看到 commander：规划轮不是会话、不进意图分组，但它是
// 同一层角色，入口必须紧跟 commander，否则「planner 在哪」只能靠图谱页解释。
test('the console left column puts the planner right under the commander entry', () => {
  const commanderAt = consoleView.indexOf("selectSession({ kind: 'commander' })")
  const plannerAt = consoleView.indexOf("selectSession({ kind: 'planner' })")
  assert.ok(commanderAt >= 0 && plannerAt > commanderAt, 'planner renders after the commander entry')
})

// 选中 planner 后，右栏（会话区）显示最近一轮的完整内容，而不是只在左栏展开一张
// 小卡：操作员要读的是「已经规划了什么」，与 commander 读对话是同一块区域。
test('the console shows the planned round in the conversation pane', () => {
  assert.match(consoleView, /const plannerCard =[\s\S]*?selected\.kind === 'planner'/)
  assert.match(consoleView, /<PlannerRoundBody round=\{board\?\.planner\}/)
  assert.match(consoleView, /\{plannerCard\}/)
})

// 只显示「最近一轮」在重启后就变回「还没有规划轮」（轮次原本只在内存里）。
// 轮次按行落盘、重启回读，右栏再把更早的轮次列出来，才叫历史。
test('earlier planner rounds stay readable after later rounds and restarts', () => {
  assert.match(types, /planner_history\?: PlannerRound\[\]/)
  assert.match(consoleView, /board\?\.planner_history/)
  assert.match(consoleView, /更早的轮次/)
})

// The planner is the last card in a bottom-anchored scroll column: before this,
// expanding it opened the body below the stack's visible area (measured 496px
// tall, top 652, while the stack ended at 732), so the reason it exists to show
// was never on screen. The body now shares the commander's height budget and
// the card scrolls itself into view when opened.
test('an expanded body stays inside the stack and scrolls into view', () => {
  assert.match(card, /zrcin-planner-body/)
  assert.match(card, /scrollIntoView\?\.\(\{ block: "nearest" \}\)/)
  assert.match(css, /\.zrcin-planner-body \{[\s\S]*?max-block-size: max\(6rem, 30cqb\)/)
})

// Reloading the tab restores "open" from session storage but not the stack's
// scroll offset, so the body mounts below the visible area again (measured
// bottom 764 in a 446px column). Clicking twice worked around it; the operator
// read it as "the card is still missing". Mount must reveal it once.
test('a card restored open on reload reveals its body on mount', () => {
  assert.match(card, /const revealed = useRef\(false\)/)
  assert.match(card, /if \(!open \|\| !hasRound \|\| revealed\.current\) return/)
  assert.match(card, /revealed\.current = true;\s*reveal\(\);/)
  assert.match(card, /\[open, hasRound\]\)/)
})
