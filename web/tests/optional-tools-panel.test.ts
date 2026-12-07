// 可选工具组面板（Settings.tsx 的 OptionalToolsPanel）。harness 的
// agent.tools 键不存在时等于全部可选组启用，显式空数组同义；面板的勾选
// 状态与数量徽标要表达这一点，缺省态表单保持干净（不显示未保存）。
// 按 hub-sessions 的方式 stub @cyber/ui，用 react-test-renderer 驱动
// useEffect 后的真实勾选状态。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'

const uiStub = {
  name: 'stub-cyber-ui-optional-tools',
  enforce: 'pre' as const,
  resolveId(id: string) { return id === '@cyber/ui' ? '\0stub-cyber-ui-optional-tools' : null },
  load(id: string) {
    if (id !== '\0stub-cyber-ui-optional-tools') return null
    return [
      "import React from 'react'",
      "export const Badge = ({ children, ...props }) => React.createElement('span', props, children)",
      "export const Button = ({ children, ...props }) => React.createElement('button', props, children)",
      "export const Callout = ({ children, tone }) => React.createElement('div', { 'data-tone': tone }, children)",
      "export const Checkbox = ({ checked, ...props }) => React.createElement('input', { type: 'checkbox', checked: !!checked, ...props })",
      "export const EmptyState = ({ title, description }) => React.createElement('div', null, React.createElement('div', null, title), description ? React.createElement('div', null, description) : null)",
      "export const Input = (props) => React.createElement('input', props)",
      "export const Select = ({ children, ...props }) => React.createElement('div', props, children)",
      "export const SelectContent = ({ children }) => React.createElement('div', null, children)",
      "export const SelectGroup = ({ children }) => React.createElement('div', null, children)",
      "export const SelectItem = ({ children, value }) => React.createElement('div', { 'data-value': value }, children)",
      "export const SelectLabel = ({ children }) => React.createElement('div', null, children)",
      "export const SelectTrigger = ({ children, ...props }) => React.createElement('div', props, children)",
      "export const SelectValue = () => React.createElement('span', null)",
      "export const Skeleton = () => React.createElement('span', null)",
      "export const SkeletonList = ({ count }) => React.createElement('div', null, Array.from({ length: count ?? 3 }, (_, i) => React.createElement('span', { key: i })))",
      "export const Spinner = () => React.createElement('span', null)",
      "export const Textarea = (props) => React.createElement('textarea', props)",
      "export const useConfirm = () => (async () => false)",
    ].join('\n')
  },
}

let server: Awaited<ReturnType<typeof createTestServer>>
let OptionalToolsPanel: React.ComponentType<{ settings: unknown }>
let renderer: ReactTestRenderer | undefined
const saved: Record<string, PropertyDescriptor | undefined> = {}
const globals = globalThis as Record<string, any>
const noop = () => {}

const REGISTRY = [
  { name: 'web_search', label: '网页搜索' },
  { name: 'browser', label: '浏览器' },
]

before(async () => {
  server = await createTestServer({
    configFile: false,
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [react(), uiStub],
    esbuild: false,
    resolve: {
      alias: [
        { find: '@', replacement: fileURLToPath(new URL('../src', import.meta.url)) },
        { find: '@cyber/theme', replacement: fileURLToPath(new URL('../packages/theme/src', import.meta.url)) },
      ],
      dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
    },
  })
  OptionalToolsPanel = (await server.ssrLoadModule('/src/views/Settings.tsx')).OptionalToolsPanel
  for (const key of ['window', 'document']) saved[key] = Object.getOwnPropertyDescriptor(globals, key)
  globals.window = {
    location: { pathname: '/g/', search: '', hash: '', origin: 'http://localhost' },
    sessionStorage: { getItem: () => null, setItem: noop },
    setInterval: noop as unknown as typeof setInterval,
    clearInterval: noop,
    setTimeout, clearTimeout,
    addEventListener: noop, removeEventListener: noop,
    open: () => null,
  }
  globals.document = { visibilityState: 'visible', addEventListener: noop, removeEventListener: noop }
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
})

after(async () => {
  for (const key of ['window', 'document']) {
    if (saved[key]) Object.defineProperty(globals, key, saved[key])
    else Reflect.deleteProperty(globals, key)
  }
  await server.close()
})

// view 的 optional_tools 缺省 / [] / 显式子集三种形态。
function mountPanel(optionalTools: string[] | undefined) {
  const view: Record<string, unknown> = { optional_tools_all: REGISTRY }
  if (optionalTools !== undefined) view.optional_tools = optionalTools
  const settings = { data: view, setData: noop, loading: false, refreshing: false, error: '' }
  return act(async () => {
    renderer = create(React.createElement(OptionalToolsPanel, { settings }))
  })
}

const checkboxes = () =>
  renderer!.root.findAllByType('input').filter((node) => node.props.type === 'checkbox')
const checkedNames = () => checkboxes().filter((node) => node.props.checked).map((node) => node.props['aria-label'])
const saveDisabled = () => {
  const save = renderer!.root.findAllByType('button').find((node) => {
    const text = (Array.isArray(node.props.children) ? node.props.children.join('') : String(node.props.children)) ?? ''
    return text.includes('保存工具组')
  })
  return save ? !!save.props.disabled : null
}

test('缺省（键不存在）= 全部勾选，表单干净', async () => {
  await mountPanel(undefined)
  assert.deepEqual(checkedNames().sort(), ['启用工具组 browser', '启用工具组 web_search'])
  assert.equal(saveDisabled(), true, '缺省态表单必须干净（保存不可点）')
})

test('显式空数组 = 全部勾选，表单干净', async () => {
  await mountPanel([])
  assert.deepEqual(checkedNames().sort(), ['启用工具组 browser', '启用工具组 web_search'])
  assert.equal(saveDisabled(), true)
})

test('显式子集照常：只勾选列出的组', async () => {
  await mountPanel(['web_search'])
  assert.deepEqual(checkedNames(), ['启用工具组 web_search'])
  assert.equal(saveDisabled(), true)
})

// 旧配置里已存的目录外名字（如已移除的 record）不报错也不显示，表单干净，
// 下次保存自然把它去掉。
test('目录外的名字不显示、表单干净', async () => {
  await mountPanel(['web_search', 'browser', 'record'])
  assert.deepEqual(checkedNames().sort(), ['启用工具组 browser', '启用工具组 web_search'])
  assert.equal(saveDisabled(), true)
})
