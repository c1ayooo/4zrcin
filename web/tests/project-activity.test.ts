// 全局壳侧栏「进入项目」不能写死索引第一个：它要跟着最近有运行活动的项目走。
//
// 失败原因：项目索引按目录名返回，没有任何时间戳；用 list[0] 时新项目/昨晚
// 刚跑过的项目排在后面就永远点不到。活跃度取自实例快照 api.fleet：正在跑的
// run 优先，其次最近一次 run 的结束（或开始）时间；快照迟到时退回索引顺序，
// 不能把按钮藏起来。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import { mostRecentlyActiveProject } from '../src/lib/project-activity.ts'
import type { FleetProject, ProjectInfo } from '../src/lib/types.ts'

const project = (id: string): ProjectInfo => ({
  id,
  name: id,
  created: '2026-12-01T00:00:00Z',
  intents: 0,
  facts: 0,
  evidence: 0,
  running: 0,
  max_runs_effective: 1,
})

const fleetProject = (id: string, running: number, runs: { started_at: string; ended_at?: string }[]): FleetProject => ({
  id,
  name: id,
  decider: { status: 'idle' } as FleetProject['decider'],
  intents: { total: 0, pending: 0, running: 0, done: 0, parked: 0 },
  facts: { total: 0, with_evidence: 0 },
  evidence: 0,
  goals: { total: 0, met: 0 },
  runs: { total: runs.length, running, done: 0, failed: 0, canceled: 0 },
  running: [],
  open: [],
  recent_runs: runs.map((run) => ({
    id: `${id}-run`,
    intent_id: 'i',
    title: 't',
    node: 'local',
    status: 'done',
    started_at: run.started_at,
    ended_at: run.ended_at,
    events: 0,
  })) as FleetProject['recent_runs'],
  token_series: [],
  tokens: 0,
})

const list = [project('alpha'), project('beta'), project('gamma')]

test('without a fleet snapshot the button stays on the first indexed project', () => {
  assert.equal(mostRecentlyActiveProject([])?.id, undefined)
  assert.equal(mostRecentlyActiveProject(list)?.id, 'alpha')
})

test('the most recent run wins even when its project is last in the index', () => {
  const snapshot = [
    fleetProject('alpha', 0, [{ started_at: '2026-12-01T02:00:00Z' }]),
    fleetProject('beta', 0, [{ started_at: '2026-12-07T09:00:00Z', ended_at: '2026-12-07T09:20:00Z' }]),
  ]
  assert.equal(mostRecentlyActiveProject(list, snapshot)?.id, 'beta')
})

test('a project with a run in flight wins over a newer finished run', () => {
  const snapshot = [
    fleetProject('alpha', 1, [{ started_at: '2026-12-01T02:00:00Z' }]),
    fleetProject('gamma', 0, [{ started_at: '2026-12-08T09:00:00Z' }]),
  ]
  assert.equal(mostRecentlyActiveProject(list, snapshot)?.id, 'alpha')
})

test('bad timestamps and snapshot-only projects are ignored', () => {
  const snapshot = [
    fleetProject('ghost', 0, [{ started_at: '2026-12-08T10:00:00Z' }]),
    fleetProject('beta', 0, [{ started_at: 'not-a-date' }]),
  ]
  assert.equal(mostRecentlyActiveProject(list, snapshot)?.id, 'alpha')
})

test('the global shell reads the activity helper instead of the first index row', async () => {
  const source = await readFile(
    fileURLToPath(new URL('../src/views/GlobalShell.tsx', import.meta.url)),
    'utf8',
  )
  assert.match(source, /mostRecentlyActiveProject\(list, fleet\.data\?\.projects \?\? \[\]\)/)
  assert.match(source, /usePoll\(api\.fleet, 30000\)/, 'the shortcut follows live activity')
  assert.doesNotMatch(source, /const first = list\[0\]/, 'the fixed first project is gone')
})
