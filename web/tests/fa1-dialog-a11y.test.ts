// Dialog form behaviour that must not depend on Radix being mounted: required
// semantics, aria-invalid + error description, submit-attempt validation, and
// the focus policy for a costly confirmation. The kit is stubbed down to native
// elements (the real Dialog needs a DOM portal).
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'

const uiStub = {
  name: 'stub-cyber-ui-dialogs',
  enforce: 'pre' as const,
  resolveId(id: string) { return id === '@cyber/ui' ? '\0stub-cyber-ui-dialogs' : null },
  load(id: string) {
    if (id !== '\0stub-cyber-ui-dialogs') return null
    return [
      "import React from 'react'",
      "const without = (props, keys) => { const out = { ...props }; for (const k of keys) delete out[k]; return out }",
      "export const Button = ({ children, variant, size, active, ...props }) => React.createElement('button', props, children)",
      "const DIALOG_ONLY = ['onCloseAutoFocus', 'onEscapeKeyDown', 'onPointerDownOutside', 'onInteractOutside', 'asChild', 'forceMount']",
      "export const Dialog = ({ open, children }) => open ? React.createElement('div', { role: 'dialog' }, children) : null",
      "export const DialogContent = ({ children, ...props }) => React.createElement('div', without(props, DIALOG_ONLY), children)",
      "export const DialogHeader = ({ children }) => React.createElement('div', null, children)",
      "export const DialogTitle = ({ children }) => React.createElement('h2', null, children)",
      "export const DialogDescription = ({ children }) => React.createElement('p', null, children)",
      "export const DialogFooter = ({ children }) => React.createElement('div', null, children)",
      // Field is a labelled row that injects the control id and description, so
      // the tests see the same association the real component builds.
      "export const Field = ({ label, hint, error, children }) => { const descId = React.useId(); const first = React.Children.toArray(children).find(React.isValidElement); const controlId = (first && first.props.id) || descId + '-control'; const described = error || hint ? descId : undefined; let injected = false; const control = React.Children.map(children, (child) => { if (injected || !React.isValidElement(child)) return child; injected = true; return React.cloneElement(child, { id: child.props.id || controlId, 'aria-describedby': [child.props['aria-describedby'], described].filter(Boolean).join(' ') || undefined }) }); return React.createElement('div', null, React.createElement('span', null, label), control, error ? React.createElement('span', { id: descId }, error) : hint ? React.createElement('span', { id: descId }, hint) : null) }",
      "export const Input = React.forwardRef((props, ref) => React.createElement('input', { ...props, ref }))",
      "export const Textarea = React.forwardRef((props, ref) => React.createElement('textarea', { ...props, ref }))",
      "export const Callout = ({ children }) => React.createElement('div', null, children)",
      "export const Spinner = () => React.createElement('span', null, '…')",
      "export const DisclosureCard = ({ header, expanded, onToggle, children, ...props }) => React.createElement('div', props, React.createElement('button', { type: 'button', 'aria-expanded': expanded, onClick: () => onToggle && onToggle(!expanded) }, header), expanded ? React.createElement('div', null, children) : null)",
      "export const Switch = (props) => React.createElement('button', { ...props, role: 'switch' })",
      // Steps/ChoiceCards/SubmitButton are stubbed to their contract: the step
      // labels, one radio group with arrow keys, and a button whose label is the
      // current phase.
      "export const Steps = ({ items, current, onSelect, label }) => React.createElement('div', { 'aria-label': label || '步骤' }, items.map((item, index) => React.createElement('button', { key: item.id, type: 'button', 'aria-current': index === current ? 'step' : undefined, onClick: () => onSelect && onSelect(index) }, item.label)))",
      "export const ChoiceCards = ({ options, value, onChange, label }) => React.createElement('div', { role: 'radiogroup', 'aria-label': label, onKeyDown: (event) => { const delta = event.key === 'ArrowRight' || event.key === 'ArrowDown' ? 1 : event.key === 'ArrowLeft' || event.key === 'ArrowUp' ? -1 : 0; if (!delta) return; event.preventDefault(); const at = options.findIndex((option) => option.value === value); const next = options[(at + delta + options.length) % options.length]; if (next) onChange(next.value) } }, options.map((option) => React.createElement('div', { key: option.value, role: 'radio', 'aria-checked': option.value === value, tabIndex: option.value === value ? 0 : -1, ...(option.attributes || {}), onClick: () => onChange(option.value) }, option.title, option.description || null)))",
      "export const SubmitButton = ({ phase = 'idle', idleLabel, loadingLabel, successLabel, disabled, onClick }) => React.createElement('button', { type: 'button', 'aria-busy': phase !== 'idle', disabled: disabled || phase !== 'idle', onClick }, phase === 'loading' ? loadingLabel : phase === 'success' ? successLabel : idleLabel)",
    ].join('\n')
  },
}

let server: Awaited<ReturnType<typeof createTestServer>>
let NewProjectDialog: any, CreateGoalDialog: any, SealGoalDialog: any, AppendGoalDialog: any, api: any
let renderer: ReactTestRenderer | undefined
const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const originalDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')
let assigned: string[] = []
let focused: string[] = []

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
  NewProjectDialog = (await server.ssrLoadModule('/src/components/NewProjectDialog.tsx')).NewProjectDialog
  CreateGoalDialog = (await server.ssrLoadModule('/src/components/CreateGoalDialog.tsx')).CreateGoalDialog
  SealGoalDialog = (await server.ssrLoadModule('/src/components/SealGoalDialog.tsx')).SealGoalDialog
  AppendGoalDialog = (await server.ssrLoadModule('/src/components/AppendGoalDialog.tsx')).AppendGoalDialog
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  const storage = new Map<string, string>()
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      location: { pathname: '/p/p1/', search: '', hash: '', assign: (url: string) => { assigned.push(url) } },
      sessionStorage: { getItem: (key: string) => storage.get(key) ?? null, setItem: (key: string, value: string) => storage.set(key, value) },
      addEventListener() {},
      removeEventListener() {},
      setInterval,
      clearInterval,
    },
  })
  Object.defineProperty(globalThis, 'document', {
    configurable: true,
    value: {
      getElementById: (id: string) => id === 'seal-goal-close' ? { focus: () => focused.push(id) } : null,
      addEventListener() {},
      removeEventListener() {},
    },
  })
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
  assigned = []
  focused = []
})

after(async () => {
  if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  if (originalDocument) Object.defineProperty(globalThis, 'document', originalDocument)
  else Reflect.deleteProperty(globalThis, 'document')
  await server?.close()
})

function text(): string {
  return JSON.stringify(renderer!.toJSON())
}
function button(label: string) {
  return renderer!.root.findAllByType('button').find((node) =>
    node.props['aria-label'] === label ||
    node.children.filter((child) => typeof child === 'string').join('').trim() === label,
  )!
}
async function click(label: string) {
  await act(async () => { button(label).props.onClick() })
}
/** The success tick holds the dialog ~320ms before it closes and navigates. */
async function settle() {
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 400)) })
}

test('the new-project form validates when leaving a step and clears the fixed field', async () => {
  const changes: boolean[] = []
  api.createProject = async () => ({ id: 'p_new' })
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { open: true, onOpenChange: (open: boolean) => changes.push(open) }))
  })
  const name = renderer!.root.findByProps({ 'aria-label': '项目名称' })
  assert.equal(name.props.required, true)
  await click('下一步')
  assert.ok(text().includes('项目名称不能为空'), 'leaving step 1 flags the empty name')
  assert.equal(renderer!.root.findByProps({ 'aria-label': '项目名称' }).props['aria-invalid'], true)
  assert.ok(renderer!.root.findByProps({ 'aria-label': '项目名称' }).props['aria-describedby'], 'the error is the description of the field')

  await act(async () => { renderer!.root.findByProps({ 'aria-label': '项目名称' }).props.onChange({ target: { value: ' NX 门户 ' } }) })
  assert.ok(!text().includes('项目名称不能为空'), 'the error clears as the value is filled')
  await click('下一步')
  assert.equal(renderer!.root.findAllByType('textarea').length, 2, 'step 2 carries the two required texts')
  await click('下一步')
  assert.equal(renderer!.root.findAllByType('textarea')[0].props['aria-invalid'], true, 'the start field is the next required field')
  assert.ok(!text().includes('项目名称不能为空'), 'the fixed field stops showing its error')
})

test('a complete new-project form submits trimmed values and closes on success', async () => {
  const changes: boolean[] = []
  const created: unknown[][] = []
  api.createProject = async (...args: unknown[]) => { created.push(args); return { id: 'p_new' } }
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { open: true, onOpenChange: (open: boolean) => changes.push(open) }))
  })
  await act(async () => { renderer!.root.findByProps({ 'aria-label': '项目名称' }).props.onChange({ target: { value: ' NX 门户 ' } }) })
  await click('下一步')
  const textareas = renderer!.root.findAllByType('textarea')
  await act(async () => { textareas[0].props.onChange({ target: { value: ' 门户登录口 ' } }) })
  await act(async () => { textareas[1].props.onChange({ target: { value: ' 拿到越权证据 ' } }) })
  await click('下一步')
  await click('创建并开始')
  await settle()
  assert.equal(created.length, 1)
  assert.deepEqual(created[0].slice(0, 3), ['NX 门户', '门户登录口', '拿到越权证据'])
  assert.deepEqual(created[0][4], { start: true }, '创建并开始 asks the server for the first round')
  assert.deepEqual(changes, [false])
  assert.ok(assigned[0].startsWith('/p/p_new/'))
  assert.ok(!assigned[0].includes('autorun'), 'the round is the server create action, not a page flag')
})

test('a project scenario fills 起点 and 终点 and leaves the constraint document to the operator', async () => {
  const presets = (await server.ssrLoadModule('/src/lib/goal-presets.ts')).GOAL_PRESETS as Array<{
    id: string; start: string; statement: string
  }>
  const foothold = presets.find((preset) => preset.id === 'foothold')!
  const defaults = (await server.ssrLoadModule('/src/lib/project-defaults.ts')).DEFAULT_PROJECT_CONSTRAINTS as string
  const changes: boolean[] = []
  const created: unknown[][] = []
  api.createProject = async (...args: unknown[]) => { created.push(args); return { id: 'p_new' } }
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { open: true, onOpenChange: (open: boolean) => changes.push(open) }))
  })

  // 红队 fills from the foothold shape and leaves the default constraint text.
  await act(async () => { renderer!.root.findByProps({ 'data-project-scenario': 'red-team' }).props.onClick() })
  await act(async () => { renderer!.root.findByProps({ 'aria-label': '项目名称' }).props.onChange({ target: { value: ' 测评示例 ' } }) })
  await click('下一步')
  const afterRed = renderer!.root.findAllByType('textarea').map((area) => area.props.value)
  assert.equal(afterRed[0], foothold.start)
  assert.equal(afterRed[1], foothold.statement)
  assert.equal(afterRed.length, 2, 'the constraint document lives on step 3')
  assert.equal(created.length, 0, 'a scenario only fills the form')

  await click('下一步')
  const areas = renderer!.root.findAllByType('textarea')
  assert.equal(areas.length, 1, 'step 3 carries the constraint document')
  assert.ok(String(areas[0].props.value).includes('不要删除或修改真实数据'), '内置约束 defaults to on')
  await click('只创建')
  await settle()
  assert.equal(created.length, 1)
  assert.deepEqual(created[0], ['测评示例', foothold.start, foothold.statement, defaults, { start: false }])
  assert.deepEqual(changes, [false])
})

// Opening the form must not pick a scenario for the operator: the blank card is
// the resting state, both texts are empty, and the built-in constraint document
// is not part of the first step.
test('the new-project form opens with no scenario chosen and empty fields', async () => {
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { open: true, onOpenChange() {} }))
  })
  const cards = renderer!.root.findAll((node) => typeof node.type === 'string' && node.props['data-project-scenario'] !== undefined)
  assert.equal(cards.length, 2, 'both built-in scenarios are offered')
  assert.deepEqual(cards.map((card) => card.props['aria-checked']), [false, false], 'none is applied by default')
  const blank = renderer!.root.findAll((node) => typeof node.type === 'string' && node.props.role === 'radio')[0]
  assert.equal(blank.props['aria-checked'], true, 'the blank card is the default choice')
  assert.equal(renderer!.root.findAllByType('textarea').length, 0, 'step 1 carries no long text')
  assert.equal(renderer!.root.findByProps({ 'aria-label': '项目名称' }).props.value, '', 'the name starts empty')
})

test('the scenario cards are one radio group with a name', async () => {
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { open: true, onOpenChange() {} }))
  })
  const group = renderer!.root.findByProps({ role: 'radiogroup' })
  assert.equal(group.props['aria-label'], '场景', 'the group has an accessible name')
  assert.equal(group.findAllByProps({ role: 'radio' }).length, 3, 'blank + two scenarios')
  // Arrow keys move the choice, as in a native radio group.
  await act(async () => { group.props.onKeyDown({ key: 'ArrowRight', preventDefault() {} }) })
  assert.equal(renderer!.root.findByProps({ 'data-project-scenario': 'red-team' }).props['aria-checked'], true)
})

test('reopening the project form clears validation from the previous visit', async () => {
  const props = { onOpenChange() {} }
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { ...props, open: true }))
  })
  // Leaving step 1 is the way to see the error on a required field the operator
  // has not filled yet.
  await click('下一步')
  assert.ok(text().includes('项目名称不能为空'))
  await act(async () => renderer!.update(React.createElement(NewProjectDialog, { ...props, open: false })))
  await act(async () => renderer!.update(React.createElement(NewProjectDialog, { ...props, open: true })))
  assert.ok(!text().includes('项目名称不能为空'), 'the alert belongs to the previous submit attempt')
})

// The card is a toggle: a second press clears what the first one filled, and the
// group goes back to the blank card.
test('pressing the active scenario card again clears both fields', async () => {
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { open: true, onOpenChange() {} }))
  })
  const redTeam = () => renderer!.root.findByProps({ 'data-project-scenario': 'red-team' })
  await act(async () => { redTeam().props.onClick() })
  assert.equal(redTeam().props['aria-checked'], true)
  await act(async () => { renderer!.root.findByProps({ 'aria-label': '项目名称' }).props.onChange({ target: { value: '清空示例' } }) })

  await click('下一步')
  const filled = renderer!.root.findAllByType('textarea').map((area) => area.props.value)
  assert.equal(filled.length, 2, 'the scenario only fills the two step-2 texts')
  assert.ok(filled[0] && filled[1], 'the first press fills 起点 and 终点')

  await click('上一步')
  await act(async () => { redTeam().props.onClick() })
  assert.equal(redTeam().props['aria-checked'], false, 'the card is unselected')
  // Both texts are empty again: entering step 2 and trying to leave it flags
  // 起点 instead of moving on.
  await click('下一步')
  await click('下一步')
  assert.ok(text().includes('先写起点'), '起点 is empty again')

  // A scenario toggle never touches the constraint document: filling the two
  // texts by hand still lands on the built-in default.
  const areas = renderer!.root.findAllByType('textarea')
  await act(async () => { areas[0].props.onChange({ target: { value: '手写起点' } }) })
  await act(async () => { areas[1].props.onChange({ target: { value: '手写终点' } }) })
  await click('下一步')
  const third = renderer!.root.findAllByType('textarea')
  assert.equal(third.length, 1, 'step 3 carries the constraint document')
  assert.ok(String(third[0].props.value).includes('不要删除或修改真实数据'), '内置约束 is untouched by a scenario toggle')
})

test('a goal dialog refuses an empty end state and marks the textarea', async () => {  let calls = 0
  api.createGoal = async () => { calls++; return {} }
  await act(async () => {
    renderer = create(React.createElement(CreateGoalDialog, { open: true, onOpenChange() {}, onCreated() {} }))
  })
  await click('创建')
  assert.equal(calls, 0)
  const statement = renderer!.root.findAllByType('textarea')[1]
  assert.equal(statement.props.required, true)
  assert.equal(statement.props['aria-invalid'], true)
  assert.ok(String(statement.props['aria-describedby']).includes('create-goal-statement-error'), 'the error id is part of the description')
  assert.ok(text().includes('终点不能为空'))
})

test('a goal preset fills the two drafts and never submits', async () => {
  const presets = (await server.ssrLoadModule('/src/lib/goal-presets.ts')).GOAL_PRESETS as Array<{
    id: string; start: string; statement: string
  }>
  const foothold = presets.find((preset) => preset.id === 'foothold')
  assert.ok(foothold, 'the foothold shape is built in')
  let calls = 0
  api.createGoal = async () => { calls++; return {} }
  const closed: boolean[] = []
  await act(async () => {
    renderer = create(React.createElement(CreateGoalDialog, {
      open: true, onOpenChange: (v: boolean) => closed.push(v), onCreated() {},
    }))
  })
  const toggle = renderer!.root.findAll((node) => node.type === 'button' && node.props?.['aria-expanded'] !== undefined)[0]
  await act(async () => { toggle.props.onClick() })
  const item = renderer!.root.findByProps({ 'data-goal-preset': 'foothold' })
  await act(async () => { item.props.onClick() })
  // The pick writes 起点/终点 and stops: the dialog stays open for editing, and
  // no goal is created until the operator presses 创建.
  const [start, statement] = renderer!.root.findAllByType('textarea').map((area) => area.props.value)
  assert.equal(start, foothold.start)
  assert.equal(statement, foothold.statement)
  assert.equal(calls, 0, 'picking a preset never creates a goal')
  assert.deepEqual(closed, [], 'the dialog stays open so the text can be edited')
})

test('a costly closeout starts the focus on the safe action, not on the model call', async () => {
  await act(async () => {
    renderer = create(React.createElement(SealGoalDialog, {
      goal: { id: 'g1', statement: '拿到域管' }, open: true, onOpenChange() {},
    }))
  })
  const content = renderer!.root.findAll((node) => typeof node.type === 'string' && Boolean(node.props?.onOpenAutoFocus))
    .find((node) => node.props.onOpenAutoFocus)!
  let prevented = false
  await act(async () => { content.props.onOpenAutoFocus({ preventDefault: () => { prevented = true } }) })
  assert.equal(prevented, true)
  assert.deepEqual(focused, ['seal-goal-close'])
})

test('an append-goal submit without an end state points the textarea at its error', async () => {
  await act(async () => {
    renderer = create(React.createElement(AppendGoalDialog, {
      open: true, onOpenChange() {}, paused: true, projectID: 'p1', onCompleted() {},
    }))
  })
  await click('追加目标并继续')
  const statement = renderer!.root.findAllByType('textarea')[1]
  assert.equal(statement.props['aria-invalid'], true)
  assert.ok(String(statement.props['aria-describedby']).includes('append-goal-error'), 'the error id is part of the description')
  assert.ok(text().includes('终点不能为空'))
})

// Options must ride along with creation: the point of the section is that the
// first dispatched round already uses them, instead of create → pause → edit
// settings → resume, where the first round already ran under the old defaults.
test('project options are sent with creation, before the first round', async () => {
  const created: unknown[][] = []
  api.createProject = async (...args: unknown[]) => { created.push(args); return { id: 'p_new' } }
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { open: true, onOpenChange() {} }))
  })
  await act(async () => { renderer!.root.findByProps({ 'aria-label': '项目名称' }).props.onChange({ target: { value: '选项示例' } }) })
  await click('下一步')
  const textareas = renderer!.root.findAllByType('textarea')
  await act(async () => { textareas[0].props.onChange({ target: { value: '起点文本' } }) })
  await act(async () => { textareas[1].props.onChange({ target: { value: '终点文本' } }) })
  await click('下一步')
  // Own concurrency, own round clock.
  await act(async () => { renderer!.root.findByProps({ 'aria-label': '新项目的executor并发' }).props.onChange({ target: { value: '8' } }) })
  await act(async () => { renderer!.root.findByProps({ 'aria-label': '新项目的commander单轮时限' }).props.onChange({ target: { value: ' 15m ' } }) })
  await click('只创建')
  assert.equal(created.length, 1)
  assert.deepEqual(created[0][4], { start: false, max_runs: 8, round_timeout: '15m' })
})

test('an empty option field inherits the instance instead of sending a value', async () => {
  const created: unknown[][] = []
  api.createProject = async (...args: unknown[]) => { created.push(args); return { id: 'p_new' } }
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { open: true, onOpenChange() {} }))
  })
  await act(async () => { renderer!.root.findByProps({ 'aria-label': '项目名称' }).props.onChange({ target: { value: '默认示例' } }) })
  await click('下一步')
  const textareas = renderer!.root.findAllByType('textarea')
  await act(async () => { textareas[0].props.onChange({ target: { value: '起点' } }) })
  await act(async () => { textareas[1].props.onChange({ target: { value: '终点' } }) })
  await click('下一步')
  await click('只创建')
  // The default is 跟随实例 for all three, so none is sent. An absent key is
  // exactly "inherit" on the server, and reviews keep following later changes.
  // `start` is not an option: it is the create/start choice, always explicit.
  assert.deepEqual(created[0][4], { start: false })
})

test('an invalid concurrency blocks creation and marks the field', async () => {
  let calls = 0
  api.createProject = async () => { calls++; return { id: 'p_new' } }
  await act(async () => {
    renderer = create(React.createElement(NewProjectDialog, { open: true, onOpenChange() {} }))
  })
  await act(async () => { renderer!.root.findByProps({ 'aria-label': '项目名称' }).props.onChange({ target: { value: '非法并发' } }) })
  await click('下一步')
  const textareas = renderer!.root.findAllByType('textarea')
  await act(async () => { textareas[0].props.onChange({ target: { value: '起点' } }) })
  await act(async () => { textareas[1].props.onChange({ target: { value: '终点' } }) })
  await click('下一步')
  await act(async () => { renderer!.root.findByProps({ 'aria-label': '新项目的executor并发' }).props.onChange({ target: { value: '8.5' } }) })
  await click('创建并开始')
  assert.equal(calls, 0, 'an invalid concurrency never reaches the server')
  assert.equal(renderer!.root.findByProps({ 'aria-label': '新项目的executor并发' }).props['aria-invalid'], true)
  assert.ok(text().includes('executor并发必须是非负整数'))
})
