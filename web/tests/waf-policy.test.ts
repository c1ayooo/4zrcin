// WAF 识别策略的前端面（lib/waf-policy.ts）：草稿回读、文本与数字的整形、保存内容。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  parseFeatures,
  parseSlowdown,
  parseStatusCodes,
  wafPolicyConfig,
  wafPolicyDirty,
  wafPolicyDraft,
  wafPolicyHasEntries,
} from '../src/lib/waf-policy.ts'
import type { WafPolicyConfig } from '../src/lib/types.ts'

const stored: WafPolicyConfig = {
  version: 1, blocked_statuses: [403, 429], rate_limited_statuses: null, challenge_features: ['请完成安全验证', 'cf-mitigated'],
}

// 草稿从清单里的策略回读；缺省的列表（JSON null）读成空，未配置读成全空。
test('the draft restores from the stored policy', () => {
  assert.deepEqual(wafPolicyDraft(null), { blocked: '', rateLimited: '', features: '', slowdown: '' })
  assert.deepEqual(wafPolicyDraft(stored), {
    blocked: '403, 429', rateLimited: '', features: '请完成安全验证\ncf-mitigated', slowdown: '',
  })
  assert.equal(wafPolicyDraft({ ...stored, slowdown_ms: 1500 }).slowdown, '1500')
  assert.equal(wafPolicyDraft({ ...stored, slowdown_ms: 0 }).slowdown, '', 'a stored 0 is no slowdown')
})

// 间隔：空串是不减速；0 与正整数原样收下；其余（小数、负数、带单位）点名，
// 不静默当成不减速。
test('the interval is empty, zero or a positive integer', () => {
  assert.deepEqual(parseSlowdown(''), { ms: 0 })
  assert.deepEqual(parseSlowdown('  '), { ms: 0 })
  assert.deepEqual(parseSlowdown('0'), { ms: 0 })
  assert.deepEqual(parseSlowdown(' 1500 '), { ms: 1500 })
  for (const raw of ['1.5', '-5', '1500ms', '快一点']) {
    assert.deepEqual(parseSlowdown(raw), { ms: 0, invalid: raw.trim() }, raw)
  }
})

// 状态码按逗号、中文逗号或空白拆开；不是整数的一项点名停下，不静默丢掉。
test('status codes split on commas and whitespace and name a non-integer', () => {
  assert.deepEqual(parseStatusCodes('403, 429'), { codes: [403, 429] })
  assert.deepEqual(parseStatusCodes('403，429 503'), { codes: [403, 429, 503] })
  assert.deepEqual(parseStatusCodes('  '), { codes: [] })
  assert.deepEqual(parseStatusCodes('403, 4o3, 429'), { codes: [403], invalid: '4o3' })
  assert.deepEqual(parseStatusCodes('40.5'), { codes: [], invalid: '40.5' })
})

// 特征每行一条：行尾空白与空行不计，行首空白是特征的一部分。
test('features are one per line with trailing space dropped', () => {
  assert.deepEqual(parseFeatures('请完成安全验证  \n\n  cf-mitigated\n'), ['请完成安全验证', '  cf-mitigated'])
  assert.deepEqual(parseFeatures(''), [])
})

// 保存内容：四项全空发 null；其余发整对象，version 固定。间隔为 0 时不带
// slowdown_ms（清单里缺省就是不减速），只填了间隔也是一份策略。
test('the save sends the whole policy or an explicit clear', () => {
  const empty = { blocked: [], rateLimited: [], features: [], slowdown: 0 }
  assert.equal(wafPolicyConfig(empty), null)
  assert.deepEqual(
    wafPolicyConfig({ ...empty, blocked: [403], rateLimited: [429], features: ['cf-mitigated'], slowdown: 1500 }),
    {
      version: 1, blocked_statuses: [403], rate_limited_statuses: [429],
      challenge_features: ['cf-mitigated'], slowdown_ms: 1500,
    },
  )
  assert.equal('slowdown_ms' in wafPolicyConfig({ ...empty, blocked: [403] })!, false)
  assert.deepEqual(wafPolicyConfig({ ...empty, slowdown: 800 }),
    { version: 1, blocked_statuses: [], rate_limited_statuses: [], challenge_features: [], slowdown_ms: 800 })
})

// 改动按保存后的内容算：分隔符与空行的差异不算改动。
test('dirty compares what would be saved, not the raw text', () => {
  assert.equal(wafPolicyDirty(stored, wafPolicyDraft(stored)), false)
  assert.equal(wafPolicyDirty(stored, { ...wafPolicyDraft(stored), blocked: '403,429' }), false)
  assert.equal(wafPolicyDirty(stored, { ...wafPolicyDraft(stored), blocked: '403,429,503' }), true)
  assert.equal(wafPolicyDirty(stored, { ...wafPolicyDraft(stored), features: '请完成安全验证\ncf-mitigated\n\n' }), false)
  assert.equal(wafPolicyDirty(stored, { ...wafPolicyDraft(stored), rateLimited: '429' }), true)
  assert.equal(wafPolicyDirty(null, wafPolicyDraft(null)), false)
  assert.equal(wafPolicyDirty({ ...stored, blocked_statuses: null }, { ...wafPolicyDraft(null), blocked: '403' }), true)
  const slowing = { ...stored, slowdown_ms: 1500 }
  assert.equal(wafPolicyDirty(slowing, { ...wafPolicyDraft(slowing), slowdown: ' 1500 ' }), false)
  assert.equal(wafPolicyDirty(slowing, { ...wafPolicyDraft(slowing), slowdown: '' }), true, 'clearing the interval is a change')
  assert.equal(wafPolicyDirty(stored, { ...wafPolicyDraft(stored), slowdown: '0' }), false, 'an explicit 0 is the stored unset')
  assert.equal(wafPolicyDirty(stored, { ...wafPolicyDraft(stored), slowdown: '1500' }), true)
})

test('a stored policy with nothing in it is not reported as having entries', () => {
  assert.equal(wafPolicyHasEntries(null), false)
  assert.equal(wafPolicyHasEntries({ ...stored, blocked_statuses: [], challenge_features: null }), false)
  assert.equal(wafPolicyHasEntries({ ...stored, blocked_statuses: [], challenge_features: null, slowdown_ms: 1500 }), false,
    'an interval alone identifies nothing')
  assert.equal(wafPolicyHasEntries(stored), true)
})
