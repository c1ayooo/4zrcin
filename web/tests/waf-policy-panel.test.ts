// WAF 识别卡片（components/WafPolicyPanel.tsx）：只读态把已存策略一行项说完，
// 编辑态保存整份策略（含出站最小间隔）——不是整数的状态码或间隔当场点名，
// 服务端拒收时原因留在卡内、原策略不动。组件包打到原生元素（真实的 Radix 控件挂载时要读 DOM）。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let WafPolicyPanel: any, api: any, ApiError: any
const oldWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const oldDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')

type Settings = { waf_policy: Record<string, unknown> | null; waf_policy_error?: string }

const stored = () => ({
  waf_policy: {
    version: 1, blocked_statuses: [403, 429], rate_limited_statuses: [429],
    challenge_features: ['请完成安全验证', 'cf-mitigated'],
  },
})

const uiStub = {
  name: 'stub-cyber-ui-waf-policy',
  enforce: 'pre' as const,
  resolveId(id: string) { return id === '@cyber/ui' ? '\0stub-cyber-ui-waf-policy' : null },
  load(id: string) {
    if (id !== '\0stub-cyber-ui-waf-policy') return null
    return [
      "import React from 'react'",
      "export const buttonVariants = () => ''",
      "export const Badge = ({ children, variant, size, ...props }) => React.createElement('span', props, children)",
      "export const Button = ({ children, variant, size, ...props }) => React.createElement('button', props, children)",
      "export const Callout = ({ children, tone }) => React.createElement('div', { 'data-tone': tone }, children)",
      "export const SkeletonCard = () => React.createElement('div', null, '载入中')",
      "export const Field = ({ label, hint, error, children }) => React.createElement('div', null, React.createElement('span', null, label), children, hint ? React.createElement('span', null, hint) : null)",
      "export const Input = React.forwardRef((props, ref) => React.createElement('input', { ...props, ref }))",
      "export const Textarea = React.forwardRef((props, ref) => React.createElement('textarea', { ...props, ref }))",
    ].join('\n')
  },
}

// 卡片自己不发请求：设置页取到数后把这份状态传进来。setData 记下保存写回的内容。
function settingsFor(data: Settings | undefined, error?: string) {
  const state = {
    data, error, loading: data === undefined && !error, refreshing: false,
    reload() {}, revalidate() {},
    set: [] as Settings[],
    setData(next: Settings) { state.data = next; state.set.push(next) },
  }
  return state
}

before(async () => {
  // 不走项目配置：它的 '@cyber/ui' 别名排在插件之前，会把组件包指回真实源码。
  server = await createTestServer({
    configFile: false,
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [react(), uiStub],
    esbuild: false,
    resolve: {
      alias: [
        { find: '@cyber/theme', replacement: fileURLToPath(new URL('../packages/theme/src', import.meta.url)) },
        { find: '@', replacement: fileURLToPath(new URL('../src', import.meta.url)) },
      ],
      dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
    },
  })
  WafPolicyPanel = (await server.ssrLoadModule('/src/components/WafPolicyPanel.tsx')).WafPolicyPanel
  const lib = await server.ssrLoadModule('/src/lib/api.ts')
  api = lib.api
  ApiError = lib.ApiError
  Object.defineProperty(globalThis, 'window', {configurable: true, value: {
    setTimeout, clearTimeout, addEventListener() {}, removeEventListener() {},
  }})
  Object.defineProperty(globalThis, 'document', {configurable: true, value: {
    visibilityState: 'visible', addEventListener() {}, removeEventListener() {},
  }})
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
})

after(async () => {
  if (oldWindow) Object.defineProperty(globalThis, 'window', oldWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  if (oldDocument) Object.defineProperty(globalThis, 'document', oldDocument)
  else Reflect.deleteProperty(globalThis, 'document')
  await server.close()
})

function mount(settings: ReturnType<typeof settingsFor>, onDirtyChange?: (dirty: boolean) => void) {
  return act(async () => {
    renderer = create(React.createElement(WafPolicyPanel, { settings, onDirtyChange }))
  })
}

const text = (node: any): string =>
  typeof node === 'string' || typeof node === 'number'
    ? String(node)
    : node.children.map(text).join('')
const pageText = () => text(renderer!.root)
const has = (testId: string) => renderer!.root.findAll((node) => node.props['data-testid'] === testId).length > 0

function button(label: string) {
  const node = renderer!.root.findAllByType('button').find((n) => text(n).includes(label))
  assert.ok(node, `the button 「${label}」 must be on the card`)
  return node
}
const click = (label: string) => act(async () => { button(label).props.onClick() })
const input = (label: string) => renderer!.root.findAllByType('input').find((node) => node.props['aria-label'] === label)
const area = (label: string) => renderer!.root.findAllByType('textarea').find((node) => node.props['aria-label'] === label)
const type = (label: string, value: string, field: 'input' | 'textarea' = 'input') =>
  act(async () => { (field === 'input' ? input(label) : area(label))!.props.onChange({ target: { value } }) })
// 保存是异步的：等它那一串微任务跑完再断言。
const settle = () => act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)) })

test('a project without a policy says nothing is identified', async () => {
  await mount(settingsFor({ waf_policy: null }))
  assert.match(pageText(), /未配置：不识别 WAF，任何响应都不停驻意图。/)
  assert.equal(has('waf-policy-editor'), false)
  button('编辑')
})

test('a stored policy reads as three rows; an empty group says so', async () => {
  await mount(settingsFor({ ...stored(), waf_policy: { ...stored().waf_policy, rate_limited_statuses: null } }))
  const page = pageText()
  assert.match(page, /已启用/)
  assert.match(page, /封禁状态码403429/, 'the blocked codes are listed')
  assert.match(page, /限流状态码无/, 'an empty group is spelled out, not left blank')
  assert.match(page, /挑战页特征请完成安全验证cf-mitigated/)
})

test('a stored policy with nothing in it is not called enabled', async () => {
  await mount(settingsFor({ waf_policy: { version: 1, blocked_statuses: [], rate_limited_statuses: null, challenge_features: [] } }))
  assert.match(pageText(), /空策略/)
  assert.match(pageText(), /识别项都是空的：不会有任何响应被确认为 WAF。/)
})

test('a stored interval reads as a fourth row; alone it is said not to take effect', async () => {
  await mount(settingsFor({ waf_policy: { ...stored().waf_policy, slowdown_ms: 1500 } }))
  assert.match(pageText(), /出站最小间隔1500 毫秒/)
  await act(async () => { renderer!.unmount() })
  await mount(settingsFor({ waf_policy: { version: 1, blocked_statuses: null, rate_limited_statuses: null, challenge_features: [], slowdown_ms: 1500 } }))
  const page = pageText()
  assert.match(page, /空策略/)
  assert.match(page, /识别项都是空的：不会有任何响应被确认为 WAF，出站最小间隔 1500 毫秒不会生效。/)
})

test('a stored policy that does not validate is shown with its reason', async () => {
  await mount(settingsFor({ waf_policy: { version: 42 }, waf_policy_error: 'version: 不支持的配置版本 42（仅支持 1）' }))
  assert.match(pageText(), /已保存的策略没有通过校验，判定按未配置处理：version: 不支持的配置版本 42/)
  button('编辑')
})

test('a failed read shows the reason instead of an empty card', async () => {
  await mount(settingsFor(undefined, '项目正在删除'))
  assert.match(pageText(), /WAF 识别策略没读到：项目正在删除/)
  assert.equal(renderer!.root.findAllByType('button').some((n) => text(n).includes('编辑')), false,
    'there is nothing to edit until a policy has been read')
})

// 保存发整份策略（间隔也在表单里），服务端的响应直接写回卡片。
test('saving sends the whole policy, the interval included, and writes the response back', async () => {
  const calls: unknown[] = []
  api.saveWafPolicy = async (policy: unknown) => { calls.push(policy); return { waf_policy: policy } }
  const settings = settingsFor({ waf_policy: { ...stored().waf_policy, slowdown_ms: 1500 } })
  await mount(settings)

  await click('编辑')
  assert.equal(has('waf-policy-editor'), true)
  assert.equal(button('保存').props.disabled, true, 'an untouched policy has nothing to save')
  await type('WAF 封禁状态码', '403, 503')
  await type('WAF 挑战页特征', '请完成安全验证\n\n访问过于频繁', 'textarea')
  assert.equal(input('WAF 出站最小间隔').props.value, '1500', 'the editor opens on the stored interval')
  await type('WAF 出站最小间隔', '2000')
  assert.equal(button('保存').props.disabled, false)
  await click('保存')
  await settle()

  assert.deepEqual(calls, [{
    version: 1, blocked_statuses: [403, 503], rate_limited_statuses: [429],
    challenge_features: ['请完成安全验证', '访问过于频繁'], slowdown_ms: 2000,
  }])
  assert.deepEqual(settings.set, [{ waf_policy: {
    version: 1, blocked_statuses: [403, 503], rate_limited_statuses: [429],
    challenge_features: ['请完成安全验证', '访问过于频繁'], slowdown_ms: 2000,
  } }])
  assert.equal(has('waf-policy-editor'), false, 'the card returns to its read-only state')
  assert.match(pageText(), /403503/)
  assert.match(pageText(), /出站最小间隔2000 毫秒/)
})

// 间隔里放了放不进整数字段的东西（带单位、小数、负数）：当场点名，不保存。
test('an interval that is not a non-negative integer is named and never sent', async () => {
  const calls: unknown[] = []
  api.saveWafPolicy = async (policy: unknown) => { calls.push(policy); return { waf_policy: policy } }
  await mount(settingsFor({ waf_policy: null }))
  await click('编辑')
  await type('WAF 出站最小间隔', '1500ms')
  assert.match(pageText(), /出站最小间隔要留空或填 0 与正整数：1500ms/)
  assert.equal(button('保存').props.disabled, true)
  await click('保存')
  await settle()
  assert.deepEqual(calls, [])
})

// 清掉已存的间隔也是改动：保存的整份策略里不再带它。
test('clearing a stored interval saves the policy without it', async () => {
  const calls: unknown[] = []
  api.saveWafPolicy = async (policy: unknown) => { calls.push(policy); return { waf_policy: policy } }
  await mount(settingsFor({ waf_policy: { ...stored().waf_policy, slowdown_ms: 1500 } }))
  await click('编辑')
  await type('WAF 出站最小间隔', '')
  assert.equal(button('保存').props.disabled, false)
  await click('保存')
  await settle()
  assert.deepEqual(calls, [stored().waf_policy])
  assert.doesNotMatch(pageText(), /出站最小间隔/)
})

// 旧实现把不是数字的记号静默丢掉：操作员以为 4o3 存上了，实际策略里没有它。
test('a status code that is not an integer is named and never sent', async () => {
  const calls: unknown[] = []
  api.saveWafPolicy = async (policy: unknown) => { calls.push(policy); return { waf_policy: policy } }
  await mount(settingsFor({ waf_policy: null }))
  await click('编辑')
  await type('WAF 封禁状态码', '403, 4o3')
  assert.match(pageText(), /状态码里有一项不是整数：4o3/)
  assert.equal(button('保存').props.disabled, true)
  await click('保存')
  await settle()
  assert.deepEqual(calls, [], 'nothing is saved while a code cannot be parsed')
})

// 四项全空等于未配置：保存发送 null。
test('clearing every field saves null', async () => {
  const calls: unknown[] = []
  api.saveWafPolicy = async (policy: unknown) => { calls.push(policy); return { waf_policy: policy } }
  await mount(settingsFor({ waf_policy: { ...stored().waf_policy, slowdown_ms: 1500 } }))
  await click('编辑')
  await type('WAF 封禁状态码', '')
  await type('WAF 限流状态码', '')
  await type('WAF 挑战页特征', '', 'textarea')
  await type('WAF 出站最小间隔', '')
  await click('保存')
  await settle()
  assert.deepEqual(calls, [null])
  assert.match(pageText(), /未配置：不识别 WAF/)
})

// 服务端拒收（400）：原因留在卡片里，编辑态不关，已存策略不动。
test('a rejected save keeps the editor open with the server reason', async () => {
  api.saveWafPolicy = async () => { throw new ApiError(400, 'blocked_statuses: 状态码 99 不在 100–599 内') }
  const settings = settingsFor({ waf_policy: null })
  await mount(settings)
  await click('编辑')
  await type('WAF 封禁状态码', '99')
  await click('保存')
  await settle()
  assert.match(pageText(), /blocked_statuses: 状态码 99 不在 100–599 内/)
  assert.equal(has('waf-policy-editor'), true)
  assert.deepEqual(settings.set, [])
})

test('取消 drops the draft without saving', async () => {
  const calls: unknown[] = []
  api.saveWafPolicy = async (policy: unknown) => { calls.push(policy); return { waf_policy: policy } }
  await mount(settingsFor({ waf_policy: null }))
  await click('编辑')
  await type('WAF 限流状态码', '429')
  await click('取消')
  assert.deepEqual(calls, [])
  await click('编辑')
  assert.equal(input('WAF 限流状态码').props.value, '', 'a reopened editor reads the stored policy, not the dropped draft')
})

test('a half-filled policy reports itself as an unsaved draft', async () => {
  const dirty: boolean[] = []
  await mount(settingsFor({ waf_policy: null }), (value) => { dirty.push(value) })
  await click('编辑')
  assert.equal(dirty.at(-1), false)
  await type('WAF 封禁状态码', '403')
  assert.equal(dirty.at(-1), true)
  await click('取消')
  assert.equal(dirty.at(-1), false, 'leaving the editor clears the draft')
})
