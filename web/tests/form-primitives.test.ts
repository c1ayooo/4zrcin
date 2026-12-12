// The form primitives that the two dialogs are built from: the step rail, the
// scenario radio cards, the submit control, the Field error slot, and the skill
// tag picker. They are rendered for real here (not through the dialogs' stub) so
// the contracts the dialogs rely on are pinned: back-only steps, roving tabIndex
// with arrow keys, a fixed label stack per submit phase, an error line that
// swaps out the hint, and a searchable multi-select that turns picks into tags.
//
// TagPicker mounts a Radix popover portal; the popover module is stubbed to an
// in-tree context so the list is inspectable in react-test-renderer.
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'

const popoverStub = {
  name: 'stub-popover',
  enforce: 'pre' as const,
  resolveId(id: string) {
    // './popover' is how tag-picker asks for it; the absolute form shows up when
    // the ui barrel is loaded first.
    return id === './popover' || id.endsWith('/packages/ui/src/popover.tsx') ? '\0stub-popover' : null
  },
  load(id: string) {
    if (id !== '\0stub-popover') return null
    return [
      "import React from 'react'",
      "const Open = React.createContext(null)",
      "export const Popover = ({ open, onOpenChange, children }) => React.createElement(Open.Provider, { value: { open: Boolean(open), toggle: () => onOpenChange && onOpenChange(!open) } }, children)",
      "export const PopoverTrigger = ({ children }) => { const state = React.useContext(Open); return React.cloneElement(children, { onClick: (event) => { children.props.onClick && children.props.onClick(event); if (state) state.toggle() } }) }",
      "export const PopoverContent = ({ children }) => { const state = React.useContext(Open); return state && state.open ? React.createElement('div', null, children) : null }",
    ].join('\n')
  },
}

let server: Awaited<ReturnType<typeof createTestServer>>
let Steps: typeof import('../packages/ui/src/steps.tsx').Steps
let ChoiceCards: typeof import('../packages/ui/src/choice-cards.tsx').ChoiceCards
let SubmitButton: typeof import('../packages/ui/src/submit-button.tsx').SubmitButton
let Field: typeof import('../packages/ui/src/field.tsx').Field
let TagPicker: typeof import('../packages/ui/src/tag-picker.tsx').TagPicker
let renderer: ReactTestRenderer | undefined

before(async () => {
  server = await createTestServer({
    configFile: false,
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [react(), popoverStub],
    esbuild: false,
    resolve: {
      alias: [
        { find: '@cyber/theme', replacement: fileURLToPath(new URL('../packages/theme/src/index.ts', import.meta.url)) },
      ],
      dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
    },
  })
  Steps = (await server.ssrLoadModule('/packages/ui/src/steps.tsx')).Steps
  ChoiceCards = (await server.ssrLoadModule('/packages/ui/src/choice-cards.tsx')).ChoiceCards
  SubmitButton = (await server.ssrLoadModule('/packages/ui/src/submit-button.tsx')).SubmitButton
  Field = (await server.ssrLoadModule('/packages/ui/src/field.tsx')).Field
  TagPicker = (await server.ssrLoadModule('/packages/ui/src/tag-picker.tsx')).TagPicker
})

after(async () => {
  await server?.close()
})

async function mount(element: React.ReactElement) {
  await act(async () => { renderer = create(element) })
  return renderer!
}

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
})

const ITEMS = [
  { id: 'basics', label: '项目' },
  { id: 'texts', label: '起点与终点' },
  { id: 'policy', label: '约束与选项' },
]

test('the step rail marks the current step and only lets the operator go back', async () => {
  const picked: number[] = []
  const tree = await mount(React.createElement(Steps, { items: ITEMS, current: 1, onSelect: (index: number) => picked.push(index) }))
  const rail = tree.root.findByProps({ 'aria-label': '步骤' })
  assert.equal(rail.findAllByProps({ 'aria-current': 'step' }).length, 1, 'exactly one step is current')
  // Only the visited step is a button; the step ahead stays inert.
  const buttons = tree.root.findAllByType('button')
  assert.equal(buttons.length, 1, 'a later step is not a target')
  await act(async () => { buttons[0].props.onClick() })
  assert.deepEqual(picked, [0], 'going back reports the earlier step')
})

test('the scenario cards are one radio group with a roving tabIndex', async () => {
  const changes: string[] = []
  const options = [
    { value: '', title: '空白开始' },
    { value: 'red', title: '红队' },
    { value: 'daily', title: '日常渗透' },
  ]
  // Controlled, like the dialog: the group reads the choice from props, so the
  // harness has to write it back for the roving tabIndex to move.
  function Harness() {
    const [value, setValue] = React.useState('red')
    return React.createElement(ChoiceCards, {
      label: '场景',
      value,
      options,
      onChange: (next: string) => { changes.push(next); setValue(next) },
    })
  }
  const tree = await mount(React.createElement(Harness))
  const group = tree.root.findByProps({ role: 'radiogroup' })
  assert.equal(group.props['aria-label'], '场景')
  const cards = tree.root.findAllByProps({ role: 'radio' })
  assert.equal(cards.length, 3)
  assert.deepEqual(cards.map((card) => card.props['aria-checked']), [false, true, false])
  assert.deepEqual(cards.map((card) => card.props.tabIndex), [-1, 0, -1], 'only the checked card is in the tab order')

  await act(async () => { group.props.onKeyDown({ key: 'ArrowRight', preventDefault() {} }) })
  await act(async () => { group.props.onKeyDown({ key: 'ArrowRight', preventDefault() {} }) })
  await act(async () => { group.props.onKeyDown({ key: 'ArrowLeft', preventDefault() {} }) })
  // Right moves red → daily → blank (wrap), left comes back to daily.
  assert.deepEqual(changes, ['daily', '', 'daily'])

  await act(async () => { tree.root.findAllByProps({ role: 'radio' })[2].props.onClick() })
  assert.equal(changes.at(-1), 'daily', 'a click picks its own card')
})

test('the submit control moves idle → loading → success without changing its label slot', async () => {
  const tree = await mount(React.createElement(SubmitButton, { phase: 'idle', idleLabel: '只创建', loadingLabel: '创建中…', successLabel: '已创建' }))
  const button = () => tree.root.findByType('button')
  assert.equal(button().props['aria-label'], '只创建')
  assert.equal(button().props.disabled, false)
  assert.equal(button().props['aria-busy'], undefined)

  await act(async () => { tree.update(React.createElement(SubmitButton, { phase: 'loading', idleLabel: '只创建', loadingLabel: '创建中…', successLabel: '已创建' })) })
  assert.equal(button().props['aria-label'], '创建中…', 'the phase is the accessible name')
  assert.equal(button().props['aria-busy'], true)
  assert.equal(button().props.disabled, true, 'a request in flight cannot be sent twice')

  await act(async () => { tree.update(React.createElement(SubmitButton, { phase: 'success', idleLabel: '只创建', loadingLabel: '创建中…', successLabel: '已创建' })) })
  assert.equal(button().props['aria-label'], '已创建')
  assert.equal(button().props['aria-busy'], undefined)
  // All three labels stay mounted so the footer keeps its width.
  const labels = button().findAll((node) => typeof node.type === 'string' && ['只创建', '创建中…', '已创建'].includes(node.children.join('')))
  assert.equal(labels.length, 3)
})

test('the field error replaces the hint instead of stacking under it', async () => {
  const tree = await mount(
    React.createElement(Field, { label: '起点', hint: '会原样交给commander' }, React.createElement('textarea', { defaultValue: '' })),
  )
  assert.ok(JSON.stringify(tree.toJSON()).includes('会原样交给commander'))
  await act(async () => {
    tree.update(React.createElement(Field, { label: '起点', hint: '会原样交给commander', error: '先写起点' }, React.createElement('textarea', { defaultValue: '' })))
  })
  const text = JSON.stringify(tree.toJSON())
  assert.ok(text.includes('先写起点'), 'the error is rendered')
  assert.ok(!text.includes('会原样交给commander'), 'the hint is gone while the error shows')
})

test('the tag picker searches, takes the first match on Enter, and turns picks into tags', async () => {
  const options = [
    { value: 'recon-helper', label: 'recon-helper', description: '快速侦察套路' },
    { value: 'stale-skill', label: 'stale-skill' },
  ]
  const changes: string[][] = []
  function Harness() {
    const [selected, setSelected] = React.useState<string[]>([])
    return React.createElement(TagPicker, {
      label: '技能',
      placeholder: '搜索技能',
      options,
      selected,
      onChange: (next: string[]) => { changes.push(next); setSelected(next) },
    })
  }
  const tree = await mount(React.createElement(Harness))
  const trigger = () => tree.root.findAllByType('button').find((node) => node.props['aria-label'] === '技能')!
  assert.equal(trigger().props['aria-expanded'], false)
  assert.equal(tree.root.findAllByProps({ role: 'listbox' }).length, 0, 'the list stays closed until asked for')

  await act(async () => { trigger().props.onClick() })
  const search = tree.root.findByProps({ 'aria-label': '技能：搜索' })
  await act(async () => { search.props.onChange({ target: { value: 'recon' } }) })
  const listed = tree.root.findAllByProps({ role: 'option' })
  assert.equal(listed.length, 1, 'search filters by label')
  await act(async () => { tree.root.findByProps({ 'aria-label': '技能：搜索' }).props.onKeyDown({ key: 'Enter', preventDefault() {} }) })
  assert.deepEqual(changes.at(-1), ['recon-helper'], 'Enter takes the first match')

  // The pick lands as a removable tag; the search box is cleared.
  const remove = tree.root.findAllByType('button').find((node) => node.props['aria-label'] === '移除 recon-helper')!
  assert.ok(remove, 'a chosen value is shown as a tag')
  assert.equal(trigger().props['aria-expanded'], true)

  // A second pick, then Backspace on an empty query drops the last tag.
  await act(async () => { tree.root.findByProps({ 'aria-label': '技能：搜索' }).props.onChange({ target: { value: '' } }) })
  await act(async () => { tree.root.findAllByProps({ role: 'option' })[1].findByType('button').props.onClick() })
  assert.deepEqual(changes.at(-1), ['recon-helper', 'stale-skill'])
  await act(async () => { tree.root.findByProps({ 'aria-label': '技能：搜索' }).props.onKeyDown({ key: 'Backspace', preventDefault() {} }) })
  assert.deepEqual(changes.at(-1), ['recon-helper'])

  await act(async () => { tree.root.findAllByType('button').find((node) => node.props['aria-label'] === '移除 recon-helper')!.props.onClick() })
  assert.deepEqual(changes.at(-1), [], 'the tag button removes its own value')
})
