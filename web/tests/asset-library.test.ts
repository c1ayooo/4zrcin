import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  ASSET_LIBRARY_CHIPS,
  candidateActions,
  coverageDot,
  coverageIsEmpty,
  coverageMeta,
  groupVisibleUnderChip,
} from '../src/lib/asset-library.ts'
import type { AssetCandidate, AssetGroup, AssetMember } from '../src/lib/types.ts'

const member = (id: number, coverage?: AssetCandidate extends never ? never : string): AssetMember =>
  ({
    id,
    type: 'ip',
    key: `k${id}`,
    label: `10.0.0.${id}`,
    parent_id: 0,
    first_seen: '',
    last_seen: '',
    coverage: coverage as AssetMember['coverage'],
  })

const group = (asset: AssetMember, children: AssetMember[]): AssetGroup => ({ asset, children })

// Chip 只认封闭集合的码；范围外不进列表（只有计数），所以它没有状态点。
test('coverage dot maps only the in-scope states', () => {
  assert.deepEqual(coverageDot('tested'), { label: '已测', tone: 'success' })
  assert.deepEqual(coverageDot('untested'), { label: '范围内未测', tone: 'warning' })
  assert.equal(coverageDot('outside'), undefined)
  assert.equal(coverageDot(undefined), undefined)
})

// 页头 meta 的分母是范围内的成员：已测加范围内未测，范围外不进分母。
test('coverage meta counts in-scope only', () => {
  assert.equal(coverageMeta({ tested: 3, untested: 4, outside: 9 }), '已测 3 / 范围内 7')
  assert.equal(coverageIsEmpty({ tested: 0, untested: 0, outside: 5 }), false)
  assert.equal(coverageIsEmpty({ tested: 0, untested: 0, outside: 0 }), true)
})

// Chip 过滤：all 原样；状态 Chip 只留命中的行，父行状态不命中但子行命中时父组保留。
test('chip filter narrows rows but keeps groups with matching children', () => {
  const tested = group(member(1, 'tested'), [member(2, 'tested')])
  const mixed = group(member(3, 'untested'), [member(4, 'tested')])
  const all = [tested, mixed]
  assert.equal(groupVisibleUnderChip('all', all).length, 2)
  const testedView = groupVisibleUnderChip('tested', all)
  assert.equal(testedView.length, 2)
  assert.equal(testedView[0].children.length, 1)
  assert.equal(testedView[1].children.length, 1)
  const outsideView = groupVisibleUnderChip('outside', all)
  assert.equal(outsideView.length, 0)
  // candidates Chip 不走行过滤：数据源整体切到候选接口。
  assert.equal(groupVisibleUnderChip('candidates', all).length, 2)
  assert.ok(ASSET_LIBRARY_CHIPS.some((chip) => chip.id === 'candidates' && chip.label === '候选'))
})

// 候选行按钮只看机器状态：评估在 pending/evaluated 可发；登记只在 evaluated；
// 带未处理 review 命中就是待确认（确认登记）；放弃在未登记前可用。
test('candidate actions follow the machine state', () => {
  const pending: AssetCandidate = {
    id: 1, origin: 'probe', raw: 'x', status: 'pending', priority: 0, review_hits: [],
  }
  assert.deepEqual(candidateActions(pending), {
    canEvaluate: true, canRegister: false, needsConfirm: false, canDrop: true,
  })
  const evaluated: AssetCandidate = { ...pending, status: 'evaluated', review_hits: [] }
  assert.deepEqual(candidateActions(evaluated), {
    canEvaluate: true, canRegister: true, needsConfirm: false, canDrop: true,
  })
  const awaiting: AssetCandidate = {
    ...pending,
    status: 'evaluated',
    review_hits: [{ type: 'subdomain', key: 'a.example.com', rule: 'R1', verdict: 'review' }],
  }
  const awaitingActions = candidateActions(awaiting)
  assert.equal(awaitingActions.needsConfirm, true)
  assert.equal(awaitingActions.canRegister, true)
  assert.equal(awaitingActions.canDrop, true)
  assert.equal(candidateActions({ ...pending, status: 'registered' }).canDrop, false)
  assert.equal(candidateActions({ ...pending, status: 'dropped' }).canRegister, false)
})
