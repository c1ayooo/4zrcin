// The WAF settings panel renders the three operator inputs and saves them as
// the wire object over PUT /api/projects/{id}. Server-side validation names
// the offending field, so the panel only shapes the payload.
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let WafPolicyPanel: any
const saved: unknown[] = []

function wafProject(wafPolicy: unknown) {
  return {
    id: 'p_alpha', name: 'Alpha', created: '2026-01-01T00:00:00Z',
    intents: 0, facts: 0, evidence: 0, running: 0, max_runs_effective: 4,
    waf_policy: wafPolicy,
  }
}

before(async () => {
  server = await createTestServer({
    root: new URL('..', import.meta.url).pathname,
  })
  WafPolicyPanel = (await server.ssrLoadModule('/src/components/WafPolicyPanel.tsx')).WafPolicyPanel
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
  saved.length = 0
})

after(async () => {
  await server.close()
})

const input = (label: string) => renderer!.root.findAllByType('input').find(node => node.props['aria-label'] === label)
const textarea = (label: string) => renderer!.root.findAllByType('textarea').find(node => node.props['aria-label'] === label)
const button = (label: string) =>
  renderer!.root.findAll(node => typeof node.props?.onClick === 'function')
    .find(node => JSON.stringify(node.props.children ?? '').includes(label))

test('the panel saves the three operator inputs as the wire object', async () => {
  const originalFetch = globalThis.fetch
  globalThis.fetch = async (_url, init) => {
    saved.push(init?.body ? JSON.parse(String(init.body)) : undefined)
    return new Response(JSON.stringify(wafProject({
      version: 1, blocked_statuses: [403, 503], rate_limited_statuses: [429],
      challenge_features: ['请完成安全验证', 'cf-mitigated'],
    })))
  }
  try {
    await act(async () => { renderer = create(React.createElement(WafPolicyPanel, { project: wafProject(null), onSaved: () => {}, onDirty: () => {} })) })
    await act(async () => {
      input('Alpha 的 WAF 封禁状态码').props.onChange({ target: { value: '403, 503' } })
      input('Alpha 的 WAF 限流状态码').props.onChange({ target: { value: '429' } })
      textarea('Alpha 的 WAF 挑战页特征').props.onChange({ target: { value: '请完成安全验证\ncf-mitigated' } })
    })
    await act(async () => { button('保存 WAF 识别').props.onClick() })
    assert.equal(saved.length, 1)
    assert.deepEqual(saved[0], {
      waf_policy: {
        version: 1,
        blocked_statuses: [403, 503],
        rate_limited_statuses: [429],
        challenge_features: ['请完成安全验证', 'cf-mitigated'],
      },
    })
  } finally {
    globalThis.fetch = originalFetch
  }
})

// The fourth operator input: a filled interval saves slowdown_ms; an empty
// one saves without the key — no slowdown, no preset number.
test('the panel saves the outbound slowdown interval only when filled', async () => {
  const originalFetch = globalThis.fetch
  globalThis.fetch = async (_url, init) => {
    saved.push(init?.body ? JSON.parse(String(init.body)) : undefined)
    return new Response(JSON.stringify(wafProject({
      version: 1, blocked_statuses: [403], slowdown_ms: 1500,
    })))
  }
  try {
    await act(async () => { renderer = create(React.createElement(WafPolicyPanel, { project: wafProject(null), onSaved: () => {}, onDirty: () => {} })) })
    await act(async () => { input('Alpha 的 WAF 出站最小间隔').props.onChange({ target: { value: '1500' } }) })
    await act(async () => { button('保存 WAF 识别').props.onClick() })
    assert.deepEqual(saved[0], { waf_policy: { version: 1, blocked_statuses: [], rate_limited_statuses: [], challenge_features: [], slowdown_ms: 1500 } })

    await act(async () => {
      renderer!.unmount()
      renderer = create(React.createElement(WafPolicyPanel, { project: wafProject(null), onSaved: () => {}, onDirty: () => {} }))
    })
    await act(async () => { button('保存 WAF 识别').props.onClick() })
    assert.deepEqual(saved[1], { waf_policy: { version: 1, blocked_statuses: [], rate_limited_statuses: [], challenge_features: [] } })
  } finally {
    globalThis.fetch = originalFetch
  }
})

// An unchanged panel cannot resend: the save button stays disabled.
test('invalid stored policy shows the enforcement annotation until fixed', async () => {
  const info = (wafPolicyError?: string) => ({
    ...wafProject({ version: 99, blocked_statuses: [403] }),
    waf_policy_error: wafPolicyError,
  })
  await act(async () => {
    renderer = create(React.createElement(WafPolicyPanel, { project: info('waf_policy 配置无效：version 不支持'), onSaved: () => {}, onDirty: () => {} }))
  })
  let text = JSON.stringify(renderer!.toJSON())
  assert.ok(text.includes('已保存的 waf_policy 未通过校验'), '标注出现')
  assert.ok(text.includes('version 不支持'), '原因上屏')

  await act(async () => {
    renderer!.unmount()
    renderer = create(React.createElement(WafPolicyPanel, { project: info(undefined), onSaved: () => {}, onDirty: () => {} }))
  })
  text = JSON.stringify(renderer!.toJSON())
  assert.ok(!text.includes('未通过校验'), '修正后标注消失')
})

// 存了原值但校验失败时，编辑不受影响（输入框不因标注锁死）。
test('invalid stored policy does not lock editing', async () => {
  await act(async () => {
    renderer = create(React.createElement(WafPolicyPanel, { project: infoLike('version 不支持'), onSaved: () => {}, onDirty: () => {} }))
  })
  const inputs = renderer!.root.findAllByType('input')
  assert.ok(inputs.length > 0 && !inputs[0].props.disabled, '输入框不因标注禁用')
})

function infoLike(err: string) {
  return { ...wafProject({ version: 99, blocked_statuses: [403] }), waf_policy_error: err }
}

test('the panel keeps an unchanged save disabled', async () => {
  await act(async () => { renderer = create(React.createElement(WafPolicyPanel, { project: wafProject({ version: 1, blocked_statuses: [403] }), onSaved: () => {}, onDirty: () => {} })) })
  assert.equal(button('保存 WAF 识别').props.disabled, true)
})

// W2 的复现：手编 manifest 写入无效 waf_policy（绕过保存接口的校验）时，
// 面板要显示「存了原值但未生效」的标注与原因；修正后标注消失。
test('invalid stored policy shows the enforcement annotation until fixed', async () => {
  const info = (wafPolicyError?: string) => ({
    id: 'p1',
    waf_policy: wafPolicyError === undefined ? { version: 1, blocked_statuses: [403], rate_limited_statuses: [], challenge_features: [] } : { version: 99, blocked_statuses: [403], rate_limited_statuses: [], challenge_features: [] },
    waf_policy_error: wafPolicyError,
  })
  const project = { current: info('waf_policy 配置无效：version 不支持') }
  await act(async () => { renderer = create(React.createElement(WafPolicyPanel, { project: project.current, onSaved: () => {}, onDirty: () => {} })) })
  let text = JSON.stringify(renderer!.toJSON())
  assert.ok(text.includes('已保存的 waf_policy 未通过校验'), '标注出现')
  assert.ok(text.includes('version 不支持'), '原因上屏')

  // 修正后标注消失（面板随 project 重读）。
  await act(async () => {
    renderer!.unmount()
    renderer = create(React.createElement(WafPolicyPanel, { project: info(undefined), onSaved: () => {}, onDirty: () => {} }))
  })
  text = JSON.stringify(renderer!.toJSON())
  assert.ok(!text.includes('未通过校验'), '修正后标注消失')
})

// 存了原值但校验失败时，编辑不受影响（输入框可用，不因标注锁死）。
test('invalid stored policy does not lock editing', async () => {
  const project = {
    id: 'p1',
    waf_policy: { version: 99, blocked_statuses: [403], rate_limited_statuses: [], challenge_features: [] },
    waf_policy_error: 'waf_policy 配置无效：version 不支持',
  }
  await act(async () => { renderer = create(React.createElement(WafPolicyPanel, { project, onSaved: () => {}, onDirty: () => {} })) })
  const inputs = renderer!.root.findAllByType('input')
  assert.ok(inputs.length > 0 && !inputs[0].props.disabled, '输入框不因标注禁用')
})
