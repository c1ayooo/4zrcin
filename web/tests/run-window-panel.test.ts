// 运行窗口卡片（components/RunWindowPanel.tsx）：只读态把已存的窗口一行说完，
// 编辑态保存整份配置——服务端拒收时原因留在卡片里、原配置不动。
// 组件包在这里打到原生元素：真实的 Radix Switch 挂载时要读 DOM 的表单类型，
// 测试渲染器没有 DOM。Switch 只留契约（role=switch，点击翻转 onCheckedChange）。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let RunWindowPanel: any, api: any, ApiError: any
const oldWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const oldDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')

type Settings = { run_window: Record<string, unknown> | null }

const uiStub = {
  name: 'stub-cyber-ui-run-window',
  enforce: 'pre' as const,
  resolveId(id: string) { return id === '@cyber/ui' ? '\0stub-cyber-ui-run-window' : null },
  load(id: string) {
    if (id !== '\0stub-cyber-ui-run-window') return null
    return [
      "import React from 'react'",
      "export const buttonVariants = () => ''",
      "export const Badge = ({ children, variant, size, ...props }) => React.createElement('span', props, children)",
      "export const Button = ({ children, variant, size, ...props }) => React.createElement('button', props, children)",
      "export const Callout = ({ children, tone }) => React.createElement('div', { 'data-tone': tone }, children)",
      "export const SkeletonCard = () => React.createElement('div', null, '载入中')",
      // Field 只留契约：label 与控件按 id 关联，hint 作为控件的描述。
      "export const Field = ({ label, hint, error, children }) => { const descId = React.useId(); const first = React.Children.toArray(children).find(React.isValidElement); const controlId = (first && first.props.id) || descId + '-control'; const described = error || hint ? descId : undefined; let injected = false; const control = React.Children.map(children, (child) => { if (injected || !React.isValidElement(child)) return child; injected = true; return React.cloneElement(child, { id: child.props.id || controlId, 'aria-describedby': [child.props['aria-describedby'], described].filter(Boolean).join(' ') || undefined }) }); return React.createElement('div', null, React.createElement('span', null, label), control, error ? React.createElement('span', { id: descId }, error) : hint ? React.createElement('span', { id: descId }, hint) : null) }",
      "export const Input = React.forwardRef((props, ref) => React.createElement('input', { ...props, ref }))",
      "export const Switch = ({ checked, onCheckedChange, ...props }) => React.createElement('button', { ...props, type: 'button', role: 'switch', 'aria-checked': checked, onClick: () => onCheckedChange(!checked) })",
    ].join('\n')
  },
}

const stored = () => ({
  run_window: { version: 1, enabled: true, start_time: '08:00', pause_time: '22:00', time_zone: 'UTC' },
})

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
  RunWindowPanel = (await server.ssrLoadModule('/src/components/RunWindowPanel.tsx')).RunWindowPanel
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

function mount(settings: ReturnType<typeof settingsFor>, onSaved?: () => void, onDirtyChange?: (dirty: boolean) => void) {
  return act(async () => {
    renderer = create(React.createElement(RunWindowPanel, { settings, onSaved, onDirtyChange }))
  })
}

// 相邻的文字是各自的节点（「运行窗口没读到：」和原因），按出现顺序连起来再匹配。
const text = (node: any): string =>
  typeof node === 'string' || typeof node === 'number'
    ? String(node)
    : node.children.map(text).join('')
const pageText = () => text(renderer!.root)
const has = (testId: string) => renderer!.root.findAll((node) => node.props['data-testid'] === testId).length > 0
// 保存是异步的：等它那一串微任务跑完再断言，否则断言可能落在写回之前。
const settle = () => act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)) })

function button(label: string) {
  const node = renderer!.root.findAllByType('button').find((n) => text(n).includes(label))
  assert.ok(node, `the button 「${label}」 must be on the card`)
  return node
}

const click = (label: string) => act(async () => { button(label).props.onClick() })
const input = (label: string) => renderer!.root.findAllByType('input').find((node) => node.props['aria-label'] === label)
const type = (label: string, value: string) =>
  act(async () => { input(label)!.props.onChange({ target: { value } }) })

test('a project without a window says so and offers the editor', async () => {
  await mount(settingsFor({ run_window: null }))
  const page = pageText()
  assert.match(page, /运行窗口/)
  assert.match(page, /未配置：项目不受时段限制。/)
  assert.equal(has('run-window-editor'), false)
  button('编辑')
})

test('a stored window reads as one line: the daily times and the zone', async () => {
  await mount(settingsFor(stored()))
  const page = pageText()
  assert.match(page, /已启用/)
  assert.match(page, /每日 08:00–22:00 · UTC/)
  button('编辑')

  await act(async () => { renderer?.unmount() })
  await mount(settingsFor({ run_window: { version: 1, enabled: false, start_time: '22:00', pause_time: '06:00', time_zone: 'Asia/Shanghai' } }))
  assert.match(pageText(), /已停用/, 'a stored-but-disabled window must not read as restricting anything')
  assert.match(pageText(), /每日 22:00–06:00 · Asia\/Shanghai/)
})

test('a failed read shows the reason instead of an empty card', async () => {
  await mount(settingsFor(undefined, '项目正在删除'))
  assert.match(pageText(), /运行窗口没读到：项目正在删除/)
  assert.equal(renderer!.root.findAllByType('button').some((n) => text(n).includes('编辑')), false,
    'there is nothing to edit until a window has been read')
})

// 保存发整份配置，服务端的响应直接写回卡片，不再读一遍；设置页同时收到通知。
test('saving sends the whole config and writes the response back to the card', async () => {
  const calls: unknown[] = []
  api.saveRunWindow = async (runWindow: unknown) => { calls.push(runWindow); return { run_window: runWindow } }
  const settings = settingsFor(stored())
  let saved = 0
  await mount(settings, () => { saved++ })

  await click('编辑')
  assert.equal(has('run-window-editor'), true)
  assert.equal(button('保存').props.disabled, true, 'an untouched window has nothing to save')
  await type('运行窗口暂停时间', '23:30')
  assert.equal(button('保存').props.disabled, false)
  await click('保存')
  await settle()

  assert.deepEqual(calls, [{ version: 1, enabled: true, start_time: '08:00', pause_time: '23:30', time_zone: 'UTC' }])
  assert.deepEqual(settings.set, [{ run_window: { version: 1, enabled: true, start_time: '08:00', pause_time: '23:30', time_zone: 'UTC' } }])
  assert.equal(saved, 1)
  assert.equal(has('run-window-editor'), false, 'the card returns to its read-only state')
  assert.match(pageText(), /每日 08:00–23:30 · UTC/)
})

// 全空等于没有窗口：保存发送 null。
test('clearing every field saves null', async () => {
  const calls: unknown[] = []
  api.saveRunWindow = async (runWindow: unknown) => { calls.push(runWindow); return { run_window: runWindow } }
  await mount(settingsFor(stored()))
  await click('编辑')
  await type('运行窗口启动时间', '')
  await type('运行窗口暂停时间', '')
  await type('运行窗口时区', '')
  await act(async () => { renderer!.root.find((node) => node.props.role === 'switch').props.onClick() })
  await click('保存')
  await settle()
  assert.deepEqual(calls, [null])
  assert.match(pageText(), /未配置：项目不受时段限制。/)
})

// 服务端拒收（400）：原因留在卡片里，编辑态不关，已存配置不动。
test('a rejected save keeps the editor open with the server reason', async () => {
  api.saveRunWindow = async () => { throw new ApiError(400, 'start_time: 必须为 HH:MM（收到 "9:00"）') }
  const settings = settingsFor({ run_window: null })
  let saved = 0
  await mount(settings, () => { saved++ })
  await click('编辑')
  await type('运行窗口启动时间', '9:00')
  await type('运行窗口暂停时间', '22:00')
  await type('运行窗口时区', 'UTC')
  await click('保存')
  await settle()

  assert.match(pageText(), /start_time: 必须为 HH:MM/)
  assert.equal(has('run-window-editor'), true)
  assert.deepEqual(settings.set, [])
  assert.equal(saved, 0)
})

test('取消 drops the draft without saving', async () => {
  const calls: unknown[] = []
  api.saveRunWindow = async (runWindow: unknown) => { calls.push(runWindow); return { run_window: runWindow } }
  await mount(settingsFor({ run_window: null }))
  await click('编辑')
  await type('运行窗口启动时间', '08:00')
  await click('取消')
  assert.deepEqual(calls, [])
  assert.equal(has('run-window-editor'), false)
  // 重新进入编辑：草稿从已存配置回读，不留上次没保存的输入。
  await click('编辑')
  assert.equal(input('运行窗口启动时间').props.value, '')
})

// 半填的窗口是未保存的草稿：关窗前页面要能给出浏览器的未保存提醒。
test('a half-filled window reports itself as an unsaved draft', async () => {
  const dirty: boolean[] = []
  await mount(settingsFor({ run_window: null }), undefined, (value) => { dirty.push(value) })
  await click('编辑')
  assert.equal(dirty.at(-1), false, 'a fresh editor is not dirty')
  await type('运行窗口启动时间', '08:00')
  assert.equal(dirty.at(-1), true)
  await click('取消')
  assert.equal(dirty.at(-1), false, 'leaving the editor clears the draft')
})
