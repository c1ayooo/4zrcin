import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  builtinSummary,
  generatedByText,
  handoffRows,
  kindOptionLabel,
  nodeState,
  nodeStatus,
  nodeSyncState,
  nodeSyncSummary,
  originMeta,
  promotable,
  remoteGenerated,
  ruleKey,
  visibleRules,
} from '../src/lib/rule-state.ts'
import type { Rule } from '../src/lib/types.ts'

const instance = (rule: Partial<Rule>): Rule =>
  ({ kind: 'pocs', name: 'x', origin: 'instance', path: 'pocs/x.yaml', ...rule })

test('two fingerprints in one instance file are two rows', () => {
  const a = instance({ kind: 'fingers', name: 'nginx', path: 'fingers/web/a.yaml' })
  const b = instance({ kind: 'fingers', name: 'redis', path: 'fingers/web/a.yaml' })
  assert.notEqual(ruleKey(a), ruleKey(b))
  assert.equal(ruleKey({ kind: 'fingers', name: 'nginx', origin: 'builtin' }), 'fingers:nginx')
})

// Regression (2026-11-29): the built-in POC list holds several templates with
// the same info.name but distinct ids (e.g. two "Adobe ColdFusion - Access
// Control Bypass"). Keying each row by name gave React duplicate keys; on a
// kind/source/page switch the surplus fibers were never deleted, leaving
// detached <li> rows at the top of the 指纹 tab. They show no content for the
// current list and their stale click handler selects nothing. The content
// endpoint already addresses a built-in POC by id, so the row key must too.
test('built-in POCs with the same title have distinct row keys', () => {
  const shared = 'Adobe ColdFusion - Access Control Bypass'
  const a: Rule = { kind: 'pocs', origin: 'builtin', name: shared, id: 'CVE-2023-29298' }
  const b: Rule = { kind: 'pocs', origin: 'builtin', name: shared, id: 'CVE-2023-38205' }
  assert.notEqual(ruleKey(a), ruleKey(b))
  assert.equal(ruleKey(a), 'pocs:CVE-2023-29298')
})

test('the library shows only named rows, each with a key unique on the page', () => {
  // An operator can paste two fingers with the same name into one file; a
  // nameless row has neither a detail to open nor a stable selection target.
  const rows = visibleRules([
    { kind: 'pocs', origin: 'builtin', name: 'x', id: 'x' },
    { kind: 'pocs', origin: 'builtin', name: 'x', id: 'x' },
    { kind: 'fingers', origin: 'instance', name: 'nginx', path: 'fingers/web/a.yaml' },
    { kind: 'fingers', origin: 'instance', name: 'nginx', path: 'fingers/web/a.yaml' },
    { kind: 'fingers', origin: 'builtin', name: '   ' },
  ])
  assert.equal(rows.length, 4, 'a nameless row is hidden, duplicates are kept')
  assert.equal(new Set(rows.map(row => row.key)).size, rows.length, 'every rendered row needs its own React key')
})

test('the node word for an instance rule is shown as it is, never assumed', () => {
  assert.equal(nodeState({ kind: 'pocs', name: 'x', origin: 'builtin' }), null)
  assert.deepEqual(nodeState(instance({ state: 'applied' })), { label: '已生效', status: 'success' })
  assert.deepEqual(nodeState(instance({ state: 'pending' })), { label: '等节点空闲', status: 'warning' })
  assert.deepEqual(nodeState(instance({ state: 'failed' })), { label: '失败', status: 'error' })
  assert.deepEqual(nodeState(instance({})), { label: '节点未上报', status: 'idle' })
  // The executioner's generated entry is judged by the node like any other
  // instance file: the source says who wrote it, not whether it runs.
  assert.deepEqual(
    nodeState(instance({ origin: 'generated', path: 'dicts/gen/a.txt', kind: 'dicts', state: 'applied' })),
    { label: '已生效', status: 'success' },
  )
})

test('the page status says whether the node reports', () => {
  assert.equal(nodeStatus(undefined), null)
  assert.deepEqual(nodeStatus({ reported: false }), { label: '节点未上报', status: 'idle' })
  assert.deepEqual(
    nodeStatus({ reported: true, state: { available: true, pending: true } }),
    { label: '等节点空闲', status: 'warning' },
  )
  assert.deepEqual(
    nodeStatus({ reported: true, state: { available: false } }),
    { label: '节点没有扫描引擎', status: 'error' },
  )
  assert.deepEqual(
    nodeStatus({ reported: true, state: { available: true } }),
    { label: '节点已上报', status: 'success' },
  )
})

test('the three origins are named and coloured apart', () => {
  assert.deepEqual(originMeta('builtin'), { label: '内置', variant: 'muted' })
  assert.deepEqual(originMeta('instance'), { label: '本实例', variant: 'primary' })
  assert.deepEqual(originMeta('generated'), { label: 'executor生成', variant: 'info' })
})

// A kind whose built-in manifest the node never wrote shows "not reported".
// Zero is a reported count (the manifest exists and lists nothing) and must
// not stand in for a missing file.
test('a built-in count that was never reported is not zero', () => {
  assert.deepEqual(builtinSummary(undefined), { label: '内置未上报', status: 'idle' })
  assert.deepEqual(builtinSummary(0), { label: '内置 0 条', status: 'idle' })
  assert.deepEqual(builtinSummary(12), { label: '内置 12 条', status: 'idle' })
})

test('a generated rule names where it came from, in one line', () => {
  assert.equal(
    generatedByText({ project: 'p1', intent: 'in_1', run: 'r_1', node: 'local', at: '2026-12-01T00:00:00Z' }),
    'p1 · in_1 · r_1 · local · 2026-12-01T00:00:00Z',
  )
  assert.equal(generatedByText({ node: 'local' }), 'local')
  assert.equal(generatedByText({}), '')
})

test('each node sync result reads as the shell wrote it', () => {
  assert.deepEqual(nodeSyncState({ node: 'n1', state: 'synced' }), { label: '已同步', status: 'success' })
  assert.deepEqual(nodeSyncState({ node: 'n1', state: 'pending' }), { label: '等节点空闲', status: 'warning' })
  assert.deepEqual(nodeSyncState({ node: 'n1', state: 'failed' }), { label: '同步失败', status: 'error' })
  assert.deepEqual(nodeSyncState({ node: 'n1', state: 'unsupported' }), { label: '节点不支持', status: 'error' })
  assert.deepEqual(nodeSyncState({ node: 'n1', state: 'unanswered' }), { label: '未应答', status: 'warning' })
  assert.deepEqual(nodeSyncState({ node: 'n1', state: 'skipped' }), { label: '已跳过（capture）', status: 'idle' })
  assert.deepEqual(nodeSyncState({ node: 'n1', state: 'unreported' }), { label: '未上报', status: 'idle' })
  assert.deepEqual(nodeSyncState({ node: 'n1', state: 'future' }), { label: 'future', status: 'idle' })
})

test('the node summary counts what reports and keeps the worst state', () => {
  assert.equal(nodeSyncSummary(undefined), null)
  assert.deepEqual(
    nodeSyncSummary([
      { node: 'local', state: 'synced' },
      { node: 'remote', state: 'synced' },
    ]),
    { label: '2/2 节点已同步', status: 'success' },
  )
  assert.deepEqual(
    nodeSyncSummary([
      { node: 'local', state: 'synced' },
      { node: 'remote', state: 'pending' },
    ]),
    { label: '1/2 节点已同步', status: 'warning' },
  )
  assert.deepEqual(
    nodeSyncSummary([
      { node: 'local', state: 'synced' },
      { node: 'remote', state: 'failed' },
    ]),
    { label: '1/2 节点已同步', status: 'error' },
  )
})

test('a rule returned by a remote node keeps the normal generated actions', () => {
  const remote = instance({
    kind: 'dicts', origin: 'generated', path: 'dicts/gen/remote.txt',
    generated_by: { node: 'node-a' },
  })
  assert.equal(remoteGenerated(remote), true)
  assert.equal(promotable(remote), true)
  assert.equal(remoteGenerated(instance({ origin: 'generated', path: 'dicts/gen/local.txt' })), false)
  assert.equal(promotable(instance({ origin: 'instance', path: 'dicts/x.txt' })), false)
})

test('handoff failures become one row per unfinished engine', () => {
  assert.deepEqual(handoffRows(undefined), [])
  assert.deepEqual(handoffRows({}), [])
  // No error means the engine is absent from the state file, not a blank row.
  assert.deepEqual(handoffRows({ handoffs: { gogo_fingers: { error: '  ' } } }), [])
  const rows = handoffRows({
    handoffs: {
      zombie: { error: 'zombie: dicts not applied', at: '2026-12-01T01:00:00Z' },
      gogo_fingers: { error: 'gogo: fingers rejected' },
      gogo_pocs: { error: 'gogo: pocs rejected', at: '2026-12-01T02:00:00Z' },
    },
  })
  assert.deepEqual(rows.map(row => row.engine), ['gogo_fingers', 'gogo_pocs', 'zombie'])
  assert.deepEqual(rows[0], { engine: 'gogo_fingers', label: 'gogo 指纹', reason: 'gogo: fingers rejected', at: undefined })
  assert.equal(rows[1].label, 'gogo POC')
  assert.equal(rows[2].label, 'zombie')
  assert.equal(rows[1].at, '2026-12-01T02:00:00Z')
})

test('the kind picker marks per-call kinds and shows built-in counts', () => {
  const base = {
    extensions: ['.yaml'], format: '', layout: '', identity: 'name' as const,
    builtin_content: false, category: false,
  }
  assert.equal(kindOptionLabel({ ...base, id: 'pocs', label: 'POC' }, 83), 'POC · 内置 83')
  assert.equal(kindOptionLabel({ ...base, id: 'pocs', label: 'POC' }), 'POC')
  assert.equal(kindOptionLabel({ ...base, id: 'port', label: '端口表', per_call: true }, 2), '端口表 · 按次')
  assert.equal(kindOptionLabel({ ...base, id: 'workflows', label: 'workflow', per_call: true }), 'workflow · 按次')
})
