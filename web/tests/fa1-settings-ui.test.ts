// Settings surface: one tab stop for the tablist, autofill/input hints on the
// credential and address-like fields, and submit-time validation that marks the
// field instead of only showing a payload-level error.
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'
import { installFormElementShim } from './helpers/dom.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let SettingsPage: any, ConfirmProvider: any, api: any, ApiError: any, Callout: any
const storage = new Map<string, string>()
const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const originalDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')

before(async () => {
  // The settings page now contains a Switch; Radix reads `HTMLFormElement`
  // directly, and react-test-renderer has no DOM to provide it.
  installFormElementShim()
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  SettingsPage = (await server.ssrLoadModule('/src/views/Settings.tsx')).SettingsPage
  ConfirmProvider = (await server.ssrLoadModule('@cyber/ui')).ConfirmProvider
  ;({ Callout } = await server.ssrLoadModule('@cyber/ui'))
  ;({ api, ApiError } = await server.ssrLoadModule('/src/lib/api.ts'))
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      location: { pathname: '/g/', search: '', hash: '' },
      sessionStorage: { getItem: (key: string) => storage.get(key) ?? null, setItem: (key: string, value: string) => storage.set(key, value) },
      addEventListener() {},
      removeEventListener() {},
      // 设置页的组件树用到全套计时器：usePoll 用 setInterval/clearInterval，
      // useDebounced 用 setTimeout/clearTimeout（缺了会在渲染中途抛
      // "window.clearTimeout is not a function"，测试文件随机中断）。
      // requestAnimationFrame 补齐给可能的滚动/动画路径，回调退化为宏任务。
      setInterval,
      clearInterval,
      setTimeout,
      clearTimeout,
      requestAnimationFrame: (cb: (now: number) => void) => setTimeout(() => cb(performance.now()), 0) as unknown as number,
      cancelAnimationFrame: (id: number) => clearTimeout(id),
    },
  })
  Object.defineProperty(globalThis, 'document', { configurable: true, value: { visibilityState: 'visible', addEventListener() {}, removeEventListener() {} } })
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
  storage.clear()
})

after(async () => {
  if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  if (originalDocument) Object.defineProperty(globalThis, 'document', originalDocument)
  else Reflect.deleteProperty(globalThis, 'document')
  await server?.close()
})

// GET /api/llm-route 的空链形态：模型 tab 的记录表单在空链上渲染。
const emptyRoute = { connections: [] as unknown[], keys: [] as unknown[], run: {}, managed: false, current: { configured: false } }

async function mountSettings(saved: Record<string, unknown> = {}, egress: Record<string, unknown> = { mode: 'direct', configured: false, capture: true }, route: Record<string, unknown> = emptyRoute) {
  const settings = { base_url: 'http://gateway.test/v1', model: 'route', provider: 'openai', api_key_set: true, configured: true, ...saved }
  api.settings = async () => settings
  api.llmRoute = async () => route
  api.projectIndex = async () => ({ projects: [] })
  api.runtimeSettings = async () => ({
    auxiliary_concurrency: 1, max_auxiliary_concurrency: 8,
    max_runs: null, max_runs_effective: 3, max_workers: null, max_workers_effective: 0,
  })
  api.egress = async () => egress
  await act(async () => { renderer = create(React.createElement(ConfirmProvider, null, React.createElement(SettingsPage))) })
  return settings
}

/** Text under one rendered component, for finding a callout by its sentence. */
function renderedText(node: any): string {
  if (typeof node === 'string') return node
  return ((node?.children ?? []) as any[]).map(renderedText).join('')
}

function button(label: string) {
  return renderer!.root.findAllByType('button').find((node) => node.children.some((child: unknown) => String(child).trim() === label))!
}

test('settings shows saved gateway and proxy configuration', async () => {
  // Gateway settings already reached the host, but the page had no way to
  // distinguish an enabled instance or a selected proxy from an empty file.
  await mountSettings({ gateway: { instances: 2, enabled: 1, proxy_configured: true } })
  const page = JSON.stringify(renderer!.toJSON())
  assert.match(page, /工具 API 网关/)
  assert.match(page, /2 个实例，1 个启用/)
  assert.match(page, /Cyberhub 代理/)
  assert.match(page, /已保存配置 · 只读/)
})

test('the gateway panel edits masked YAML and applies it', async () => {
  // The card used to be read-only while the harness section could only be
  // changed by hand-editing cyber.yaml. Exercise the editor and the save
  // outcome: a changed gateway section is read at scan start, so the notice
  // must be the restart, not a false "online".
  const document = "gateway:\n  fofa:\n    base_url: https://gw.test/fofa\n    key: '***'\ncyberhub:\n  proxy: office\n"
  const original = await mountSettings({
    gateway: { instances: 1, enabled: 1, proxy_configured: true, editable: true, document },
  })
  const field = () => renderer!.root.findAllByProps({ 'aria-label': '工具 API 网关配置' }).find(node => typeof node.type === 'string')!
  assert.equal(field().props.value, document)
  assert.match(JSON.stringify(renderer!.toJSON()), /已保存配置 · 可编辑/)

  const writes: { document: string }[] = []
  const edited = document.replace('https://gw.test/fofa', 'https://new.test/fofa')
  api.saveGateway = async (body: { document: string }) => {
    writes.push(body)
    return {
      ...original,
      gateway: { ...original.gateway, document: body.document },
      applied: 'saved',
      requires_restart: true,
      restart_reason: '工具 API 网关只在 scan 启动时读取',
    }
  }
  await act(async () => { field().props.onChange({ target: { value: edited } }) })
  await act(async () => { await button('保存并应用网关配置').props.onClick() })
  assert.deepEqual(writes, [{ document: edited }])
  assert.equal(field().props.value, edited, 'the draft is reconciled with the saved document')
  const page = JSON.stringify(renderer!.toJSON())
  assert.match(page, /需要重启后生效/)
  assert.match(page, /工具 API 网关只在 scan 启动时读取/)
})

test('a rejected gateway document shows the server reason', async () => {
  const document = "gateway:\n  fofa:\n    key: '***'\ncyberhub:\n  proxy: ''\n"
  await mountSettings({ gateway: { instances: 1, enabled: 1, proxy_configured: false, editable: true, document } })
  api.saveGateway = async () => { throw new ApiError(400, '工具 API 网关配置无效：gateway.fofa.enabled 必须是 true 或 false') }
  const field = () => renderer!.root.findAllByProps({ 'aria-label': '工具 API 网关配置' }).find(node => typeof node.type === 'string')!
  await act(async () => { field().props.onChange({ target: { value: document.replace("key: '***'", "enabled: 'false'") } }) })
  await act(async () => { await button('保存并应用网关配置').props.onClick() })
  assert.equal(field().props['aria-invalid'], true)
  assert.match(JSON.stringify(renderer!.toJSON()), /enabled 必须是 true 或 false/)
})

test('guardrail settings can save a judge and display the saved outcome', async () => {
  // The settings page previously exposed only the read-only summary even when
  // the operator needed to enable a judge. Exercise the form and API boundary.
  const original = await mountSettings({ guardrail_editable: true, guardrail: { provider: 'none', configured: false } })
  await act(async () => renderer!.root.findAllByType('select').find(node => node.props['aria-label'] === '审批裁判')!.props.onChange({ target: { value: 'llm' } }))
  assert.ok(renderer!.root.findAllByType('input').some(node => node.props.name === 'llm_model'))
  const writes: unknown[] = []
  api.saveGuardrail = async (body: unknown) => {
    writes.push(body)
    return { ...original, guardrail: { provider: 'llm', configured: true }, applied: 'restart' }
  }
  const previous = globalThis.FormData
  let reset = false
  try {
    globalThis.FormData = class {
      entries() { return [['llm_base_url', 'http://fixture.test/v1'], ['llm_model', 'judge'], ['llm_api_key', 'fixture-key']] }
    } as unknown as typeof FormData
    const form = renderer!.root.findAllByType('form').find(node => node.findAllByType('input').some(input => input.props.name === 'llm_model'))!
    await act(async () => form.props.onSubmit({ preventDefault() {}, currentTarget: { reset() { reset = true } } }))
  } finally {
    globalThis.FormData = previous
  }
  assert.deepEqual(writes, [{ provider: 'llm', llm_base_url: 'http://fixture.test/v1', llm_model: 'judge', llm_api_key: 'fixture-key' }])
  assert.ok(reset)
  assert.match(JSON.stringify(renderer!.toJSON()), /正在按新配置重启/)
})

test('saving the search-credential panel preserves an unsaved retention draft', async () => {
  const original = await mountSettings()
  api.saveSettings = async (patch: Record<string, unknown>) => ({ ...original, ...patch })
  const field = (label: string) => renderer!.root.findAllByProps({ 'aria-label': label }).find((node) => typeof node.type === 'string')!
  // Blank stored values are valid baselines. Refreshing settings after a save
  // used to treat them as unloaded and replace unsaved changes in other cards.
  // MCP 配置已迁到应用目录页；搜索凭据面板仍与保留上限同处一个 tab，用它验证
  // 同一 save 的兄弟卡片未保存草稿不被重置。
  await act(async () => {
    field('Tavily 搜索 Key').props.onChange({ target: { value: 'tvly-preview' } })
    field('捕获保留上限（MiB）').props.onChange({ target: { value: '4096' } })
  })
  await act(async () => { await button('保存搜索凭据').props.onClick() })
  // The retention draft in the other card must survive the sibling save.
  assert.equal(field('捕获保留上限（MiB）').props.value, '4096')
})

test('the settings tablist has one tab stop and arrow keys move it with the panel', async () => {
  // 期望值是写死的字面量（7 个标签及其顺序），不从 Settings.tsx 的 SETTINGS_TABS
  // 自动对齐：这条测试的意义是独立核对页面。现状 7 档 = 5ccb2b1 的 6 档拆分
  // （模型连接、工具与扩展、测绘源、出口与流量、运行与围栏、账号）加上 4zherald
  // 的版本与更新（落在账号之前）；曾按 3 档断言，拆分后连面板 id
  // （settings-panel-projects 等）都指向不存在的节点。
  await mountSettings()
  const list = renderer!.root.findByProps({ role: 'tablist' })
  const tabs = () => renderer!.root.findAll((node) => node.type === 'button' && node.props.role === 'tab')
  assert.deepEqual(tabs().map((node: any) => renderedText(node)), [
    '模型连接', '工具与扩展', '测绘源', '出口与流量', '运行与围栏', '版本与更新', '账号',
  ])
  assert.deepEqual(tabs().map((node: any) => node.props['aria-selected']), [true, false, false, false, false, false, false])
  assert.deepEqual(tabs().map((node: any) => node.props.tabIndex), [0, -1, -1, -1, -1, -1, -1])
  assert.equal(tabs()[0].props['aria-controls'], 'settings-panel-model')

  await act(async () => { list.props.onKeyDown({ key: 'ArrowRight', preventDefault() {} }) })
  assert.deepEqual(tabs().map((node: any) => node.props['aria-selected']), [false, true, false, false, false, false, false])
  assert.deepEqual(tabs().map((node: any) => node.props.tabIndex), [-1, 0, -1, -1, -1, -1, -1])
  assert.equal(renderer!.root.findByProps({ id: 'settings-panel-model' }).props.hidden, true)
  assert.equal(renderer!.root.findByProps({ id: 'settings-panel-tools' }).props.hidden, false)

  await act(async () => { list.props.onKeyDown({ key: 'End', preventDefault() {} }) })
  assert.deepEqual(tabs().map((node: any) => node.props['aria-selected']), [false, false, false, false, false, false, true])
  assert.deepEqual(tabs().map((node: any) => node.props.tabIndex), [-1, -1, -1, -1, -1, -1, 0])
  assert.equal(renderer!.root.findByProps({ id: 'settings-panel-account' }).props.hidden, false)
  assert.equal(renderer!.root.findByProps({ id: 'settings-panel-ops' }).props.hidden, true)

  await act(async () => { list.props.onKeyDown({ key: 'Home', preventDefault() {} }) })
  assert.deepEqual(tabs().map((node: any) => node.props['aria-selected']), [true, false, false, false, false, false, false])
  assert.deepEqual(tabs().map((node: any) => node.props.tabIndex), [0, -1, -1, -1, -1, -1, -1])
})

test('the model record form carries autofill hygiene on address, model and key fields', async () => {
  await mountSettings()
  const baseURL = renderer!.root.findByProps({ 'aria-label': '接口地址' })
  assert.equal(baseURL.props.autoComplete, 'url')
  assert.equal(baseURL.props.inputMode, 'url')
  assert.equal(baseURL.props.spellCheck, false)
  assert.equal(renderer!.root.findByProps({ 'aria-label': '模型名称' }).props.autoComplete, 'off')
  const key = renderer!.root.findByProps({ 'aria-label': 'API Key' })
  assert.equal(key.props.type, 'password')
  assert.equal(key.props.autoComplete, 'off')
})

test('a failed connectivity check blocks saving the record and shows the reason', async () => {
  let checks = 0
  let routes: unknown[] = []
  api.checkModel = async () => { checks++; return { available: false, error: '网关拒绝：401' } }
  api.saveLlmRoute = async (body: unknown) => { routes.push(body); return { saved: true, managed: true } }
  await mountSettings()
  // 挂载本身不探测：校验只在点保存时发生。
  assert.equal(checks, 0)
  await act(async () => button('校验并保存').props.onClick())
  assert.equal(checks, 1)
  assert.equal(routes.length, 0, 'a failed probe must not reach the route API')
  assert.ok(JSON.stringify(renderer!.toJSON()).includes('网关拒绝：401'))
  // 探测通过后放行。
  api.checkModel = async () => ({ available: true, returned_model: 'route' })
  await act(async () => button('校验并保存').props.onClick())
  assert.equal(routes.length, 1)
  // Key 留空：第一条记录继承当前生效的 Key（写体不带 api_key）。
  assert.equal('api_key' in (routes[0] as any).keys[0], false)
})

test('an invalid model-number draft is caught before the request', async () => {
  let checks = 0
  let routes: any[] = []
  api.checkModel = async () => { checks++; return { available: true, returned_model: 'route' } }
  api.saveLlmRoute = async (body: any) => { routes.push(body); return { saved: true, managed: true } }
  await mountSettings()
  const field = () => renderer!.root.findByProps({ 'aria-label': '上下文窗口' })
  await act(async () => { field().props.onChange({ target: { value: 'abc' } }) })
  await act(async () => { await button('校验并保存').props.onClick() })
  assert.equal(checks, 0, 'the invalid draft must not even reach the probe')
  assert.equal(routes.length, 0, 'the invalid draft must not reach the route API')
  assert.ok(JSON.stringify(renderer!.toJSON()).includes('上下文窗口与输出上限必须是非负整数'))

  await act(async () => { field().props.onChange({ target: { value: '128000' } }) })
  await act(async () => { await button('校验并保存').props.onClick() })
  assert.equal(checks, 1)
  assert.equal(routes.length, 1)
  assert.equal(routes[0].connections[0].context_window, 128000)
})

// 模型记录的分支：链上还没有记录时渲染新建表单（预填自 GET /api/settings）；
// 一旦有记录，改为记录卡（模型字段改由 /api/llm-route 保存，不再出现可编辑
// 的「模型名称」）。
// 复现边界：keys 非空但可用号只有 1 个也必须替换——按链是否接管，不按可用数。
test('an empty chain shows the create form; a chain replaces it with record cards', async () => {
  const chain: any = {
    connections: [{ id: 'conn-1', label: '默认', base_url: 'http://gateway.test/v1', model: 'route' }],
    keys: [{ id: 'k1', connection_id: 'conn-1', label: '主号', hint: '····1111' }],
    run: {}, managed: false, current: { key_id: 'k1', configured: true },
  }
  await mountSettings({}, undefined, emptyRoute)
  assert.ok(renderer!.root.findAllByProps({ 'data-testid': 'record-form-create' }).length > 0)
  assert.equal(renderer!.root.findAllByProps({ 'data-testid': 'route-chain-current' }).length, 0)
  await act(async () => { renderer!.unmount(); renderer = undefined })

  await mountSettings({}, undefined, chain)
  assert.equal(renderer!.root.findAllByProps({ 'data-testid': 'record-form-create' }).length, 0,
    'the chain owns model fields; the create form must not be reachable')
  assert.ok(renderer!.root.findAllByProps({ 'data-testid': 'route-chain-current' }).length > 0)
  assert.ok(renderer!.root.findAllByProps({ 'data-testid': 'route-record' }).length > 0)
  // 记录卡在编辑态之外没有可编辑的模型字段。
  assert.equal(renderer!.root.findAllByProps({ 'aria-label': '模型名称' }).length, 0)
})

test('runtime concurrency rejects an out-of-range value and focuses the field', async () => {
  const writes: any[] = []
  api.saveRuntimeSettings = async (body: any) => { writes.push(body); return { auxiliary_concurrency: body.auxiliary_concurrency, max_auxiliary_concurrency: 8 } }
  await mountSettings()
  const field = () => renderer!.root.findByProps({ 'aria-label': '复核与报告并发' })
  assert.equal(field().props.required, true)
  assert.equal(field().props.inputMode, 'numeric')
  await act(async () => { field().props.onChange({ target: { value: '99' } }) })
  await act(async () => { await button('保存并发').props.onClick() })
  assert.deepEqual(writes, [])
  assert.equal(field().props['aria-invalid'], true)
  assert.ok(JSON.stringify(renderer!.toJSON()).includes('1–8'))

  await act(async () => { field().props.onChange({ target: { value: '3' } }) })
  await act(async () => { await button('保存并发').props.onClick() })
  assert.deepEqual(writes, [{ auxiliary_concurrency: 3 }])
})

test('intent concurrency sends only the edited field: blank inherits, 0 stays uncapped', async () => {
  const writes: any[] = []
  api.saveRuntimeSettings = async (body: any) => {
    writes.push(body)
    return {
      auxiliary_concurrency: 1, max_auxiliary_concurrency: 8,
      max_runs: body.max_runs ?? null, max_runs_effective: body.max_runs ?? 3,
      max_workers: body.max_workers ?? null, max_workers_effective: body.max_workers ?? 0,
    }
  }
  await mountSettings()
  const runs = () => renderer!.root.findByProps({ 'aria-label': 'executor并发默认' })
  // Both concurrency panels label their button "保存并发", so the page-level
  // finder cannot tell them apart: take the one inside this field's own form.
  const save = () => {
    let node: any = runs()
    while (node && node.type !== 'form') node = node.parent
    return node.findAllByType('button').find((b: any) => b.children.some((c: unknown) => String(c).trim() === '保存并发'))!
  }

  await act(async () => { runs().props.onChange({ target: { value: '-1' } }) })
  await act(async () => { await save().props.onClick() })
  assert.deepEqual(writes, [])
  assert.equal(runs().props['aria-invalid'], true)

  // 0 is a value, not "unset": it must reach the request as 0.
  await act(async () => { runs().props.onChange({ target: { value: '0' } }) })
  await act(async () => { await save().props.onClick() })
  assert.deepEqual(writes, [{ max_runs: 0 }])

  // Clearing the field is a request too: null hands the default back to the
  // startup flag.
  await act(async () => { runs().props.onChange({ target: { value: '' } }) })
  await act(async () => { await save().props.onClick() })
  assert.deepEqual(writes[1], { max_runs: null })
})

test('the egress panel separates the saved selection from the probe', async () => {
  // Two different questions: what is configured (an instance or a URL) and
  // whether this machine can still get out through it. A failed probe is a
  // measurement, not a configuration error.
  await mountSettings(
    { gateway: { instances: 1, enabled: 1, proxy_configured: true, editable: true, document: "gateway:\n  office:\n    kind: clash\n    url: '***'\ncyberhub:\n  proxy: office\n" } },
    {
      mode: 'subscription', configured: true, egress: 'office', capture: true,
      probe: { ok: false, duration_ms: 183, error: 'dial tcp 127.0.0.1:7890: connectex: refused', at: '2026-11-27T06:00:00Z', target: 'https://example.com/' },
    },
  )
  const page = JSON.stringify(renderer!.toJSON())
  assert.match(page, /出口状态/)
  assert.match(page, /订阅 · office/)
  assert.match(page, /不通/)
  assert.match(page, /dial tcp 127\.0\.0\.1:7890/)
})

test('the egress panel flags a selection the scan would reject', async () => {
  await mountSettings({}, { mode: 'subscription', configured: true, capture: true, invalid: '有 2 个 clash 实例（a、b）但 cyberhub.proxy 未指定' })
  assert.match(JSON.stringify(renderer!.toJSON()), /有 2 个 clash 实例/)
})

test('a check that cannot run is a warning, not a red egress', async () => {
  // The distinction is the point of probe_error: the check did not reach the
  // network, so a destructive callout would claim a measurement nobody made.
  await mountSettings({}, {
    mode: 'direct', configured: false, capture: true,
    probe_error: '本机宿主没有可用的 scan 二进制',
  })
  assert.match(JSON.stringify(renderer!.toJSON()), /检测无法运行：本机宿主没有可用的 scan 二进制/)
  const summary = renderer!.root.findAllByType(Callout)
    .find((node) => renderedText(node).includes('检测无法运行'))
  assert.equal(summary?.props.tone, 'warning')
})

test('a config the scan refuses cannot be probed from the panel', async () => {
  await mountSettings({}, {
    mode: 'subscription', configured: false, capture: true, refused: true,
    invalid: '有 2 个 clash 实例（a、b）但 cyberhub.proxy 未指定：scan 启动会拒绝',
  })
  const probeButton = renderer!.root.findAllByType('button')
    .find((node) => String(node.children.join('')) === '检测')
  assert.equal(probeButton?.props.disabled, true, '检测 would start a scan that exits before dialing')
})

test('the model protocol is a choice, not free text', async () => {
  // A typed protocol let a typo reach the harness; the supported protocols are
  // openai and anthropic, and the record form is a select with an explicit name.
  await mountSettings({ provider: 'anthropic' })
  const inputs = renderer!.root.findAllByType('input')
  assert.equal(inputs.some(node => node.props['aria-label'] === '协议'), false, 'protocol must not be a text input')
  const trigger = renderer!.root.findAllByType('button').find(node => node.props['aria-label'] === '协议')
  assert.ok(trigger, 'protocol select trigger is missing')
})

test('every select label is inside a select group', async () => {
  // Radix throws "`SelectLabel` must be used within `SelectGroup`", and a
  // closed SelectContent still renders its children into a hidden fragment —
  // so an ungrouped label takes the whole settings page down on mount. The
  // node renderer does not mount that fragment, which is why only the browser
  // caught it; this guard covers the rule statically.
  const source = await readFile(fileURLToPath(new URL('../src/views/Settings.tsx', import.meta.url)), 'utf8')
  const routeCard = await readFile(fileURLToPath(new URL('../src/components/RouteChainCard.tsx', import.meta.url)), 'utf8')
  let at = 0
  let labels = 0
  while ((at = source.indexOf('<SelectLabel', at)) >= 0) {
    labels += 1
    const open = source.lastIndexOf('<SelectGroup>', at)
    const close = source.lastIndexOf('</SelectGroup>', at)
    assert.ok(open >= 0 && open > close, 'a SelectLabel sits outside its SelectGroup')
    at += 1
  }
  let cardAt = 0
  while ((cardAt = routeCard.indexOf('<SelectLabel', cardAt)) >= 0) {
    labels += 1
    const open = routeCard.lastIndexOf('<SelectGroup>', cardAt)
    const close = routeCard.lastIndexOf('</SelectGroup>', cardAt)
    assert.ok(open >= 0 && open > close, 'a SelectLabel sits outside its SelectGroup in the route card')
    cardAt += 1
  }
  // SelectLabel currently has no user (the model card moved to the route card);
  // the scan stays so a future label cannot reintroduce the crash.
})

test('the tools tab stacks panels in columns instead of leaving a grid-row gap', async () => {
  // 回归：四个面板曾是四个直接 grid 子项，items-start 让“可选工具”停在行首，
  // 行高却由左侧“扩展工具”撑高，红框里出现大块空白。显式两列把同列面板首尾
  // 相接，短面板不再被兄弟面板的行高拖出空档。
  const source = await readFile(fileURLToPath(new URL('../src/views/Settings.tsx', import.meta.url)), 'utf8')
  const start = source.indexOf('id="settings-panel-tools"')
  const end = source.indexOf('id="settings-panel-recon"')
  assert.ok(start >= 0 && end > start)
  const tools = source.slice(start, end)
  assert.equal((tools.match(/<SettingsColumn>/g) ?? []).length, 2,
    'tools panels must be grouped into two explicit columns')
  const extensions = tools.indexOf('<ExtensionsPanel')
  const gateway = tools.indexOf('<GatewayPanel')
  const optional = tools.indexOf('<OptionalToolsPanel')
  const skills = tools.indexOf('<SkillsPanel')
  const firstColumnEnd = tools.indexOf('</SettingsColumn>', extensions)
  assert.ok(extensions >= 0 && gateway > extensions && gateway < firstColumnEnd,
    'the tall gateway belongs under the extensions panel in one column')
  assert.ok(optional > firstColumnEnd && skills > optional &&
    tools.indexOf('</SettingsColumn>', optional) > skills,
    'optional tools and skills share the other column with no row gap')
})
test('the retention cap row wraps instead of squeezing the number field', async () => {
  // 回归：单位“MiB”和「默认 2 GiB（未显式设置）」曾与输入框同一行，280px 的字段
  // 列里数字框只剩约 109px。状态说明移到 hint 行后，输入框独占整行宽度。
  const source = await readFile(fileURLToPath(new URL('../src/views/Settings.tsx', import.meta.url)), 'utf8')
  const input = source.indexOf('aria-label="捕获保留上限（MiB）"')
  assert.ok(input >= 0)
  const row = source.slice(source.lastIndexOf('<div', input), source.indexOf('</div>', input))
  assert.doesNotMatch(row, /retentionStatusText/, 'the saved/default note must not share the input row')
})
