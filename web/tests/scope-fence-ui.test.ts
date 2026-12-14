// 范围围栏三张界面的行为锁：行增删、保存载荷、服务端逐字段错误落回出错的那
// 一行、未配置的空态。UI kit 被桩成原生元素（照 goal-editor-dialog.test.ts），
// api 被覆写成内存实现，不碰网络。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'
import type { ScopeRulesView, EgressProxyView, FenceConfig } from '../src/lib/types.ts'

const uiStub = {
  name: 'stub-cyber-ui-fence',
  enforce: 'pre' as const,
  resolveId(id: string) { return id === '@cyber/ui' ? '\0stub-cyber-ui-fence' : null },
  load(id: string) {
    if (id !== '\0stub-cyber-ui-fence') return null
    return [
      "import React from 'react'",
      "export const Badge = ({ children }) => React.createElement('span', null, children)",
      "export const Button = ({ children, variant, size, ...props }) => React.createElement('button', props, children)",
      "export const Callout = ({ children }) => React.createElement('div', { role: 'status' }, children)",
      "export const EmptyState = ({ title, description }) => React.createElement('div', null, React.createElement('p', null, title), React.createElement('p', null, description))",
      "export const Input = (props) => React.createElement('input', props)",
      "export const Select = ({ children }) => React.createElement('div', null, children)",
      "export const SelectContent = ({ children }) => React.createElement('div', null, children)",
      "export const SelectItem = ({ children }) => React.createElement('div', null, children)",
      "export const SelectTrigger = ({ children }) => React.createElement('div', null, children)",
      "export const SkeletonCard = () => React.createElement('div', { 'data-skeleton': 'true' })",
      // Radix Switch: a button that flips checked, so onCheckedChange is testable.
      "export const Switch = ({ checked, onCheckedChange, ...props }) => React.createElement('button', { ...props, 'aria-checked': checked, onClick: () => onCheckedChange(!checked) })",
    ].join('\n')
  },
}

// @cyber/theme 的包出口指向从未构建的 dist（UI DESIGN.md §14.10），测试环境
// 只需要它的 cn()，桩成简单拼接。
const themeStub = {
  name: 'stub-cyber-theme',
  enforce: 'pre' as const,
  resolveId(id: string) { return id === '@cyber/theme' ? '\0stub-cyber-theme' : null },
  load(id: string) {
    if (id !== '\0stub-cyber-theme') return null
    return "export const cn = (...args) => args.filter(Boolean).join(' ')"
  },
}

let server: Awaited<ReturnType<typeof createTestServer>>
let mod: Record<string, React.ComponentType<any>>
let api: any
// 组件经 vite 加载，ApiError 必须来自同一模块实例，组件里的 instanceof 才成立。
let ApiError: new (status: number, message: string, code?: string, body?: unknown) => Error
let renderer: ReactTestRenderer | undefined

before(async () => {
  server = await createTestServer({
    configFile: false,
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [react(), uiStub, themeStub],
    esbuild: false,
    resolve: {
      alias: [{ find: '@', replacement: fileURLToPath(new URL('../src', import.meta.url)) }],
      dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
    },
  })
  mod = await server.ssrLoadModule('/src/components/ScopeRulesCard.tsx')
  const redlines = await server.ssrLoadModule('/src/components/RedlinesPanel.tsx')
  mod = { ...mod, RedlinesEditor: redlines.RedlinesEditor, RedlinesPanel: redlines.RedlinesPanel }
  ;({ api, ApiError } = await server.ssrLoadModule('/src/lib/api.ts'))
})

afterEach(async () => { await act(async () => { renderer?.unmount(); renderer = undefined }) })
after(async () => { await server?.close() })

const text = () => JSON.stringify(renderer!.toJSON())
const byLabel = (label: string, kind = 'input') =>
  renderer!.root.findAllByType(kind).find((node) => node.props['aria-label'] === label)!
const button = (label: string) =>
  renderer!.root.findAllByType('button').find((node) =>
    React.Children.toArray(node.props.children).some((k) => typeof k === 'string' && k.trim() === label),
  )!

function sampleSet() {
  return {
    enabled: true, default_action: 'block', shadow: false,
    rules: [{ id: 'in-range', action: 'record', method: '*', host: '10.0.0.0/8', path_prefix: '/' }],
    command: { enabled: false, default_action: 'review', rules: [] },
  }
}

test('the rule editor keeps every row the operator sees and sends the whole table back', async () => {
  const saves: unknown[][] = []
  api.saveScopeRules = async (body: unknown) => { saves.push([body]); return { revision: 2, updated_at: '2026-12-07T00:00:00Z' } }
  const base: ScopeRulesView = { configured: true, revision: 1, set: sampleSet() }
  await act(async () => {
    renderer = create(React.createElement(mod.ScopeRulesEditor, { base, onDone: () => {}, onCancel: () => {} }))
  })
  const host = byLabel('主机')
  assert.equal(host.props.value, '10.0.0.0/8', 'the saved row must come back editable')

  // 加规则行：空行出现在表里，且提交带全两行。
  await act(async () => { button('加规则行').props.onClick() })
  assert.match(text(), /example\.com 或 10\.0\.0\.0\/8/, 'a fresh row shows its placeholder')

  await act(async () => { button('保存').props.onClick() })
  assert.equal(saves.length, 1)
  const sent = saves[0][0] as { revision: number; set: { rules: unknown[] } }
  assert.equal(sent.revision, 1, 'the save carries the revision this editor read')
  assert.equal(sent.set.rules.length, 2)
})

test('a refused save puts each field error on the row the server named', async () => {
  api.saveScopeRules = async () => {
    throw new ApiError(400, '范围规则未保存', undefined, {
      errors: [{ field: 'rules[0].host', message: 'host 只能是 *、域名（含子域树）或 CIDR 网段' }],
    })
  }
  const base: ScopeRulesView = { configured: true, revision: 1, set: sampleSet() }
  await act(async () => {
    renderer = create(React.createElement(mod.ScopeRulesEditor, { base, onDone: () => {}, onCancel: () => {} }))
  })
  await act(async () => { button('保存').props.onClick() })
  // 行内错误（role=alert）与 Callout 摘要都点名出错的行；摘要是
  // saveErrorMessage 的字段形式「field：message」，不再重复整体文案。
  assert.match(text(), /rules\[0\]\.host：/)
  assert.match(text(), /host 只能是/)
})

test('the egress editor sends enabled and url, and shows the masked-field error verbatim', async () => {
  const saves: unknown[][] = []
  api.saveEgressProxy = async (body: unknown) => {
    const { url } = body as { url: string }
    if (url.includes('***')) {
      throw new ApiError(400, '出口代理未保存', undefined, {
        errors: [{ field: 'url', message: '出口地址带着凭据掩码 ***' }],
      })
    }
    saves.push([body]); return { revision: 1, updated_at: '2026-12-07T00:00:00Z' }
  }
  const base: EgressProxyView = { configured: false, revision: 0, enabled: false }
  await act(async () => {
    renderer = create(React.createElement(mod.EgressProxyEditor, { base, onDone: () => {}, onCancel: () => {} }))
  })
  await act(async () => { byLabel('代理地址').props.onChange({ target: { value: 'http://***@open.example.com:3128' } }) })
  await act(async () => { button('保存').props.onClick() })
  assert.match(text(), /凭据掩码/, 'the mask refusal reaches the operator verbatim')
  assert.equal(saves.length, 0)

  await act(async () => { byLabel('代理地址').props.onChange({ target: { value: 'http://127.0.0.1:8080' } }) })
  await act(async () => { button('保存').props.onClick() })
  assert.deepEqual(saves, [[{ revision: 0, enabled: false, url: 'http://127.0.0.1:8080' }]])
})

test('the red-lines editor submits the full config and lands field errors on their rows', async () => {
  const saves: unknown[] = []
  api.saveRedlines = async (fence: unknown) => {
    saves.push(fence)
    throw new ApiError(400, '实例红线未保存', undefined, {
      errors: [{ field: 'commands[0].pattern', message: '正则无法编译：missing closing )' }],
    })
  }
  const fence: FenceConfig = {
    enabled_commands: true,
    commands: [{ id: 'g1', pattern: 'rm -rf (', action: 'deny' }],
    enabled_domains: false, domains: [], enabled_allow_domains: false, allow_domains: [],
  }
  await act(async () => {
    renderer = create(React.createElement(mod.RedlinesEditor, { base: fence, onSaved: () => {} }))
  })
  assert.equal(byLabel('命令正则').props.value, 'rm -rf (')
  await act(async () => { button('保存').props.onClick() })
  assert.equal(saves.length, 1, 'the whole config is what gets submitted')
  assert.match(text(), /commands\[0\]\.pattern/)
  assert.match(text(), /正则无法编译/)
})

test('unconfigured states read as such, not as empty tables', async () => {
  api.scopeRules = async () => ({ configured: false, revision: 0, set: null })
  api.egressProxy = async () => ({ configured: false, revision: 0, enabled: false, url: '' })
  const Card = mod.ScopeRulesCard
  await act(async () => { renderer = create(React.createElement(Card)) })
  await act(async () => { await new Promise((r) => setTimeout(r, 0)) })
  assert.match(text(), /还没配规则表/)
  assert.match(text(), /未配置/)
})

test('未配置的实例红线（fence 为 null）直接渲染空配置的编辑器，不是空壳', async () => {
  // {"configured":false,"fence":null} 是最常见的初始状态：操作员第一眼就要能
  // 加第一条红线，而不是只有标题和空白。
  api.redlines = async () => ({ configured: false, fence: null })
  await act(async () => { renderer = create(React.createElement(mod.RedlinesPanel)) })
  await act(async () => { await new Promise((r) => setTimeout(r, 0)) })
  assert.ok(renderer!.root.findAll((n) => (n.props as any)?.['data-testid'] === 'redlines-editor').length > 0,
    'the editor must render on an unconfigured instance')
  assert.match(text(), /加命令行/)
  assert.match(text(), /加域名/)
  assert.match(text(), /加放行域名/)
  // 空配置没有行可编辑：不出现任何行输入，也不出现读取错误。
  assert.ok(byLabelAll('命令正则').length === 0, 'no rows on an empty config')
  assert.ok(!renderer!.root.findAll((n) => (n.props as any)?.role === 'alert').length, 'no error shown')
})

function byLabelAll(label: string) {
  return renderer!.root.findAllByType('input').filter((node) => node.props['aria-label'] === label)
}
