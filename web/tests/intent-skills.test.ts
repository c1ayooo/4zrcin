// 意图对话框的技能多选：选项来自实例技能库，选中后创建请求必须带 skills；
// 列表里已不存在的残留选择在提交时被过滤（派发端对缺名技能会拒绝整轮）。
import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'

// Dialog is a Radix portal and needs a DOM; the surface only uses plain
// primitives, so the stub renders native elements. TagPicker becomes one
// toggle button per option (its Popover list needs a portal), and SubmitButton
// renders its current phase label.
const uiStub = {
  name: 'stub-cyber-ui-intent-skills',
  enforce: 'pre' as const,
  resolveId(id: string) {
    if (id === '@cyber/ui') return '\0stub-cyber-ui-intent-skills'
    if (id === '@cyber/theme') return '\0stub-cyber-theme-intent-skills'
    return null
  },
  load(id: string) {
    if (id === '\0stub-cyber-theme-intent-skills') {
      return "export const cn = (...args) => args.flat().filter(Boolean).join(' ')"
    }
    if (id !== '\0stub-cyber-ui-intent-skills') return null
    return [
      "import React from 'react'",
      "export const Badge = ({ children }) => React.createElement('span', null, children)",
      "export const Button = ({ children, ...props }) => React.createElement('button', props, children)",
      "export const Callout = ({ children }) => React.createElement('div', null, children)",
      "export const Dialog = ({ open, children }) => open ? React.createElement('div', { role: 'dialog' }, children) : null",
      "export const DialogContent = ({ children, ...props }) => React.createElement('div', props, children)",
      "export const DialogHeader = ({ children }) => React.createElement('div', null, children)",
      "export const DialogTitle = ({ children }) => React.createElement('h2', null, children)",
      "export const DialogDescription = ({ children }) => React.createElement('p', null, children)",
      "export const DialogFooter = ({ children }) => React.createElement('div', null, children)",
      "export const Field = ({ label, children }) => React.createElement('div', null, React.createElement('span', null, label), children)",
      "export const Input = (props) => React.createElement('input', props)",
      "export const Select = ({ children }) => React.createElement('div', null, children)",
      "export const SelectContent = ({ children }) => React.createElement('div', null, children)",
      "export const SelectItem = ({ children }) => React.createElement('div', null, children)",
      "export const SelectTrigger = ({ children }) => React.createElement('div', null, children)",
      "export const SelectValue = () => null",
      "export const TagPicker = ({ options, selected, onChange, label, disabled }) => React.createElement('div', { role: 'group', 'aria-label': label }, options.map((option) => { const active = selected.includes(option.value); return React.createElement('button', { key: option.value, type: 'button', disabled, 'aria-pressed': active, 'aria-label': '选择技能 ' + option.value, onClick: () => onChange(active ? selected.filter((item) => item !== option.value) : [...selected, option.value]) }, option.label) }))",
      "export const SubmitButton = ({ phase = 'idle', idleLabel, loadingLabel, successLabel, disabled, onClick }) => React.createElement('button', { type: 'button', 'aria-busy': phase !== 'idle', disabled: disabled || phase !== 'idle', onClick }, phase === 'loading' ? loadingLabel : phase === 'success' ? successLabel : idleLabel)",
      "export const Textarea = (props) => React.createElement('textarea', props)",
    ].join('\n')
  },
}

let server: Awaited<ReturnType<typeof createTestServer>>
let CreateIntentDialog: React.ComponentType<any>

before(async () => {
  server = await createTestServer({
    configFile: false,
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [react(), uiStub],
    esbuild: false,
    resolve: {
      alias: [{ find: '@', replacement: fileURLToPath(new URL('../src', import.meta.url)) }],
      dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
    },
  })
  const mod = await server.ssrLoadModule('/src/components/CreateIntentDialog.tsx')
  CreateIntentDialog = mod.CreateIntentDialog
  ;(globalThis as Record<string, unknown>).window = { location: { pathname: '/p/proj1/' } }
})

after(async () => {
  await server?.close()
  delete (globalThis as Record<string, unknown>).window
})

const SKILLS = [
  { name: 'recon-helper', description: '快速侦察套路' },
  { name: 'stale-skill' },
]

async function flush() { await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)) }) }

test('选中的技能进入创建请求；库里已消失的残留选择被过滤', async () => {
  const originalFetch = globalThis.fetch
  const bodies: unknown[] = []
  globalThis.fetch = (async (url: string | URL, init?: RequestInit) => {
    const target = String(url)
    if (target.endsWith('/api/nodes')) {
      return new Response(JSON.stringify({ nodes: [{ id: 'local', bound: true, online: true }] }), { status: 200 })
    }
    if (target.endsWith('/api/skills')) {
      return new Response(JSON.stringify({ skills: SKILLS }), { status: 200 })
    }
    if (target.endsWith('/api/intents')) {
      bodies.push(JSON.parse(String(init?.body ?? '{}')))
      return new Response(JSON.stringify({ id: 'i-new' }), { status: 200 })
    }
    return new Response('[]', { status: 404 })
  }) as typeof fetch
  try {
    let renderer!: ReactTestRenderer
    await act(async () => {
      renderer = create(React.createElement(CreateIntentDialog, { open: true, onOpenChange: () => {}, onCreated: () => {} }))
    })
    await flush()

    const setValue = (testID: string, value: string) => {
      const node = renderer.root.findAll((n) => typeof n.type === 'string' && (n.props as any)?.placeholder === testID)[0]
      act(() => { node.props.onChange({ target: { value } }) })
    }
    setValue('例如：验证 /admin 越权读取订单', '验证越权')
    setValue('普通用户能否直接读取他人订单？', '普通用户能否读他人订单')

    const recon = renderer.root.findAll((n) => (n.props as any)?.['aria-label'] === '选择技能 recon-helper')[0]
    assert.ok(recon, 'the skill library is offered as pickable options')
    await act(async () => { recon.props.onClick() })
    await flush()
    const picked = renderer.root.findAll((n) => (n.props as any)?.['aria-label'] === '选择技能 recon-helper')[0]
    assert.equal(picked.props['aria-pressed'], true, 'the pick is shown as a selected tag')

    const submit = renderer.root.findAll((n) => n.type === 'button' && (n.props as any)?.children === '创建')[0]
    await act(async () => { await submit.props.onClick() })
    await flush()

    assert.equal(bodies.length, 1)
    assert.equal(bodies[0].skills?.[0], 'recon-helper')
    assert.ok(!bodies[0].skills?.includes('stale-skill'))
    assert.equal(bodies[0].title, '验证越权')
  } finally {
    globalThis.fetch = originalFetch
  }
})

test('不带技能时请求里没有 skills 字段', async () => {
  const originalFetch = globalThis.fetch
  const bodies: unknown[] = []
  globalThis.fetch = (async (url: string | URL, init?: RequestInit) => {
    const target = String(url)
    if (target.endsWith('/api/nodes')) {
      return new Response(JSON.stringify({ nodes: [{ id: 'local', bound: true, online: true }] }), { status: 200 })
    }
    if (target.endsWith('/api/skills')) {
      return new Response(JSON.stringify({ skills: [] }), { status: 200 })
    }
    if (target.endsWith('/api/intents')) {
      bodies.push(JSON.parse(String(init?.body ?? '{}')))
      return new Response(JSON.stringify({ id: 'i-new' }), { status: 200 })
    }
    return new Response('[]', { status: 404 })
  }) as typeof fetch
  try {
    let renderer!: ReactTestRenderer
    await act(async () => {
      renderer = create(React.createElement(CreateIntentDialog, { open: true, onOpenChange: () => {}, onCreated: () => {} }))
    })
    await flush()
    const title = renderer.root.findAll((n) => typeof n.type === 'string' && (n.props as any)?.placeholder === '例如：验证 /admin 越权读取订单')[0]
    act(() => { title.props.onChange({ target: { value: '只验证一件事' } }) })
    const description = renderer.root.findAll((n) => typeof n.type === 'string' && (n.props as any)?.placeholder === '普通用户能否直接读取他人订单？')[0]
    act(() => { description.props.onChange({ target: { value: '能不能' } }) })
    const submit = renderer.root.findAll((n) => n.type === 'button' && (n.props as any)?.children === '创建')[0]
    await act(async () => { await submit.props.onClick() })
    await flush()

    assert.equal(bodies.length, 1)
    assert.ok(!('skills' in bodies[0]))
  } finally {
    globalThis.fetch = originalFetch
  }
})
