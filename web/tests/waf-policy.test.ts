// The WAF identification pieces that are plain TypeScript: the fixed
// reason→badge mapping, and the settings save contract over
// PUT /api/projects/{id} (null clears, an object carries version + the three
// operator groups). The panel rendering lives in waf-policy-panel.test.ts.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { wafReasonLabel } from '../src/lib/format.ts'
import { api } from '../src/lib/api.ts'

test('wafReasonLabel is the fixed badge mapping', () => {
  assert.equal(wafReasonLabel('blocked'), 'WAF 封禁')
  assert.equal(wafReasonLabel('challenge'), 'WAF 挑战')
  assert.equal(wafReasonLabel('rate_limited'), 'WAF 限流')
  // an unknown reason still names the family instead of guessing
  assert.equal(wafReasonLabel(undefined), 'WAF 风险')
  assert.equal(wafReasonLabel('nope'), 'WAF 风险')
})

test('updateProject accepts waf_policy beside the other settings', async () => {
  const originalFetch = globalThis.fetch
  let sent: { url?: string; method?: string; body?: unknown } = {}
  globalThis.fetch = async (url, init) => {
    sent = { url: String(url), method: init?.method, body: init?.body ? JSON.parse(String(init.body)) : undefined }
    return new Response('{}')
  }
  try {
    await api.updateProject('p_alpha', { max_runs: 2, waf_policy: null })
    assert.equal(sent.url, '/api/projects/p_alpha')
    assert.equal(sent.method, 'PUT')
    assert.deepEqual(sent.body, { max_runs: 2, waf_policy: null })
  } finally {
    globalThis.fetch = originalFetch
  }
})

// The wait card is the operator's continue face for a WAF stop: it shares the
// card's single complete() path (one endpoint, the kind only changes the
// badge and the wording), so no new API exists to wire.
test('the wait card continues a WAF stop through the existing endpoint', async () => {
  const { readFileSync } = await import('node:fs')
  const source = readFileSync(new URL('../src/components/OperatorWaitCard.tsx', import.meta.url), 'utf8')
  assert.match(source, /api\.completeOperator\(item\.intent_id, item\.request\.id, response, skipping \? 'unavailable' : 'completed'\)/)
  assert.match(source, /wafReasonLabel\(item\.request\.reason\)/)
  assert.match(source, /风险已解除，继续派发/)
})
