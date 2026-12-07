// 过程视图组件：一步一行，点开看全过程。
//
// 测试缝（已确认）：组件的公共接口——传入 buildProcess 的输出与事件流，
// 断言渲染出的文本与 aria-* 属性（react-test-renderer，无 DOM，不断言类名，
// 真实布局在浏览器里核对）。夹具用主例子的输入跑
// buildProcess 得到，不手写模型输出。例外：行内布局的回归组件测试抓不到
// （无 DOM、不量像素），照窄容器测试的先例用源码锁补（见文末那条）。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import { readFile } from 'node:fs/promises'
import React from 'react'
import { act, create, type ReactTestInstance, type ReactTestRenderer } from 'react-test-renderer'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'

const uiStub = {
  name: 'stub-cyber-ui-process-view',
  enforce: 'pre' as const,
  resolveId(id: string) { return id === '@cyber/ui' ? '\0stub-cyber-ui-process-view' : null },
  load(id: string) {
    if (id !== '\0stub-cyber-ui-process-view') return null
    return [
      "import React from 'react'",
      "export const Button = ({ children, ...props }) => React.createElement('button', props, children)",
      "export const Badge = ({ children }) => React.createElement('span', null, children)",
    ].join('\n')
  },
}

const themeStub = {
  name: 'stub-cyber-theme-process-view',
  enforce: 'pre' as const,
  resolveId(id: string) { return id === '@cyber/theme' ? '\0stub-cyber-theme-process-view' : null },
  load(id: string) {
    if (id !== '\0stub-cyber-theme-process-view') return null
    return "export const cn = (...args) => args.filter(Boolean).join(' ')"
  },
}

// lucide-react 是普通依赖：SSR 默认把它 externalize（node 原生导入，绕过插件
// 容器），桩拦不到。ssr.noExternal 让它回到容器里，插件桩才生效——桩给每个
// 图标带 data-icon 名字，测试才能断言「叉/勾」用的是哪个图标。
const LUCIDE_ICONS = ['Check', 'ChevronDown', 'ChevronRight', 'Terminal', 'TriangleAlert', 'Wrench', 'X']
const lucideStub = {
  name: 'stub-lucide-process-view',
  enforce: 'pre' as const,
  resolveId(id: string) { return id === 'lucide-react' ? '\0stub-lucide-process-view' : null },
  load(id: string) {
    if (id !== '\0stub-lucide-process-view') return null
    return [
      "import React from 'react'",
      ...LUCIDE_ICONS.map((n) => `export const ${n} = (props) => React.createElement('svg', { 'data-icon': '${n}', ...props })`),
    ].join('\n')
  },
}

let server: Awaited<ReturnType<typeof createTestServer>>
let ProcessView: React.ComponentType<any>
let buildProcess: (events: any[], rows: any[]) => any
let renderer: ReactTestRenderer | undefined

before(async () => {
  server = await createTestServer({
    configFile: false,
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [react(), uiStub, themeStub, lucideStub],
    esbuild: false,
    ssr: { noExternal: ['lucide-react'] },
    resolve: {
      alias: [{ find: '@', replacement: fileURLToPath(new URL('../src', import.meta.url)) }],
      dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
    },
  })
  buildProcess = (await server.ssrLoadModule('/src/console/process.ts')).buildProcess
  ProcessView = (await server.ssrLoadModule('/src/console/ProcessView.tsx')).ProcessView
})

afterEach(async () => { await act(async () => { renderer?.unmount(); renderer = undefined }) })
after(async () => { await server?.close() })

// ---- 夹具：主例子的 28 行事件（逐行照抄），跑 buildProcess ----

const t = (clock: string): string => `2026-12-01T${clock}`

const event = (kind: string, over: Record<string, unknown> = {}): any =>
  ({ kind, at: t('01:00:00.000Z'), ...over })

/** 模型消息：text 是可见文本（工具轮为空串），思考在 raw.message.content。 */
const modelMessage = (clock: string, content: unknown[], text = ''): any =>
  event('message', { at: t(clock), role: 'assistant', text, raw: { message: { role: 'assistant', content } } })

const fact = (id: string, over: Record<string, unknown> = {}): any =>
  ({
    id,
    kind: 'host',
    title: `事实 ${id}`,
    withdrawn: false,
    version: 1,
    evidence: 0,
    role: 'declared',
    createdAt: t('01:00:00.000Z'),
    ...over,
  })

const mainEvents = (): any[] => [
  event('run_started', { at: t('01:00:00.000Z') }),
  event('injected', { at: t('01:00:00.000Z'), prompt_section: 'brief', bytes: 999 }),
  event('message', { at: t('01:00:01.000Z'), role: 'user', text: '任务简报：核查 in_1 的未授权访问链。' }),
  event('turn_started', { at: t('01:00:01.000Z'), turn_id: 't1' }),
  event('status', { at: t('01:00:02.000Z'), state: 'llm_request', text: 'llm_request' }),
  modelMessage('01:00:12.000Z', [
    { reasoning: { text: 'No raw dir yet. I need to create it before saving evidence.' } },
    { tool_call: { id: 'c1', name: 'bash', kind: 'function' } },
  ]),
  event('tool_call', {
    at: t('01:00:12.000Z'), tool: 'bash', call_id: 'c1', text: 'bash function',
    raw: { tool_call: { id: 'c1', name: 'bash', kind: 'function', arguments: JSON.stringify({ command: 'cd /work/cases/in_1 && mkdir -p raw && ls -la' }) } },
  }),
  event('tool_result', {
    at: t('01:00:12.000Z'), tool: 'bash', call_id: 'c1', ok: true, duration_ms: 8,
    text: 'total 0\ndrwxr-xr-x 2 u u 4096 Jan 1 01:00 raw',
  }),
  event('usage', { at: t('01:00:12.000Z') }),
  event('status', { at: t('01:00:13.000Z'), state: 'llm_request' }),
  modelMessage('01:00:53.000Z', [
    { reasoning: { text: 'Fetch the profile endpoint and save the body.\nIt needs the static token.' } },
    { tool_call: { id: 'c2', name: 'bash', kind: 'function' } },
  ]),
  event('tool_call', {
    at: t('01:00:53.000Z'), tool: 'bash', call_id: 'c2', text: 'bash function',
    raw: { tool_call: { id: 'c2', name: 'bash', kind: 'function', arguments: JSON.stringify({ command: "cd /work/cases/in_1/raw && python3 - <<'PY'\nimport requests\nr = requests.get('http://192.0.2.10:8080/api/me')\nprint(r.status_code)\nPY" }) } },
  }),
  event('http', { at: t('01:00:54.000Z'), text: 'GET http://192.0.2.10:8080/api/me' }),
  event('artifact', { at: t('01:00:54.000Z'), tool: 'spray', text: 'web', artifact_ref: 'in_1/aaa' }),
  event('tool_result', { at: t('01:00:54.000Z'), tool: 'bash', call_id: 'c2', ok: true, duration_ms: 1200, text: '200\n' }),
  event('usage', { at: t('01:00:54.000Z') }),
  event('message', {
    at: t('01:00:54.500Z'), role: 'user',
    text: '<message origin="peer" time="2026-12-01T09:00:54+08:00" sender="abc" message_id="m1">\n[IOA source_session_id= target_session_id=xyz]\n共享发现变化：事实 f_1 的记录版本 v1（create）。\n</message>',
  }),
  event('status', { at: t('01:00:55.000Z'), state: 'llm_request' }),
  modelMessage('01:01:00.000Z', [
    { reasoning: { text: 'Token expired. Retry with the fresh one.' } },
    { tool_call: { id: 'c3', name: 'bash', kind: 'function' } },
    { tool_call: { id: 'c4', name: 'read', kind: 'function' } },
  ]),
  event('tool_call', {
    at: t('01:01:00.000Z'), tool: 'bash', call_id: 'c3', text: 'bash function',
    raw: { tool_call: { id: 'c3', name: 'bash', kind: 'function', arguments: JSON.stringify({ command: 'cd /work/cases/in_1; cd raw; curl -s -o /dev/null -w "%{http_code}" http://192.0.2.10:8080/api/me' }) } },
  }),
  event('tool_call', {
    at: t('01:01:00.000Z'), tool: 'read', call_id: 'c4', text: 'read function',
    raw: { tool_call: { id: 'c4', name: 'read', kind: 'function', arguments: JSON.stringify({ path: '/work/cases/in_1/raw/token.txt' }) } },
  }),
  event('tool_result', { at: t('01:01:01.000Z'), tool: 'read', call_id: 'c4', ok: true, duration_ms: 3, text: 'eyJfake.token.value' }),
  event('tool_result', { at: t('01:01:02.000Z'), tool: 'bash', call_id: 'c3', ok: false, duration_ms: 1000, text: 'curl: (22) The requested URL returned error: 401' }),
  event('error', { at: t('01:01:02.000Z'), text: '请求被拒：401' }),
  event('usage', { at: t('01:01:02.000Z') }),
  event('status', { at: t('01:01:03.000Z'), state: 'llm_request' }),
  modelMessage('01:01:13.000Z', [
    { reasoning: { text: 'Wrap up.' } },
    { text: { text: '## 结论\n未授权链成立。' } },
  ], '## 结论\n未授权链成立。'),
  event('turn_ended', { at: t('01:01:13.000Z'), stop_reason: 'completed' }),
]

const mainRows = (): any[] => [
  fact('f_new', { evidence: 3, createdAt: '2026-12-01T01:00:54.000Z', title: '8080 的 /api/me 未授权可读' }),
  fact('f_pre', { evidence: 1, role: 'premise', createdAt: '2026-11-30T08:00:00.000Z', title: '前提：授权范围' }),
  fact('f_late', { createdAt: '2026-12-01T01:01:10.000Z', title: '晚到的记录' }),
]

const doneRun = (): any => ({
  id: 'r1', intent_id: 'i1', node: 'n1', status: 'done',
  started_at: t('01:00:00.000Z'), events: 28, declared_facts: 1,
})

/** facts prop 的形状（intent-detail.ts 的汇总），期望值由夹具行算出。 */
const factsSummary = (rows: any[] = []): any => ({
  rows,
  total: rows.length,
  listed: rows.length,
  withdrawn: rows.filter((r) => r.withdrawn).length,
  active: rows.filter((r) => !r.withdrawn).length,
  evidence: rows.reduce((n, r) => n + (r.evidence ?? 0), 0),
  premises: rows.filter((r) => r.role === 'premise').length,
  missingPremises: 0,
  truncated: false,
})

// ---- 渲染与取值的小工具 ----

/** 深度优先拼接一棵渲染树的全部文本。 */
const textOf = (node: unknown): string => {
  if (node == null || typeof node === 'boolean') return ''
  if (typeof node === 'string' || typeof node === 'number') return String(node)
  if (Array.isArray(node)) return node.map(textOf).join('')
  if (typeof node === 'object' && 'children' in (node as Record<string, unknown>)) {
    return textOf((node as ReactTestInstance).children)
  }
  return ''
}

const viewText = (): string => textOf(renderer!.root.children)

/** 步骤行：带 aria-expanded 的按钮就是步骤行（事件流头部按钮没有它）。 */
/** 步骤行：aria-controls 指向 process-step- 前缀展开区的按钮就是步骤行
 *  （事件流的折叠按钮也有 aria-expanded，靠前缀区分）。 */
const stepRows = (): ReactTestInstance[] =>
  renderer!.root.findAll(
    (n) =>
      n.type === 'button' &&
      typeof n.props['aria-controls'] === 'string' &&
      n.props['aria-controls'].startsWith('process-step-'),
  )

const rowText = (row: ReactTestInstance): string => textOf(row)

// ---- 步骤行的组件测试 ----

test('三个步骤渲染三行；每行能找到时间、想法首句、任务摘要、结果摘要', async () => {
  const process = buildProcess(mainEvents(), mainRows())
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events: mainEvents(), run: doneRun(), facts: null, running: false }))
  })

  const rows = stepRows()
  assert.equal(rows.length, 3, '每个步骤一行')
  const [r1, r2, r3] = rows.map(rowText)
  for (const [i, row] of [r1, r2, r3].entries()) {
    assert.match(row, /\d{2}:\d{2}/, `第 ${i + 1} 行有时间（本地时钟 HH:MM）`)
  }
  assert.ok(r1.includes('No raw dir yet. I need to create it before saving evidence.'), '第 1 行有想法首句')
  assert.ok(r1.includes('mkdir -p raw && ls -la'), '第 1 行有任务摘要')
  assert.ok(r1.includes('total 0'), '第 1 行有结果摘要')
  assert.ok(r2.includes('Fetch the profile endpoint and save the body.'), '第 2 行有想法首句')
  assert.ok(r3.includes('Token expired. Retry with the fresh one.'), '第 3 行有想法首句')
})

// 模型没留下想法时这一格留空：不生成占位内容，页面上的
// 每个字都来自日志。期望值取自字面量，不与实现重算。
test('想法为空的步骤：行里没有占位文字', async () => {
  const process = buildProcess([
    event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
    modelMessage('01:00:02.000Z', [{ tool_call: { id: 'c1', name: 'bash' } }]),
    event('tool_call', { at: t('01:00:03.000Z'), tool: 'bash', call_id: 'c1' }),
    event('tool_result', { at: t('01:00:04.000Z'), call_id: 'c1', ok: true, text: 'total 0' }),
  ], [])
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events: [], facts: null, running: false }))
  })

  const rows = stepRows()
  assert.equal(rows.length, 1)
  const row = rowText(rows[0])
  assert.ok(!row.includes('无') && !row.includes('暂无'), '行里没有占位文字')
  assert.ok(row.includes('total 0'), '结果摘要仍在，行不是空的')
})

test('一步多个任务：行里显示第一个并加「+1」', async () => {
  const process = buildProcess(mainEvents(), mainRows())
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events: mainEvents(), run: doneRun(), facts: null, running: false }))
  })

  const rows = stepRows()
  assert.equal(rows.length, 3)
  assert.ok(!/\+\d/.test(rowText(rows[0])), '单任务行没有 +N')
  assert.ok(/\+1/.test(rowText(rows[2])), '第 3 步有两个任务，行里出现 +1')
})

// 行内任务摘要的其余标记（有 lines 时带「N 行」；有 dir 时带目录标签）。
// 期望值取主例子：第 2 步 lines 5、dir raw。
test('收起行的任务摘要带「N 行」与目录标签', async () => {
  const process = buildProcess(mainEvents(), mainRows())
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events: [], facts: null, running: false }))
  })

  const rows = stepRows()
  const r2 = rowText(rows[1])
  assert.ok(r2.includes('5 行'), '多行脚本在行里显示行数')
  assert.ok(r2.includes('raw'), 'cd 进的目录在行里显示目录标签')
})

// 行摘要的文字规则（不出现 python3 python3 这种相邻重复）。
test('行内任务摘要：label 已带程序名就不重复；脚本 target 上行；read 显示成「read 路径」', async () => {
  const process = buildProcess(mainEvents(), mainRows())
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events: [], facts: null, running: false }))
  })
  const rows = stepRows()
  const r2 = rowText(rows[1])
  assert.ok(r2.includes('python3 脚本'), '脚本任务显示 label 本身')
  assert.ok(!r2.includes('python3 python3'), '没有相邻重复的程序名')
  assert.ok(r2.includes('GET /api/me'), '脚本任务的 target（方法 + 路径）出现在行里')

  // read 类任务：另建一次渲染（主例子里 read 是第 3 步的第二个任务，行里
  // 只显示第一个；单独给一步以 read 开头的任务验证行内文字）。
  const readProcess = buildProcess([
    event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
    modelMessage('01:00:02.000Z', [{ reasoning: { text: '看目录。' } }, { tool_call: { id: 'c1', name: 'bash' } }]),
    event('tool_call', {
      at: t('01:00:03.000Z'), tool: 'bash', call_id: 'c1', text: 'bash function',
      raw: { tool_call: { arguments: JSON.stringify({ command: 'cd /work/cases/in_1 && ls -la' }) } },
    }),
    event('tool_result', { at: t('01:00:04.000Z'), call_id: 'c1', ok: true, text: 'total 0' }),
    event('status', { at: t('01:00:05.000Z'), state: 'llm_request' }),
    modelMessage('01:00:06.000Z', [{ reasoning: { text: '读 token。' } }, { tool_call: { id: 'c2', name: 'read' } }]),
    event('tool_call', {
      at: t('01:00:07.000Z'), tool: 'read', call_id: 'c2', text: 'read function',
      raw: { tool_call: { arguments: JSON.stringify({ path: '/work/cases/in_1/raw/token.txt' }) } },
    }),
    event('tool_result', { at: t('01:00:08.000Z'), call_id: 'c2', ok: true, text: 'token' }),
  ], [])
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process: readProcess, events: [], facts: null, running: false }))
  })
  assert.ok(rowText(stepRows()[1]).includes('read raw/token.txt'), 'read 任务显示成「read 路径」')
})

// 成败不只靠颜色：失败行有「失败」文字与叉图标。
test('失败任务的行显示「失败」并配叉图标；成功行配勾图标', async () => {
  const process = buildProcess(mainEvents(), mainRows())
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events: [], facts: null, running: false }))
  })

  const rows = stepRows()
  const r3 = rowText(rows[2])
  assert.ok(r3.includes('失败'), '失败任务的行显示「失败」')
  // 桩给每个图标带 data-icon 名字；行首还有展开箭头（Chevron 开头），按名字
  // 找成败图标。
  const mark = (row: ReactTestInstance): ReactTestInstance | undefined =>
    row.findAll((n) => n.type === 'svg' && ['Check', 'X'].includes(String(n.props['data-icon'])))[0]
  assert.equal(mark(rows[2])?.props['data-icon'], 'X', '失败行配叉图标')
  assert.equal(mark(rows[2])?.props['aria-hidden'], 'true', '成败图标是装饰性的')
  assert.equal(mark(rows[0])?.props['data-icon'], 'Check', '成功行配勾图标')
})

// 展开是行按钮的披露行为：aria-expanded 翻转、aria-controls 指向的元素显隐，
// 内容按顺序出现（想法全文、任务、交接、产出、问题、状态变化、登记的事实），
// 没有内容的小节不出现、没有占位文本。
test('点击行展开看到全过程，再点一次收起', async () => {
  const process = buildProcess(mainEvents(), mainRows())
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events: mainEvents(), run: doneRun(), facts: null, running: false }))
  })

  const row2 = () => stepRows()[1]
  assert.equal(row2().props['aria-expanded'], false, '默认收起')
  const detailId = row2().props['aria-controls']
  assert.ok(detailId, '行按钮带指向展开区的 aria-controls')
  const region = () => renderer!.root.findAll((n) => (n.props as any).id === detailId)[0]
  assert.ok(region(), '展开区元素存在')
  assert.equal(region().props.hidden, true, '收起时展开区隐藏')
  assert.ok(!viewText().includes('It needs the static token.'), '收起时没有想法全文')

  await act(async () => { row2().props.onClick() })
  assert.equal(row2().props['aria-expanded'], true, '点击后展开')
  assert.equal(region().props.hidden, false, '展开区不再隐藏')
  const open = viewText()
  assert.ok(open.includes('想法（模型思考原文）'), '来自模型思考的想法节名')
  assert.ok(open.includes('It needs the static token.'), '想法全文（第二行也在）')
  assert.ok(open.includes('import requests'), '完整命令是脚本原文')
  assert.ok(!open.includes('bash function'), '不出现占位文本')
  assert.ok(open.includes('GET http://192.0.2.10:8080/api/me'), '请求行：方法与地址')
  assert.ok(open.includes('200'), '完整输出')
  assert.ok(open.includes('任务'), '任务小节')
  assert.ok(open.includes('交接'), '交接小节')
  assert.ok(open.includes('共享发现变化：事实 f_1 的记录版本 v1（create）。'), '交接正文（信封内的正文）')
  assert.ok(open.includes('产出'), '产出小节')
  assert.ok(open.includes('登记的事实'), '事实小节')
  assert.ok(open.includes('8080 的 /api/me 未授权可读'), '登记在这一步的事实标题')
  assert.ok(open.includes('3 条证据'), '事实的证据数')
  assert.ok(!open.includes('状态变化'), '没有内容的小节不出现（这一步没有状态变化）')

  await act(async () => { row2().props.onClick() })
  assert.equal(row2().props['aria-expanded'], false, '再点一次收起')
  assert.ok(!viewText().includes('It needs the static token.'), '收起后全文消失')
})

test('事件流折叠块在最底部，默认收起，点击后出现全量事件行', async () => {
  const events = mainEvents()
  const process = buildProcess(events, mainRows())
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events, run: doneRun(), facts: null, running: false }))
  })

  const stream = () => renderer!.root.findAll((n) => n.type === 'button' && textOf(n).includes('事件流'))[0]
  assert.ok(stream(), '事件流折叠块存在')
  // 折叠按钮是披露控件：aria-expanded 翻转，aria-controls 指向在 DOM 里的
  // 事件列表（UI DESIGN.md：新组件不复制已登记的 disclosure 缺口）。
  assert.equal(stream().props['aria-expanded'], false, '默认收起')
  const streamId = stream().props['aria-controls']
  assert.ok(streamId, '按钮带 aria-controls')
  const streamRegion = () => renderer!.root.findAll((n) => (n.props as any).id === streamId)[0]
  assert.ok(streamRegion(), 'aria-controls 指向的列表元素存在')
  assert.equal(streamRegion().props.hidden, true, '收起时列表隐藏')
  assert.ok(viewText().indexOf('run_started') < 0, '默认收起：没有事件行')
  assert.ok(viewText().includes(`${events.length} 条事件`), '头部有事件计数')

  await act(async () => { stream().props.onClick() })
  assert.equal(stream().props['aria-expanded'], true, '点击后展开')
  assert.equal(streamRegion().props.hidden, false, '展开后列表显示')
  const open = viewText()
  assert.ok(open.includes('run_started'), '展开后出现事件行（kind 列）')
  assert.ok(open.includes('llm_request'), '状态事件也在列表里')
})

test('steps 为空且没有 prelude 时显示空态文案', async () => {
  const process = buildProcess([], [])
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events: [], facts: null, running: false }))
  })

  assert.ok(viewText().includes('该会话还没有执行记录'), '空态文案')
  assert.equal(stepRows().length, 0, '没有步骤行')
})

// 行内可选标记（第一个任务时长不少于 1 秒显示耗时；waitMs 不少于 30000
// 显示「等 Ns」）。期望值取主例子的字面量：c2 1200ms → 1.2s、
// c3 1000ms → 1.0s、第 2 步 waitMs 40000 → 等 40s、第 1 步 10000 → 不显示。
test('行内可选标记：任务耗时与等待时长按阈值出现', async () => {
  const process = buildProcess(mainEvents(), mainRows())
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events: [], facts: null, running: false }))
  })

  const [r1, r2, r3] = stepRows().map(rowText)
  assert.ok(r2.includes('1.2s'), '第二个任务 1200ms 显示耗时')
  assert.ok(r2.includes('等 40s'), '等待 40000ms 显示「等 40s」')
  assert.ok(r3.includes('1.0s'), '整秒耗时显示一位小数')
  assert.ok(!/等 \d+s/.test(r1), '等待 10000ms 不到阈值，不显示')
  assert.ok(!/\d\.\ds/.test(r1), '8ms 的任务不显示耗时')
})

test('登记的事实行带证据数；撤回的事实标注「已撤回」', async () => {
  const process = buildProcess(
    [
      event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
      modelMessage('01:00:02.000Z', [{ reasoning: { text: '开工。' } }, { tool_call: { id: 'c1', name: 'bash' } }]),
      event('tool_call', { at: t('01:00:03.000Z'), tool: 'bash', call_id: 'c1' }),
      event('tool_result', { at: t('01:00:04.000Z'), call_id: 'c1', ok: true, text: 'total 0' }),
    ],
    [
      fact('f_ok', { evidence: 2, createdAt: t('01:00:05.000Z'), title: '8080 开着' }),
      fact('f_gone', { evidence: 1, withdrawn: true, createdAt: t('01:00:06.000Z'), title: '过期的假设' }),
    ],
  )
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events: [], facts: null, running: false }))
  })

  await act(async () => { stepRows()[0].props.onClick() })
  const open = viewText()
  assert.ok(open.includes('8080 开着'), '正常事实行的标题')
  assert.ok(open.includes('2 条证据'), '事实行的证据数')
  assert.ok(open.includes('过期的假设'), '撤回事实的标题仍在（审计材料）')
  assert.ok(open.includes('已撤回'), '撤回事实标注「已撤回」')
  assert.ok(open.includes('登记的事实'), '事实小节标题')
})

// 可点开的示意：行首箭头收起向右、展开向下；真实布局（三档行形态、缩进、
// 截断优先级）在浏览器里核对。
test('行首有展开示意箭头：收起向右、展开向下', async () => {
  const process = buildProcess(mainEvents(), mainRows())
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events: [], facts: null, running: false }))
  })

  const chevronOf = (row: ReactTestInstance): ReactTestInstance | undefined =>
    row.findAll((n) => n.type === 'svg' && String(n.props['data-icon'] ?? '').startsWith('Chevron'))[0]
  const rows = stepRows()
  assert.equal(chevronOf(rows[0])?.props['data-icon'], 'ChevronRight', '收起时行首箭头向右')
  assert.equal(chevronOf(rows[0])?.props['aria-hidden'], 'true', '箭头是装饰性的')

  await act(async () => { rows[0].props.onClick() })
  assert.equal(chevronOf(stepRows()[0])?.props['data-icon'], 'ChevronDown', '展开后箭头向下')
})

// ---- 结论区与事实列表的组件测试 ----

// 结论区在最顶部：状态词、数字行、结论全文；带收尾思考时
// 有「收尾想法」开关，点开是思考原文，再点收起。
test('结论区：已完成、数字行与结论全文出现，收尾想法开关可开合', async () => {
  const events = [
    event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
    modelMessage('01:00:05.000Z', [
      { reasoning: { text: 'Nothing to fetch; wrap up directly.' } },
      { text: { text: '## 结论\n未授权链成立。' } },
    ], '## 结论\n未授权链成立。'),
  ]
  const process = buildProcess(events, [])
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events, run: doneRun(), facts: factsSummary([]), running: false }))
  })

  const text = viewText()
  assert.ok(text.includes('已完成'), 'done 运行的状态词')
  assert.ok(text.includes('0 步 · 任务 0'), '数字行：步数与任务数')
  assert.ok(text.includes('事实 0/0 · 证据 0 条'), '数字行：事实与证据')
  assert.ok(text.includes('等模型 0s / 执行 0s'), '数字行：时间分配')
  assert.ok(text.includes('未授权链成立。'), '结论全文')
  assert.ok(!text.includes('Nothing to fetch'), '收尾思考默认不展开')

  const toggle = renderer!.root.findAll((n) => n.type === 'button' && textOf(n).includes('收尾想法'))[0]
  assert.ok(toggle, '带收尾思考时有「收尾想法」开关')
  await act(async () => { toggle.props.onClick() })
  assert.ok(viewText().includes('Nothing to fetch'), '点开后是思考原文')
  await act(async () => { toggle.props.onClick() })
  assert.ok(!viewText().includes('Nothing to fetch'), '再点收起')
})

// 没有结论文本时：失败运行有问题 → 状态词「失败」和最后
// 一条问题（带图标），不是空白。
test('结论区：失败运行没有结论文本时显示状态与最后一条问题', async () => {
  const events = [
    event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
    modelMessage('01:00:02.000Z', [{ tool_call: { id: 'c1', name: 'bash' } }]),
    event('tool_call', { at: t('01:00:03.000Z'), tool: 'bash', call_id: 'c1' }),
    event('tool_result', { at: t('01:00:04.000Z'), call_id: 'c1', ok: false, text: 'curl: (22) 401' }),
    event('error', { at: t('01:00:05.000Z'), text: '请求被拒：401' }),
    event('warning', { at: t('01:00:06.000Z'), text: '证据缺失' }),
  ]
  const process = buildProcess(events, [])
  const failedRun = (): any => ({ id: 'r2', intent_id: 'i1', node: 'n1', status: 'failed' })
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events, run: failedRun(), facts: null, running: false }))
  })

  const text = viewText()
  assert.ok(text.includes('失败'), 'failed 运行的状态词')
  assert.ok(text.includes('证据缺失'), '最后一条问题（warning 晚于 error）')
  assert.ok(!text.includes('没有结论文本'), '有问题时不写「没有结论文本」')
  const alert = renderer!.root.findAll((n) => n.type === 'svg' && n.props['data-icon'] === 'TriangleAlert')
  assert.ok(alert.length > 0, '问题带图标')
})

// 没有结论文本也没有问题：写明「没有结论文本」，不留空白。
test('结论区：没有结论文本也没有问题时显示「没有结论文本」', async () => {
  const events = [
    event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
    modelMessage('01:00:02.000Z', [{ tool_call: { id: 'c1', name: 'bash' } }]),
    event('tool_call', { at: t('01:00:03.000Z'), tool: 'bash', call_id: 'c1' }),
    event('tool_result', { at: t('01:00:04.000Z'), call_id: 'c1', ok: true, text: 'total 0' }),
  ]
  const process = buildProcess(events, [])
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events, run: doneRun(), facts: null, running: false }))
  })

  assert.ok(viewText().includes('没有结论文本'), '写明没有结论文本')
})

// 「只看失败」是切换开关：打开后步骤列表只剩有失败任务或
// 问题的步骤；结论区与事实列表不受影响。
test('只看失败：打开后只剩带失败或问题的步骤，结论与事实不受影响', async () => {
  const events = mainEvents()
  const process = buildProcess(events, mainRows())
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events, run: doneRun(), facts: factsSummary(mainRows()), running: false }))
  })

  const toggle = () => renderer!.root.findAll((n) => n.type === 'button' && textOf(n) === '只看失败')[0]
  assert.ok(toggle(), '开关存在')
  assert.equal(toggle().props['aria-pressed'], false, '默认关闭')
  assert.equal(stepRows().length, 3, '默认显示全部步骤')

  await act(async () => { toggle().props.onClick() })
  assert.equal(toggle().props['aria-pressed'], true, '打开后 aria-pressed 为 true')
  assert.equal(stepRows().length, 1, '只剩第 3 步（失败任务 + 问题）')
  assert.ok(rowText(stepRows()[0]).includes('失败'), '留下的步骤带失败任务')
  assert.ok(viewText().includes('未授权链成立。'), '结论区不受影响')

  await act(async () => { toggle().props.onClick() })
  assert.equal(toggle().props['aria-pressed'], false, '再点关闭')
  assert.equal(stepRows().length, 3, '恢复全部步骤')
})

// 事实列表：全部事实行一条一行（标题、证据数、撤回与前提
// 标注）；能归属到某一步的行是按钮（可读 aria-label），点击后那一步展开；
// 前提与已撤回这类无法归属的行不可点。
test('事实列表：可归属的行是按钮，点击展开那一步；前提行不可点', async () => {
  const rows = [...mainRows(), fact('f_gone', { evidence: 1, withdrawn: true, createdAt: '2026-11-30T08:00:00.000Z', title: '过期的假设' })]
  const events = mainEvents()
  const process = buildProcess(events, rows)
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events, run: doneRun(), facts: factsSummary(rows), running: false }))
  })

  const text = viewText()
  assert.ok(text.includes('8080 的 /api/me 未授权可读') && text.includes('3 条证据'), '能归属的行带标题与证据数')
  assert.ok(text.includes('前提：授权范围') && text.includes('前提'), '前提行带前提标注')
  assert.ok(text.includes('已撤回') && text.includes('过期的假设'), '撤回行带标注')

  const anchored = (title: string): ReactTestInstance | undefined =>
    renderer!.root.findAll(
      (n) => n.type === 'button' && typeof n.props['aria-label'] === 'string' && n.props['aria-label'].includes(title),
    )[0]
  const jump = anchored('8080 的 /api/me 未授权可读')
  assert.ok(jump, '能归属的行是按钮且有可读 aria-label')
  assert.equal(stepRows()[1].props['aria-expanded'], false, '目标步骤默认收起')
  await act(async () => { jump!.props.onClick() })
  assert.equal(stepRows()[1].props['aria-expanded'], true, '点击后登记它的那一步展开')
  assert.ok(!anchored('前提：授权范围'), '前提行（进前提块）不是按钮')
  assert.ok(!anchored('过期的假设'), '已撤回且无法归属的行不是按钮')
})

// 步骤行计数标记：失败任务数、事实数、交接数、产出数，
// 为 0 不显示。主例子里：第 1 步全 0 无标记；第 2 步事实/交接/产出各 1；
// 第 3 步失败 1、事实 1。没有想法但有计数的步骤保留第一行（时间 + 计数）。
test('步骤行计数标记：非零计数出现，全零无标记，无想法步骤也能看到计数', async () => {
  const process = buildProcess(mainEvents(), mainRows())
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events: [], facts: null, running: false }))
  })

  const rows = stepRows().map(rowText)
  assert.ok(!/(失败|事实|交接|产出) \d/.test(rows[0]), '全零的第 1 步没有计数标记')
  for (const mark of ['事实 1', '交接 1', '产出 1']) {
    assert.ok(rows[1].includes(mark), `第 2 步有「${mark}」`)
  }
  assert.ok(!rows[1].includes('失败 1'), '第 2 步没有失败任务，无失败计数')
  for (const mark of ['失败 1', '事实 1']) {
    assert.ok(rows[2].includes(mark), `第 3 步有「${mark}」`)
  }

  // 没有想法的步骤：无模型消息，任务失败 + 有产出 → 行里保留第一行并出现计数。
  const countsProcess = buildProcess(
    [
      event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
      event('tool_call', { at: t('01:00:02.000Z'), tool: 'bash', call_id: 'c1' }),
      event('tool_result', { at: t('01:00:03.000Z'), call_id: 'c1', ok: false, text: 'boom' }),
      event('artifact', { at: t('01:00:04.000Z'), tool: 'spray', text: 'web' }),
    ],
    [],
  )
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process: countsProcess, events: [], facts: null, running: false }))
  })
  const row = rowText(stepRows()[0])
  assert.ok(row.includes('失败 1') && row.includes('产出 1'), '没有想法但有计数的步骤，行里能找到计数')
})

// ---- 事实列表的标注与折叠 ----

// 「只看失败」只在至少有一步带失败任务或问题时出现：没有可筛的步骤时不
// 渲染开关（没有失败的会话里点它只会让列表整个消失）。
test('没有失败任务与问题的会话不出现「只看失败」开关，步骤全部显示', async () => {
  const events = [
    event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
    modelMessage('01:00:02.000Z', [{ reasoning: { text: '看看目录。' } }, { tool_call: { id: 'c1', name: 'bash' } }]),
    event('tool_call', {
      at: t('01:00:03.000Z'), tool: 'bash', call_id: 'c1', text: 'bash function',
      raw: { tool_call: { arguments: JSON.stringify({ command: 'cd /work/cases/in_1 && ls -la' }) } },
    }),
    event('tool_result', { at: t('01:00:04.000Z'), call_id: 'c1', ok: true, text: 'total 0' }),
    event('status', { at: t('01:00:05.000Z'), state: 'llm_request' }),
    modelMessage('01:00:06.000Z', [{ reasoning: { text: '读一下。' } }, { tool_call: { id: 'c2', name: 'bash' } }]),
    event('tool_call', {
      at: t('01:00:07.000Z'), tool: 'bash', call_id: 'c2', text: 'bash function',
      raw: { tool_call: { arguments: JSON.stringify({ command: 'cd /work/cases/in_1 && cat raw/token.txt' }) } },
    }),
    event('tool_result', { at: t('01:00:08.000Z'), call_id: 'c2', ok: true, text: 'token' }),
  ]
  const process = buildProcess(events, [])
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events, run: doneRun(), facts: null, running: false }))
  })

  assert.equal(stepRows().length, 2, '两个成功的步骤全部显示')
  assert.equal(
    renderer!.root.findAll((n) => n.type === 'button' && n.props['aria-pressed'] !== undefined).length,
    0,
    '没有可筛的步骤时不渲染开关',
  )
})

// 状态词与数字不重复：状态词已经是「N 次失败」时数字里不带
// 括号（同一行不说两遍）；运行本身失败（状态词是「失败」）时括号保留。
test('状态词是「N 次失败」时数字行去掉失败括号；「失败」时保留', async () => {
  const events = mainEvents()
  const process = buildProcess(events, mainRows())
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events, run: doneRun(), facts: factsSummary(mainRows()), running: false }))
  })

  let text = viewText()
  assert.ok(text.includes('1 次失败'), 'done 但有失败任务：状态词是失败次数')
  assert.ok(text.includes('任务 4 · 事实'), '数字行不带括号')
  assert.ok(!text.includes('（失败'), '同一行不说两遍')

  const failedRun = (): any => ({ id: 'r2', intent_id: 'i1', node: 'n1', status: 'failed' })
  await act(async () => {
    renderer!.update(React.createElement(ProcessView, { process, events, run: failedRun(), facts: factsSummary(mainRows()), running: false }))
  })
  text = viewText()
  assert.ok(text.includes('任务 4（失败 1）'), '运行本身失败时括号保留')
})

// 每条事实只出现一次：「前提与未锚定记录」块去掉，全部行都在
// 「登记的事实」一块里；登记了但没有一步认领的行（在 process.summaryFacts 里
// 且不是前提）带「未归属步骤」标注，不可点。
test('事实列表：无一步认领的行带「未归属步骤」，每条事实只出现一次', async () => {
  const rows = [...mainRows(), fact('f_gone', { evidence: 1, withdrawn: true, createdAt: '2026-11-30T08:00:00.000Z', title: '过期的假设' })]
  const events = mainEvents()
  const process = buildProcess(events, rows)
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events, run: doneRun(), facts: factsSummary(rows), running: false }))
  })

  const text = viewText()
  assert.ok(text.includes('未归属步骤'), '无一步认领的行带「未归属步骤」标注')
  assert.ok(
    !renderer!.root.findAll(
      (n) => n.type === 'button' && typeof n.props['aria-label'] === 'string' && n.props['aria-label'].includes('过期的假设'),
    ).length,
    '未归属行不是按钮',
  )
  assert.equal((text.match(/前提：授权范围/g) || []).length, 1, '前提行只在事实列表出现一次')
  assert.ok(!text.includes('前提与未锚定记录'), '前提与未锚定记录块不再出现')
})

// 事实超过 6 条先收起：先显示前 6 行，面板底部开关
// 「展开其余 N 条」/「收起」，长清单不把过程挤出首屏。
test('事实超过 6 条：先显示前 6 行和「展开其余 N 条」，点开后全部出现', async () => {
  const rows = Array.from({ length: 8 }, (_, i) =>
    fact(`f_p${i + 1}`, { evidence: 1, createdAt: '2026-12-01T01:00:54.000Z', title: `事实行 ${i + 1}` }),
  )
  const events = mainEvents()
  const process = buildProcess(events, rows)
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events, run: doneRun(), facts: factsSummary(rows), running: false }))
  })

  const toggle = () => renderer!.root.findAll((n) => n.type === 'button' && /展开其余 \d+ 条|收起/.test(textOf(n)))[0]
  assert.ok(toggle(), '面板底部有展开开关')
  let text = viewText()
  for (let i = 1; i <= 6; i++) assert.ok(text.includes(`事实行 ${i}`), `前 6 行里的第 ${i} 行`)
  assert.ok(!text.includes('事实行 7'), '第 7 行先不出现')
  assert.ok(!text.includes('事实行 8'), '第 8 行先不出现')

  await act(async () => { toggle().props.onClick() })
  text = viewText()
  assert.ok(text.includes('事实行 7') && text.includes('事实行 8'), '点开后全部出现')
  assert.ok(textOf(toggle()) === '收起', '开关文字变成「收起」')

  await act(async () => { toggle().props.onClick() })
  assert.ok(!viewText().includes('事实行 7'), '再点收起，回到前 6 行')
  assert.ok(viewText().includes('展开其余 2 条'), '开关文字回到「展开其余 2 条」')
})

// 只看失败开着时点一条被滤掉步骤登记的事实：先关
// 掉筛选，那一步出现并处于展开状态。（真实滚动在 useEffect 里，组件测试
// 没有 document，只断言状态结果。）
test('只看失败开着时点被滤掉步骤的事实：筛选关闭且那一步展开', async () => {
  const events = mainEvents()
  const process = buildProcess(events, mainRows())
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events, run: doneRun(), facts: factsSummary(mainRows()), running: false }))
  })

  const toggle = () => renderer!.root.findAll((n) => n.type === 'button' && textOf(n) === '只看失败')[0]
  await act(async () => { toggle().props.onClick() })
  assert.equal(toggle().props['aria-pressed'], true, '筛选先打开')
  assert.equal(stepRows().length, 1, '第 2 步（无失败无问题）被滤掉')

  const jump = renderer!.root.findAll(
    (n) => n.type === 'button' && typeof n.props['aria-label'] === 'string' && n.props['aria-label'].includes('8080 的 /api/me 未授权可读'),
  )[0]
  assert.ok(jump, '被滤掉步骤的事实行仍在事实列表里')
  await act(async () => { jump.props.onClick() })
  assert.equal(toggle().props['aria-pressed'], false, '筛选自动关闭')
  assert.equal(stepRows().length, 3, '全部步骤恢复')
  assert.equal(stepRows()[1].props['aria-expanded'], true, '目标步骤处于展开状态')
})

// ---- 运行中与开场的组件测试 ----

const runningRun = (): any => ({ id: 'r9', intent_id: 'i1', node: 'n1', status: 'running' })

/** 吸底的当前步状态栏（role=status，读屏可感知）。 */
const statusBar = (): ReactTestInstance | undefined =>
  renderer!.root.findAll((n) => (n.props as any).role === 'status')[0]

// 运行中、最后一步还没有模型消息（日志截在第一次模型请求状态之后）：行的
// 第二列位置与吸底状态栏都显示「等模型…」；running 为假时两者都不出现。
test('运行中最后一步在等模型：行与吸底状态栏显示「等模型…」，结束即消失', async () => {
  const events = mainEvents().slice(0, 5)
  const process = buildProcess(events, [])
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events, run: runningRun(), facts: null, running: true }))
  })

  assert.ok(rowText(stepRows()[0]).includes('等模型…'), '行的第二列位置显示等模型')
  assert.ok(statusBar(), '底部有吸底的当前步状态栏')
  assert.ok(textOf(statusBar()).includes('等模型…'), '状态栏的状态词')
  assert.ok(/\d{2}:\d{2}/.test(textOf(statusBar())), '状态栏带当前步时间')

  await act(async () => {
    renderer!.update(React.createElement(ProcessView, { process, events, run: doneRun(), facts: null, running: false }))
  })
  assert.ok(!viewText().includes('等模型…'), 'running 为假时行不显示等模型')
  assert.ok(!statusBar(), 'running 为假时状态栏不出现')
})

// 运行中、最后一步有任务还没有结果（日志截在工具调用之后、结果之前）：结果的
// 位置显示「进行中」，吸底状态栏同步并带当前任务摘要。
test('运行中最后一步在执行任务：结果位置显示「进行中」，状态栏带任务摘要', async () => {
  const events = mainEvents().slice(0, 7)
  const process = buildProcess(events, [])
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events, run: runningRun(), facts: null, running: true }))
  })

  assert.ok(rowText(stepRows()[0]).includes('进行中'), '结果的位置显示进行中')
  assert.ok(statusBar(), '吸底状态栏出现')
  assert.ok(textOf(statusBar()).includes('进行中'), '状态栏的状态词')
  assert.ok(textOf(statusBar()).includes('mkdir -p raw && ls -la'), '状态栏带当前任务摘要')
})

// 开场：prelude 有内容时它就是步骤列表的第一行，与步骤完全
// 同一种行与展开区——想法位置写「开场」，时间取其中最早事件的 at；点击展开
// 能看到其中内容。没有 prelude 就没有这一行。
test('开场内容是步骤列表的第一行，与步骤同一种行；没有开场时没有这一行', async () => {
  const events = [event('warning', { at: t('01:00:01.500Z'), text: '目标目录不存在' }), ...mainEvents()]
  const process = buildProcess(events, mainRows())
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events, run: doneRun(), facts: factsSummary(mainRows()), running: false }))
  })

  assert.equal(stepRows().length, 4, '开场行 + 三个步骤行')
  const first = rowText(stepRows()[0])
  assert.ok(first.includes('开场'), '第一行想法位置写「开场」')
  assert.ok(!first.includes('No raw dir yet'), '第一行不是第一步的想法')
  assert.ok(/\d{2}:\d{2}/.test(first), '带最早事件的时间')
  assert.equal(stepRows()[0].props['aria-expanded'], false, '开场行默认收起')
  await act(async () => { stepRows()[0].props.onClick() })
  assert.equal(stepRows()[0].props['aria-expanded'], true, '开场行可展开')
  assert.ok(viewText().includes('目标目录不存在'), '展开后出现开场里的问题')

  const plain = buildProcess(mainEvents(), mainRows())
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process: plain, events: mainEvents(), run: doneRun(), facts: null, running: false }))
  })
  assert.equal(stepRows().length, 3, '没有开场时只有步骤行')
  assert.ok(stepRows().every((row) => !rowText(row).includes('开场')), '没有「开场」这一行')
})

// ---- 运行状态词、结论小标题与展开区 region ----

// 运行中带失败任务：状态词永远是「进行中」，失败次数写在
// 数字里；「N 次失败」这个状态词只给已结束的运行。状态词是 b 元素，事件流
// 头部的同类信息是 span——按元素区分两处。
test('运行中带失败任务：结论区状态词是进行中，失败次数在数字里', async () => {
  const events = mainEvents()
  const process = buildProcess(events, mainRows())
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events, run: runningRun(), facts: null, running: true }))
  })

  const words = renderer!.root.findAll((n) => n.type === 'b' && textOf(n))
  assert.ok(words.some((n) => textOf(n) === '进行中'), '结论区状态词是进行中')
  assert.ok(!words.some((n) => /次失败/.test(textOf(n))), '运行中不显示「N 次失败」状态词')
  assert.ok(viewText().includes('任务 4（失败 1）'), '失败次数写在数字里')
})

// 结论正文的小标题：结束是「结论」，运行中是「最近的模型
// 文本」；显示最后一条问题时是「最后一条问题」；「没有结论文本」不加小标题。
test('结论正文带小标题，按运行状态与正文类型变化', async () => {
  const events = mainEvents()
  const doneProcess = buildProcess(events, mainRows())
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process: doneProcess, events, run: doneRun(), facts: null, running: false }))
  })
  let text = viewText()
  assert.ok((text.match(/结论/g) ?? []).length >= 2, '结束语下面有小标题「结论」（正文标题之外再加一处）')
  assert.ok(!text.includes('最近的模型文本'), '结束时不是「最近的模型文本」')

  await act(async () => {
    renderer!.update(React.createElement(ProcessView, { process: doneProcess, events, run: runningRun(), facts: null, running: true }))
  })
  assert.ok(viewText().includes('最近的模型文本'), '运行中正文是最近的模型文本')
  // 模型原话里可以出现「结论」二字（原样显示，不改写）；断言只看小标题本身。

  const problemEvents = [
    event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
    modelMessage('01:00:02.000Z', [{ tool_call: { id: 'c1', name: 'bash' } }]),
    event('tool_call', { at: t('01:00:03.000Z'), tool: 'bash', call_id: 'c1' }),
    event('tool_result', { at: t('01:00:04.000Z'), call_id: 'c1', ok: false, text: 'boom' }),
    event('error', { at: t('01:00:05.000Z'), text: '请求被拒：401' }),
  ]
  const problemProcess = buildProcess(problemEvents, [])
  await act(async () => {
    renderer!.update(React.createElement(ProcessView, { process: problemProcess, events: problemEvents, run: doneRun(), facts: null, running: false }))
  })
  assert.ok(viewText().includes('最后一条问题'), '问题正文的小标题')

  const emptyEvents = [
    event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
    modelMessage('01:00:02.000Z', [{ tool_call: { id: 'c1', name: 'bash' } }]),
    event('tool_call', { at: t('01:00:03.000Z'), tool: 'bash', call_id: 'c1' }),
    event('tool_result', { at: t('01:00:04.000Z'), call_id: 'c1', ok: true, text: 'total 0' }),
  ]
  const emptyProcess = buildProcess(emptyEvents, [])
  await act(async () => {
    renderer!.update(React.createElement(ProcessView, { process: emptyProcess, events: emptyEvents, run: doneRun(), facts: null, running: false }))
  })
  text = viewText()
  assert.ok(text.includes('没有结论文本'), '写明没有结论文本')
  // 「没有结论文本」文案本身含「结论」子串，无法按子串断言它缺席；两个小
  // 标题的缺席即可说明没有加小标题。
  assert.ok(!text.includes('最后一条问题') && !text.includes('最近的模型文本'), '此时不加小标题')
})

// 展开区：容器带 role="region" 和可读的 aria-label（带这一步
// 的时间），读屏能定位到每一步的全过程区域。
test('展开区带 role=region 与带时间的 aria-label', async () => {
  const events = mainEvents()
  const process = buildProcess(events, mainRows())
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { process, events, run: doneRun(), facts: null, running: false }))
  })

  const regions = () => renderer!.root.findAll((n) => (n.props as any).role === 'region')
  assert.equal(regions().length, 3, '每个步骤一个展开区容器')
  assert.equal(regions()[1].props.hidden, true, '收起时展开区隐藏')
  for (const region of regions()) {
    assert.match(String(region.props['aria-label']), /\d{2}:\d{2}/, 'aria-label 带这一步的时间')
  }

  await act(async () => { stepRows()[1].props.onClick() })
  assert.equal(regions()[1].props.hidden, false, '展开后区域显示')
})

// 行内布局的源码锁（照窄容器测试「芯片限宽」那条的先例：真实布局组件
// 测试抓不到，锁在浏览器里逐行量过的类名）。改这批类名前的失败数字
// （对 81 行全量逐行量的）：
// - 任务文字格以 0 为基准（flex-[3_1_0%]）只能分「别人剩下的」：600 像素
//   面板下 6 行任务文字宽度是 0（`python3 脚本` 整个不见），880 像素下 5 行
//   只剩 12px。
// - 命令 cd 到基准目录之外时目录标签是一整条绝对路径，芯片 532px 不能收缩，
//   600 像素下超出行的内容区 73px。
// - 「→ 目标」按内容宽度占位，会去挤任务文字。
// - 两行形态固定 3:1：任务很短时结果被截到十几个字符（880 像素下结果文字
//   平均 152px、720 像素下 112px），任务格空着一半。
// 边界：1488/880/720/600 四档宽度、全部行。改成内容基准 + 逐格限宽后
// 复量：四档越界元素全部为 0；任务文字最窄 600 下 191px、720 与 880 下
// 80px（`python3 脚本` 完整）；结果文字平均 880 下 310px、720 下 207px；
// 行高一档/两档/三档不变。
// 一行形态的想法:任务份额是 3:2（结果 1 份）：按 2:3 分时想法被截得比任务
// 命令短得多——1440 窗口下 80 步里只有 15 步的想法完整，最窄几行只剩
// 16–63px，任务文字列中位数 394px、多数用不满自己的份额。对调成 3:2 后
// 注入实验（同一份 80 步的真实日志，行内宽度 896/1060/1448）：完整显示的
// 想法 14/15/21 → 18/23/58，任务完整 40/41/59 → 35/38/41，三段合计
// 86/94/126 → 85/99/145；零越界，行高三档不变。另外两份真实日志（231 步、
// 38 步）方向一致。
// 窄容器（不到 @md，28rem = 448px 行内宽度）的让位：「→ 目标」整个不
// 显示，其余标记芯片（Mark）的上限从 10rem 收到 6rem。为什么用断点而不是
// 让芯片跟着收缩：三份真实日志（80/231/38 步）在行内宽度 350px（390 窗口）
// 下任务文字被挤到 25/33/39px，448px 及以上没有这个问题；而「芯片先于文字
// 收缩」会把芯片挤成只剩内边距的 12–28px 细条，看得见一个「/」或「产…」，
// 不能用。收掉之后行内 350px 下任务文字 147/181/103px，390px 下第一份
// 187px，430px 下 227/261/183px，零越界；448px（@md 临界）及以上不变
// （第一份 79px@448、191px@560）。完整的目标在展开区仍可读。
// 这条锁只锁类名组合，不量像素——量到的数字是改类名的依据，不是断言。
test('行内布局源码锁：任务文字内容基准、想法与任务 3:2、目标格与标记芯片限宽、窄容器让位、两行第二行按内容分配', async () => {
  const source = await readFile(fileURLToPath(new URL('../src/console/ProcessView.tsx', import.meta.url)), 'utf8')

  // 任务文字格以自身内容为基准（不以 0 为基准只分剩余），一行形态换固定
  // 份额保持列对齐；想法格一行形态拿 3 份（与任务 2 份成 3:2，结果 1 份）。
  assert.match(source, /flex-\[1_1_auto\] @4xl:flex-\[2_1_0%\]/, '任务文字格：flex-[1_1_auto] @4xl:flex-[2_1_0%]')
  assert.doesNotMatch(source, /@4xl:flex-\[3_1_0%\]/, '任务文字格一行形态不再拿 3 份')
  assert.match(source, /min-w-0 flex-\[3_1_0%\] items-baseline/, '想法格：flex-[3_1_0%]')

  // 「→ 目标」是最先让位的格子：按上限收缩，不按内容宽度去挤任务文字；
  // 不到 @md（28rem）整个不显示（窄容器下它和芯片会把任务文字挤没）。
  assert.match(source, /max-w-\[10rem\] @4xl:max-w-\[15rem\]/, '目标格限宽 10rem（一行形态 15rem）')
  assert.match(source, /hidden @md:block/, '目标格不到 @md 不渲染')

  // 标记芯片（Mark）：目录标签可能是整条绝对路径，照左栏芯片限宽的现成
  // 做法；不到 @md 上限收到 6rem，给任务文字让位。
  assert.match(source, /max-w-\[min\(6rem,100%\)\] @md:max-w-\[min\(10rem,100%\)\]/, 'Mark 限宽且截断：窄档 6rem，@md 恢复 10rem')

  // 两行形态的第二行按内容分配：任务侧按内容宽度、最宽四分之三，结果侧拿
  // 剩余，不再是固定 3:1。
  assert.match(source, /@2xl:flex-\[0_1_auto\] @2xl:max-w-\[75%\]/, '任务侧按内容宽度、最宽 75%')
  assert.match(source, /@2xl:flex-\[1_1_0%\]/, '结果侧拿剩余空间')
  assert.doesNotMatch(source, /@2xl:flex-\[3_1_0%\]/, '两行形态不再固定 3:1')

  // 点事实行的滚动：必须在提交之后（useEffect）才发生——
  // 点击处理函数里同步调用时那一步还没渲染展开，对隐藏元素 scrollIntoView
  // 不起作用（量到的现象：点完那一步展开了，行还在视口外 4138px 处不动）。
  assert.match(source, /useEffect\(\(\) => \{[\s\S]*?scrollIntoView\(/, 'scrollIntoView 在 useEffect 里')
  assert.doesNotMatch(source, /onJump[\s\S]{0,300}scrollIntoView/, '点击处理函数里不再直接滚动')

  // —— 实时与边界的源码锁（组件测试抓不到的部分）——
  // 根元素是命名容器：三档容器查询生效的前提。
  assert.match(source, /"@container /, '根元素带 @container')
  // 步骤行同时用到两档容器变体：三档行形态没有回退。
  assert.match(source, /@2xl:flex-row/, '步骤行有 @2xl 档')
  assert.match(source, /@4xl:contents/, '步骤行有 @4xl 档')
  // 吸底状态栏与脉冲：运行中的反馈必须带 motion-safe 前缀。
  assert.match(source, /sticky bottom-0/, '吸底行 sticky bottom-0')
  assert.match(source, /motion-safe:animate-pulse/, '脉冲带 motion-safe 前缀')
  assert.doesNotMatch(source, / animate-pulse/, '没有裸 animate-pulse')
  // 第二列容器是条件渲染的（有任务、有结果或显示「等模型…」时才渲染）：
  // 只带问题与状态变化的收尾步不留空的第二列——那份真实日志的最后一步在
  // 880 像素下行高 48px（其他单行 41px），就是空的第二列多占了一个网格行。
  assert.match(
    source,
    /\{\(task \|\| settled \|\| live\) && \(\s*<span className="col-start-2 /,
    '第二列容器条件渲染',
  )
})
