// The graph node panel's state vocabulary: readiness is only asked while a
// direction has mounted facts; the header and child rows speak the operator's
// words instead of graph enums; the latest run line and the collapsible
// warnings keep the panel from burying its own answer. These are source
// contracts because the panel is a React tree loaded lazily with API hooks; the
// pure rules behind the readiness rows are unit-tested in intent-detail.test.ts.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const panel = await readFile(
  fileURLToPath(new URL('../src/components/graph/GraphNodePanel.tsx', import.meta.url)),
  'utf8',
)

test('readiness is only polled for a direction with mounted facts', () => {
  assert.match(panel, /showReadiness = \(intent\?\.from_fact_ids\?\.length \?\? 0\) > 0/)
  assert.match(panel, /showReadiness \? 10000 : 0/)
})

test('the header uses operator words', () => {
  assert.match(panel, /nodeTypeLabel\(node\.type, fact\?\.kind\)/)
})

test('the latest run line and the collapsible warnings are wired', () => {
  assert.match(panel, /<IntentExecutor\s+intentID=\{intent\.id\}\s+run=\{latestRun\}/)
  assert.match(panel, /<RunSummaryLine run=\{run\} onOpenRun=\{onOpenRun\} \/>/)
  assert.match(panel, /<details className="group rounded-lg border border-warning\/25/)
  assert.match(panel, /group-open:hidden/)
})

// A stale handoff version is not a generic failure: refresh the intent and the
// handoff record, keep the operator's note, and submit again only after review.
test('a handoff version conflict refreshes the record and keeps the input', () => {
  assert.match(panel, /code === 'handoff_conflict'/)
  assert.match(panel, /const fresh = await api\.intent\(intent\.id\)/)
  assert.match(panel, /setHandoffVersion\(latest\)/)
  assert.match(panel, /说明已保留/)
  assert.match(panel, /setHandoffOpen\(true\)/)
})

// The particle field is decoration around the map, not another graph surface.
// A regression that made it focusable or hit-testable would steal the canvas's
// keyboard/pointer contract even if the pixels still looked right.
const fx = await readFile(
  fileURLToPath(new URL('../src/components/graph/GraphFx.tsx', import.meta.url)),
  'utf8',
)

test('the ambient particle layer is mounted beside the canvas and stays inert', () => {
  const canvasAt = panel.indexOf('<GraphCanvas')
  const fxAt = panel.indexOf('<GraphFx palette={palette} />')
  const filterAt = panel.indexOf('ref={filterCard}')
  assert.ok(canvasAt >= 0 && fxAt > canvasAt && filterAt > fxAt, 'particles sit between canvas and cards')
  assert.match(fx, /aria-hidden="true"/)
  assert.match(fx, /pointer-events-none/)
  assert.equal(/data-testid=/.test(fx), false, 'no extra graph surface')
  assert.equal(/tabIndex=/.test(fx), false, 'no extra tab stop')
  // The loop has three explicit stop lines: reduced motion, hidden page and
  // offscreen canvas. Without them a background tab keeps painting forever.
  assert.match(fx, /prefers-reduced-motion: reduce/)
  assert.match(fx, /visibilitychange/)
  assert.match(fx, /IntersectionObserver/)
})

// Edge light is drawn by the interactive canvas: it must borrow that canvas's
// camera and loop, but never become another surface the operator can hit or
// focus. The loop keeps its existing 30fps idle cap and all three stop lines.
const canvasSource = await readFile(
  fileURLToPath(new URL('../src/components/GraphCanvas.tsx', import.meta.url)),
  'utf8',
)

test('edge particles reuse the interactive canvas frame loop', () => {
  assert.match(canvasSource, /flowing:\s*sim\.edges\.length > 0/)
  assert.match(canvasSource, /!rippling && !flowing && !focusFading/)
  // Reduced motion turns the stream off with the other time-based effects; it
  // does not merely slow it down.
  assert.match(
    canvasSource,
    /if \(!sim \|\| !motionRef\.current\)[\s\S]{0,180}flowing:\s*false/,
  )
})
