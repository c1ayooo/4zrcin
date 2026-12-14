// FA5 (task-17), view half: the inline `[...x].sort(...)` / `[...x].reverse()`
// expressions on the data-dense pages became `toSorted()` / `toReversed()`.
//
// Rendering the real view is the only way to observe those inline expressions,
// so each test renders the page with a mocked API payload and asserts:
//   - the rendered row order is exactly what the old copy-then-sort produced;
//   - the API payload array the component received is still in its original
//     order afterwards (the component only ever owns a sorted copy).
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let EvidenceView: any, Overview: any, ConfirmProvider: any, api: any
const timers = new Map<number, () => void>()
const storage = new Map<string, string>()
let timerID = 0
const oldWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const oldDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')
const oldFormElement = Object.getOwnPropertyDescriptor(globalThis, 'HTMLFormElement')

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  EvidenceView = (await server.ssrLoadModule('/src/views/Evidence.tsx')).EvidenceView
  Overview = (await server.ssrLoadModule('/src/views/Overview.tsx')).Overview
  ConfirmProvider = (await server.ssrLoadModule('@cyber/ui')).ConfirmProvider
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      location: { pathname: '/p/alpha/', search: '', hash: '', origin: 'http://console.test', assign() {} },
      history: { replaceState() {}, pushState() {} },
      sessionStorage: {
        getItem: (key: string) => storage.get(key) ?? null,
        setItem: (key: string, value: string) => void storage.set(key, value),
      },
      setInterval: (fn: () => void) => { timers.set(++timerID, fn); return timerID },
      clearInterval: (id: number) => void timers.delete(id),
      setTimeout, clearTimeout,
      matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
      addEventListener() {}, removeEventListener() {}, dispatchEvent() {},
    },
  })
  Object.defineProperty(globalThis, 'document', {
    configurable: true,
    value: {
      title: '',
      visibilityState: 'visible',
      addEventListener() {}, removeEventListener() {},
    },
  })
  Object.defineProperty(globalThis, 'HTMLFormElement', { configurable: true, value: class {} })
})

afterEach(async () => {
  await act(async () => {
    renderer?.unmount()
    renderer = undefined
  })
  timers.clear()
  storage.clear()
})

after(async () => {
  if (oldWindow) Object.defineProperty(globalThis, 'window', oldWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  if (oldDocument) Object.defineProperty(globalThis, 'document', oldDocument)
  else Reflect.deleteProperty(globalThis, 'document')
  if (oldFormElement) Object.defineProperty(globalThis, 'HTMLFormElement', oldFormElement)
  else Reflect.deleteProperty(globalThis, 'HTMLFormElement')
  await server.close()
})

/** Let every mounted resource resolve and run one polling tick. */
async function settle() {
  for (let i = 0; i < 3; i++) {
    await act(async () => { await Promise.resolve() })
  }
  await act(async () => { for (const tick of timers.values()) tick() })
  for (let i = 0; i < 3; i++) {
    await act(async () => { await Promise.resolve() })
  }
}

async function mount(element: React.ReactElement) {
  await act(async () => { renderer = create(element) })
  await settle()
}

/** Concatenated text of the rendered tree (props are skipped on purpose). */
function textContent(node: any): string {
  if (node == null) return ''
  if (typeof node === 'string') return node
  if (Array.isArray(node)) return node.map(textContent).join('')
  if (typeof node === 'object') return textContent(node.children)
  return ''
}

function pageText(): string {
  return textContent(renderer!.toJSON())
}

/** Index-of order for unique marker strings across the rendered tree. */
function assertRenderedOrder(markers: string[]) {
  const text = pageText()
  const positions = markers.map((marker) => {
    const at = text.indexOf(marker)
    assert.notEqual(at, -1, `expected "${marker}" to be rendered`)
    return at
  })
  assert.deepEqual(
    [...positions].sort((a, b) => a - b),
    positions,
    `rendered order must be ${markers.join(' < ')}`,
  )
}

function ids(rows: readonly { id: string }[]): string[] {
  return rows.map((row) => row.id)
}

// ---------------------------------------------------------------- Evidence ----

// The view previously fetched the whole collection and sliced locally. Each
// navigation now requests one page and renders only the rows from that page.
test('Evidence requests page cursors and keeps downloads tied to the row ID', async () => {
  const evidence = [
    { id: 'e_new', run_id: 'r_1', intent_id: 'in_1', name: 'EVID_NEW', size: 2, uri: 'p/new.txt', created_at: '2026-11-10T03:00:00Z' },
    { id: 'e_mid', run_id: 'r_1', intent_id: 'in_1', name: 'EVID_MID', size: 3, uri: 'p/mid.txt', created_at: '2026-11-10T02:00:00Z' },
  ]
  const cursors: string[] = []
  api.evidencePage = async ({ cursor, limit }: { cursor: string; limit: number }) => {
    assert.equal(limit, 200)
    cursors.push(cursor)
    return {
      evidence: cursor ? [evidence[1]] : [evidence[0]], total: 2, total_bytes: 5,
      next_cursor: cursor ? undefined : 'e_new',
    }
  }
  api.evidenceDownloadURL = (id: string) => `/download/${id}`
  await mount(React.createElement(EvidenceView))
  const list = renderer!.root.findAllByType('ul').find((node: any) => node.props['aria-label'] === '证据文件')
  assert.ok(list, 'evidence list must render')
  assert.equal(list.findAllByType('li').length, 1)
  const next = renderer!.root.findAllByType('button').find(node => node.props.children === '下一页')
  assert.ok(next)
  await act(async () => next.props.onClick())
  assert.deepEqual(cursors, ['', 'e_new'])
  assert.equal(renderer!.root.findByProps({ download: 'EVID_MID' }).props.href, '/download/e_mid')
  const previous = renderer!.root.findAllByType('button').find(node => node.props.children === '上一页')
  assert.ok(previous)
  await act(async () => previous.props.onClick())
  assert.deepEqual(cursors, ['', 'e_new', ''])
  assert.equal(renderer!.root.findAllByProps({ download: 'EVID_MID' }).length, 0)
  assert.equal(renderer!.root.findByProps({ download: 'EVID_NEW' }).props.href, '/download/e_new')
})

// ------------------------------------------------------------- fixtures ----

function boardFixture(over: Record<string, unknown> = {}): any {
  return {
    generated_at: '2026-11-10T12:00:00Z',
    project_paused: false,
    digest: '',
    decider: { enabled: false, paused: false, phase: 'idle', tokens_total: 0 },
    intents: { total: 0, pending: 0, stopped: 0, running: 0, done: 0, waiting: 0, parked: 0 },
    facts: { total: 0, with_evidence: 0, withdrawn: 0, notes: 0 },
    runs: { total: 0, running: 0, done: 0, failed: 0, canceled: 0 },
    goals: { total: 0, met: 0 },
    evidence: 0,
    playbooks: { confirmed: 0, candidates: 0, retired: 0, archived: 0 },
    frontier: [], waiting_intents: [], recent_facts: [], running_intents: [], ports: [], coverage: [],
    handoff_warnings: [],
    ...over,
  }
}

const runRow = (id: string, intent_id: string, started: string, over: Record<string, unknown> = {}): any => ({
  id,
  intent_id,
  node: 'local',
  status: 'done',
  events: 0,
  declared_facts: 0,
  started_at: started,
  ...over,
})

// The shell owns the board and inbox polls now: a page that polled the same
// endpoint itself sent two requests per period, so these stand in for the
// shell-owned state the pages receive as props.
const shellInbox = (data: any = { total: 0 }) => ({
  data, loading: false, refreshing: false, error: undefined, updatedAt: Date.now(),
  reload() {}, setData() {},
})

// ----------------------------------------------------------------- Overview ----
test('Overview distinguishes stopped actors, last-run failure, and prerequisite annotations, and trusts operator_frontier', async () => {
  api.goals = async () => []
  api.runs = async () => []
  api.nodes = async () => ({ nodes: [], project_default: '' })
  api.usageBreakdown = async () => null
  // The server keeps parked directions out of every frontier this panel reads,
  // so the fixture does not invent one; the assertions below pin the working
  // rows and the fact that the operator-only frontier wins over the plain one.
  const rows = [
    { id: 'wait', title: 'Awaiting verdict', status: 'pending', ready: true,
      premise_issues: [{ fact_id: 'f_review', reason: '事实已撤回' }] },
    { id: 'stopped_op', title: 'Stopped direction', status: 'pending', ready: false, stopped_by: 'operator', no_premise: true },
    { id: 'last_failed', title: 'Failed direction', status: 'pending', ready: false, last_stop: 'error' },
  ]
  await mount(React.createElement(ConfirmProvider, null, React.createElement(Overview, {
    current: 'alpha',
    projects: [],
    inbox: shellInbox(),
    board: boardFixture({
      intents: { ...boardFixture().intents, total: rows.length, pending: 2, stopped: 2, parked: 0 },
      frontier: [{ id: 'legacy', title: 'Legacy fallback', ready: true }],
      operator_frontier: rows,
    }),
    onRefresh() {},
    onOpenNode() {},
  })))
  const text = pageText()
  assert.match(text, /可起跑Awaiting verdict.*f_review.*事实已撤回/)
  assert.match(text, /已停止（操作员）Stopped direction无前提/)
  assert.match(text, /上一轮运行失败Failed direction上轮 error/)
  assert.doesNotMatch(text, /Legacy fallback/)
})

test('Overview renders open goals and recent runs in the migrated order without touching the payloads', async () => {
  const goals = [
    { id: 'g_met', statement: 'GOAL_MET', met: true, created_at: '2026-11-10T01:00:00Z' },
    { id: 'g_open', statement: 'GOAL_OPEN', met: false, created_at: '2026-11-10T02:00:00Z' },
  ]
  const books = [
    { id: 'b_retired', title: 'BOOK_RETIRED', when: 'w', origin: 'executor', status: 'retired', created_at: '2026-11-10T01:00:00Z', updated_at: '2026-11-10T01:00:00Z' },
    { id: 'b_candidate', title: 'BOOK_CANDIDATE', when: 'w', origin: 'commander', status: 'candidate', created_at: '2026-11-10T01:00:00Z', updated_at: '2026-11-10T01:00:00Z' },
    { id: 'b_confirmed', title: 'BOOK_CONFIRMED', when: 'w', origin: 'executor', status: 'confirmed', created_at: '2026-11-10T01:00:00Z', updated_at: '2026-11-10T01:00:00Z' },
  ]
  const runs = [
    runRow('run-mid', 'in_1', '2026-11-10T02:00:00Z', { tokens: 20 }),
    runRow('run-old', 'in_1', '2026-11-10T01:00:00Z', { tokens: 10 }),
    runRow('run-new', 'in_1', '2026-11-10T03:00:00Z', { tokens: 30 }),
  ]
  const goalBefore = ids(goals)
  const bookBefore = ids(books)
  const runBefore = ids(runs)
  api.goals = async () => goals
  api.runs = async () => runs
  api.nodes = async () => ({ nodes: [], project_default: '' })
  api.playbooksPage = async () => ({ playbooks: books, count: books.length })
  api.decisions = async () => []
  api.state = async () => ({ state: '' })
  api.intents = async () => []
  await mount(React.createElement(ConfirmProvider, null, React.createElement(Overview, {
    current: 'alpha',
    projects: [],
    inbox: shellInbox(),
    board: boardFixture(),
    onRefresh() {},
  })))
  // Open goals first (met=false), then met ones — the old sort key is unchanged.
  assertRenderedOrder(['GOAL_OPEN', 'GOAL_MET'])
  // The playbook summary is not part of the overview anymore: it is reference
  // material and lives on 战场知识. Keeping it here would re-add a block that
  // never changes the operator's next action.
  assert.ok(!pageText().includes('BOOK_CONFIRMED'), 'knowledge panel must stay off the overview')
  // Recent runs: newest started_at first, capped at 5 (the table shows id.slice(-6)).
  assertRenderedOrder(['un-new', 'un-mid', 'un-old'])
  assert.deepEqual(ids(goals), goalBefore, 'the goal payload must not be sorted in place')
  assert.deepEqual(ids(books), bookBefore, 'the playbook payload must not be sorted in place')
  assert.deepEqual(ids(runs), runBefore, 'the run payload must not be sorted in place')
})
test('失败运行 is a chip in the status row, not a 26px metric tile', async () => {
  api.goals = async () => []
  api.runs = async () => []
  api.nodes = async () => ({ nodes: [], project_default: '' })
  api.playbooksPage = async () => ({ playbooks: [], count: 0 })
  api.decisions = async () => []
  api.state = async () => ({ state: '' })
  api.intents = async () => []
  await mount(React.createElement(ConfirmProvider, null, React.createElement(Overview, {
    current: 'alpha',
    projects: [],
    inbox: shellInbox(),
    board: boardFixture({
      runs: { total: 341, running: 0, done: 332, failed: 9, canceled: 0 },
      intents: { total: 57, pending: 7, stopped: 1, running: 0, done: 43, waiting: 0, parked: 6 },
      facts: { total: 303, with_evidence: 260, withdrawn: 12, notes: 4 },
      goals: { total: 2, met: 1 },
    }),
    onRefresh() {},
  })))
  const status = renderer!.root.findByProps({ 'data-testid': 'overview-status' })
  const chip = status.findByProps({ 'data-testid': 'overview-failed-runs' })
  assert.equal(typeof chip.props.onClick, 'function', 'the count has to open the run list')
  assert.match(pageText(), /失败运行\s*9/)
  // The big tile is gone: the block it used to occupy pushed 阻塞原因 off the
  // first screen, so the number now sits on the status line as a label.
  const metrics = renderer!.root.findByProps({ 'aria-label': '关键指标' })
  const metricsText = metrics.findAll((node: any) => typeof node.children?.[0] === 'string')
    .map((node: any) => node.children.join('')).join('')
  assert.doesNotMatch(metricsText, /失败运行/, '关键指标 must not carry the failed tile anymore')
})
