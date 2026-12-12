// The bottom-left stack layout: three cards with an explicit size budget.
//
// The old column was 12.5–17rem wide and let the legend and commander grow at
// each other's expense: opening the legend squeezed the commander to a strip,
// and the 52% height budget could not hold all three cards. The contract now is:
// the target and the commander stay whole, the legend between them takes only
// the leftover height with a self-scrolling body, and the commander is pinned
// last at the bottom of the column.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const read = (path: string) => readFile(fileURLToPath(new URL(path, import.meta.url)), 'utf8')
const panel = await read('../src/components/graph/GraphPanel.tsx')
const legend = await read('../src/components/graph/GraphLegend.tsx')
const commander = await read('../src/components/CommanderCard.tsx')
const planner = await read('../src/components/PlannerCard.tsx')
const css = await read('../src/app.css')

test('the stack is one bounded column with room for all four cards', () => {
  assert.match(panel, /zrcin-graph-corner-bl zrcin-graph-dock zrcin-graph-stack absolute flex flex-col/)
  assert.match(panel, /zrcin-scroll flex min-h-0 flex-1 flex-col gap-1\.5 overflow-y-auto/)
  assert.match(css, /\.zrcin-graph-stack \{[\s\S]*?inline-size: clamp\(16rem, 18cqi, 20rem\)/)
  assert.match(css, /\.zrcin-graph-stack \{[\s\S]*?max-block-size: max\(3\.5rem, calc\(var\(--graph-overlay-height\) \* 0\.72\)\)/)
})

// The planner sits directly under the commander: a round is the plan the
// commander reads, not a second commander. Both cards stay whole and are pinned
// last in the column.
test('the commander and planner cards sit below the target and legend', () => {
  const goal = panel.indexOf('终点</span>')
  const legendAt = panel.indexOf('<GraphLegend ')
  const commanderAt = panel.indexOf('<CommanderCard board={board}')
  const plannerAt = panel.indexOf('<PlannerCard board={board}')
  assert.ok(
    goal >= 0 && legendAt > goal && commanderAt > legendAt && plannerAt > commanderAt,
    'goal → legend → commander → planner',
  )
  assert.match(commander, /w-full shrink-0 rounded-xl border-hairline bg-card shadow-lifted/)
  assert.match(planner, /w-full shrink-0 rounded-xl border-hairline bg-card shadow-lifted/)
  // Two compact one-line goals with a 管理 action each; a third and beyond is
  // summed into a link to the state page instead of growing the card.
  assert.match(panel, /openGoals\.slice\(0, 2\)\.map\(\(g\) =>/)
  assert.match(panel, /onClick=\{\(\) => setEditingGoal\(g\)\}/)
  assert.match(panel, /另有 \{openGoals\.length - 2\} 个未达成目标/)
})

test('a narrow map hides the stack under an open node panel, like the filter card', () => {
  assert.match(
    css,
    /\.zrcin-graph-stage:has\(\.zrcin-graph-panel, \[data-graph-chat\]\) \.zrcin-graph-filter,\s*\.zrcin-graph-stage:has\(\.zrcin-graph-panel, \[data-graph-chat\]\) \.zrcin-graph-stack \{[\s\S]*?display: none;/,
  )
})

test('the FORGE skin repaints the dock cards without re-positioning them', () => {
  // A dock card is placed by `absolute` plus its corner offsets. The skin once
  // added `position: relative` to the whole list; the node panel then left the
  // corner, rendered 2310px tall below the fold, and made the map body a scroll
  // container — the search's scrollIntoView slid the entire map by 428px.
  const rules = [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)].map((match) => ({
    selector: match[1],
    body: match[2],
  }))
  const repositioned = rules
    .filter((rule) => /\.zrcin-graph-(panel|filter|toolbar|timeline)\b/.test(rule.selector))
    .filter((rule) => /position:\s*(relative|static)\b/.test(rule.body))
  assert.deepEqual(
    repositioned.map((rule) => rule.selector.trim()),
    [],
    'the skin never turns an absolutely placed card into a flow element',
  )
  // The stack cards are the exception: they sit in the scroller's flow and need
  // a containing block for the corner brackets.
  assert.match(css, /\.zrcin-graph-stage \.zrcin-graph-stack > \.zrcin-scroll > \* \{\s*position: relative;/)
})

test('an expanded legend takes the column remainder and scrolls its own body', () => {
  assert.match(legend, /zrcin-graph-dock flex min-h-10 w-full flex-col/)
  assert.match(legend, /open \? 'min-h-40 flex-1' : 'shrink-0'/)
  assert.match(legend, /zrcin-scroll zrcin-graph-legend-body min-h-0 flex-1 overflow-y-auto/)
  assert.match(css, /\.zrcin-graph-legend-body \{[\s\S]*?overscroll-behavior: contain/)
})
