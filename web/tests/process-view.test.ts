// 过程视图组件（4z，2026-12-16 重做后的形态）：平铺行——每个工具调用一行、
// 连续推理并成一块、问题自成一格；展开才经原文区间接口取详情。
//
// 测试缝（已确认）：组件的公共接口——传入 buildSummaryProcess 的输出（折叠
// 事件流的帧）与事件流帧本身，断言渲染出的文本与 aria-* 属性
// （react-test-renderer，无 DOM，不断言类名，真实布局在浏览器里核对）。
// 展开取原文的接口（api.runEventRange）在测试里桩掉，返回的原文事件跑
// buildProcess 得到详情，不手写模型输出。例外：行内布局的回归组件测试抓不
// 到（无 DOM、不量像素），照窄容器测试的先例用源码锁补（见文末那条）。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import path from 'node:path'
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

// api 桩：只桩 ProcessView 用到的入口（runEventRange 展开区间）。
// 组件以相对路径引用 lib/api，ssrLoadModule 以根相对路径读同一模块——两种
// 形式都要落到同一个虚拟模块，测试手里才有与组件相同的那个实例。
const srcDir = fileURLToPath(new URL('../src', import.meta.url))
const apiCalls: { runID: string; from: number; to: number }[] = []
const apiStub = {
  name: 'stub-api-process-view',
  enforce: 'pre' as const,
  resolveId(id: string, importer?: string) {
    let file = ''
    if (id.startsWith('@/')) file = path.join(srcDir, id.slice(2))
    else if (id.startsWith('.')) file = path.resolve(path.dirname(importer ?? srcDir), id)
    else if (id.startsWith('/')) file = path.join(path.dirname(srcDir), id)
    else return null
    return file.replace(/\.tsx?$/, '') === path.join(srcDir, 'lib/api') ? '\0stub-api-process-view' : null
  },
  load(id: string) {
    if (id !== '\0stub-api-process-view') return null
    return [
      "export const __rangeCalls = []",
      "export const __setRangeRaw = (raw) => { __rangeRaw = raw }",
      "let __rangeRaw = []",
      "export const api = {",
      "  runEventRange: async (runID, from, to) => {",
      "    __rangeCalls.push({ runID, from, to })",
      "    const events = __rangeRaw.slice(from - 1, to).map((event, i) => ({ position: from + i, event }))",
      "    return { events, total: __rangeRaw.length }",
      "  },",
      "}",
    ].join('\n')
  },
}

let server: Awaited<ReturnType<typeof createTestServer>>
let ProcessView: React.ComponentType<any>
let buildSummaryProcess: (frames: any[]) => any
let rangeCalls: typeof apiCalls
let setRangeRaw: (raw: any[]) => void
let renderer: ReactTestRenderer | undefined

before(async () => {
  server = await createTestServer({
    configFile: false,
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [react(), uiStub, themeStub, lucideStub, apiStub],
    esbuild: false,
    ssr: { noExternal: ['lucide-react'] },
    resolve: {
      alias: [{ find: '@', replacement: fileURLToPath(new URL('../src', import.meta.url)) }],
      dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
    },
  })
  const processModule = await server.ssrLoadModule('/src/console/process.ts')
  buildSummaryProcess = processModule.buildSummaryProcess
  ProcessView = (await server.ssrLoadModule('/src/console/ProcessView.tsx')).ProcessView
  const api = await server.ssrLoadModule('/src/lib/api.ts')
  rangeCalls = api.__rangeCalls
  setRangeRaw = api.__setRangeRaw
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
  rangeCalls.length = 0
})
after(async () => { await server?.close() })

// ---- 夹具：主例子的折叠帧（行号连续、与服务端折叠语义一致） ----

/** 一段 turn 的折叠行：整个 turn 的全文一行（folded:true），id = 末行行号。 */
const turn = (line: number, role: string, text: string, turnID = ''): any => ({
  kind: 'message_delta', role, text, folded: true, line, ...(turnID ? { turn_id: turnID } : {}),
})

/** 一次调用与配对结果折成的一行摘要。 */
const toolSummary = (over: Record<string, unknown>): any => ({ kind: 'tool_summary', folded: true, ...over })

const mainFrames = (): any[] => [
  turn(4, 'reasoning', 'No raw dir yet. I need to create it before saving evidence.', 't1'),
  toolSummary({ line: 8, call_line: 7, tool: 'bash', call_id: 'c1', arguments: 'cd /work/cases/in_1 && mkdir -p raw && ls -la', ok: true, duration_ms: 8 }),
  turn(13, 'reasoning', 'Fetch the profile endpoint and save the body.\nIt needs the static token.', 't2'),
  toolSummary({ line: 18, call_line: 15, tool: 'bash', call_id: 'c2', arguments: "cd /work/cases/in_1/raw && python3 - <<'PY'", ok: true, duration_ms: 1200 }),
  turn(22, 'reasoning', 'Token expired. Retry with the fresh one.', 't3'),
  toolSummary({ line: 26, call_line: 24, tool: 'bash', call_id: 'c3', arguments: 'cd /work/cases/in_1; cd raw; curl -s -o /dev/null -w "%{http_code}" http://192.0.2.10:8080/api/me', ok: false, duration_ms: 1000 }),
  toolSummary({ line: 27, call_line: 25, tool: 'read', call_id: 'c4', arguments: '/work/cases/in_1/raw/token.txt', ok: true, duration_ms: 3 }),
  { kind: 'error', text: '请求被拒：401', line: 28 },
  turn(31, 'reasoning', 'Wrap up.'),
  turn(32, 'assistant', '## 结论\n未授权链成立。'),
]

/** 展开接口取回的原文：整本日志按行号给足（桩按行号 1 起切片），主例子
 *  帧提到的行有真事件，其余行是状态填充。 */
const rawLine = (kind: string, over: Record<string, unknown> = {}): any => ({ kind, at: '2026-12-01T01:00:00.000Z', ...over })
const rawJournal = (): any[] =>
  Array.from({ length: 32 }, (_, i) => {
    const line = i + 1
    if (line === 15) return rawLine('tool_call', { tool: 'bash', call_id: 'c2', raw: { tool_call: { id: 'c2', name: 'bash', arguments: "cd /work/cases/in_1/raw && python3 - <<'PY'\nimport requests\nr = requests.get('http://192.0.2.10:8080/api/me')\nprint(r.status_code)\nPY" } } })
    if (line === 16) return rawLine('http', { text: 'GET http://192.0.2.10:8080/api/me' })
    if (line === 18) return rawLine('tool_result', { tool: 'bash', call_id: 'c2', ok: true, duration_ms: 1200, text: '200\n' })
    return rawLine('status', { state: 'llm_request', text: 'llm_request' })
  })

const fact = (id: string, over: Record<string, unknown> = {}): any =>
  ({
    id,
    kind: 'host',
    title: `事实 ${id}`,
    withdrawn: false,
    version: 1,
    evidence: 0,
    role: 'declared',
    createdAt: '2026-12-01T01:00:54.000Z',
    ...over,
  })

const doneRun = (): any => ({
  id: 'r1', intent_id: 'i1', node: 'n1', status: 'done',
  started_at: '2026-12-01T01:00:00.000Z', events: 32, declared_facts: 1,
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

/** 平铺行：aria-controls 指向 process-row- 前缀展开区的按钮就是行
 *  （事件流的折叠按钮与收尾想法开关靠前缀区分）。 */
const rows = (): ReactTestInstance[] =>
  renderer!.root.findAll(
    (n) =>
      n.type === 'button' &&
      typeof n.props['aria-controls'] === 'string' &&
      n.props['aria-controls'].startsWith('process-row-'),
  )

const rowText = (row: ReactTestInstance): string => textOf(row)

const mount = async (frames = mainFrames(), props: Record<string, unknown> = {}): Promise<void> => {
  const process = buildSummaryProcess(frames)
  await act(async () => {
    renderer = create(
      React.createElement(ProcessView, {
        runID: 'r1', process, events: frames, run: doneRun(), facts: null, running: false, ...props,
      }),
    )
  })
}

// ---- 平铺行的组件测试 ----

test('平铺行：每个工具调用一行，连续推理各成一块，问题自成一格', async () => {
  await mount()
  // 主例子：4 次工具调用 + 5 块想法（4 段推理 + 1 段正文）+ 1 条问题行。
  // 问题行不是披露按钮，不计进 rows()。
  const all = rows()
  assert.equal(all.length, 9, `行数 = 工具 4 + 想法 5（实际 ${all.length}）`)
  const texts = all.map(rowText)
  assert.ok(texts[1].includes('bash') && texts[1].includes('mkdir -p raw && ls -la'), '工具行：工具名 + 参数首行')
  assert.ok(texts[3].includes("python3 - <<'PY'"), '脚本任务的参数首行（服务端折叠给的）')
  assert.ok(texts[5].includes('curl') && texts[5].includes('失败'), '失败的工具行带「失败」')
  assert.ok(texts[6].includes('read') && texts[6].includes('/work/cases/in_1/raw/token.txt'), 'read 工具行')
  assert.ok(viewText().includes('请求被拒：401'), '问题行（不是披露按钮，在全文里核对）')
  for (const thought of [texts[0], texts[2], texts[4], texts[7]]) {
    assert.ok(thought.includes('想法'), '推理块带「想法」标记')
  }
  assert.ok(texts[8].includes('模型文本') && texts[8].includes('## 结论'), '正文块带「模型文本」标记')
})

// 模型没留下参数原文时行不空占：参数首行缺席就显示工具名，不生成占位内容。
test('没有参数摘要的工具行显示工具名，没有占位文字', async () => {
  await mount([
    toolSummary({ line: 3, call_line: 2, tool: 'bash', call_id: 'c1', ok: true, duration_ms: 8 }),
  ])
  const row = rowText(rows()[0])
  assert.ok(!row.includes('无') && !row.includes('暂无'), '行里没有占位文字')
  assert.ok(row.includes('bash'), '行仍有工具名')
})

// 成败不只靠颜色：失败行有「失败」文字与叉图标；成功行配勾图标；
// 服务端标了 result_missing 的行带「未返回」。
test('失败行显示「失败」配叉图标；成功行配勾；未返回行带「未返回」', async () => {
  await mount([
    toolSummary({ line: 3, call_line: 2, tool: 'bash', call_id: 'c1', arguments: 'ls', ok: true, duration_ms: 8 }),
    toolSummary({ line: 5, call_line: 4, tool: 'bash', call_id: 'c2', arguments: 'curl', ok: false, duration_ms: 1000 }),
    toolSummary({ line: 7, call_line: 6, tool: 'bash', call_id: 'c3', arguments: 'hang', result_missing: true, call_id: 'c3' }),
  ])
  const mark = (row: ReactTestInstance): ReactTestInstance | undefined =>
    row.findAll((n) => n.type === 'svg' && ['Check', 'X'].includes(String(n.props['data-icon'])))[0]
  assert.equal(mark(rows()[0])?.props['data-icon'], 'Check', '成功行配勾图标')
  assert.equal(mark(rows()[0])?.props['aria-hidden'], 'true', '成败图标是装饰性的')
  const r1 = rowText(rows()[1])
  assert.ok(r1.includes('失败'), '失败行有「失败」文字')
  assert.equal(mark(rows()[1])?.props['data-icon'], 'X', '失败行配叉图标')
  assert.ok(rowText(rows()[2]).includes('未返回'), '未返回行带「未返回」')
})

// 行内可选标记：时长不少于 1 秒才显示（taskDuration 既有规则）。
test('行内可选标记：任务耗时按阈值出现', async () => {
  await mount()
  const texts = rows().map(rowText)
  assert.ok(texts[3].includes('1.2s'), '1200ms 显示耗时')
  assert.ok(texts[5].includes('1.0s'), '整秒耗时显示一位小数')
  assert.ok(!/\d\.\ds/.test(texts[1]), '8ms 的任务不显示耗时')
})

// 行首箭头与展开区：aria-expanded 翻转、aria-controls 指向的元素显隐；
// 展开经 runEventRange 取原文区间，跑 buildProcess 渲染全过程。
test('点击行展开取原文区间并渲染全过程；再点收起；同区间不重复取', async () => {
  setRangeRaw(rawJournal())
  await mount()
  const toolRow = () => rows()[3]
  assert.equal(toolRow().props['aria-expanded'], false, '默认收起')
  const detailId = toolRow().props['aria-controls']
  const region = () => renderer!.root.findAll((n) => (n.props as any).id === detailId)[0]
  assert.ok(region(), '展开区元素存在')
  assert.equal(region().props.hidden, true, '收起时展开区隐藏')
  assert.ok(!viewText().includes('import requests'), '收起时没有原文')

  await act(async () => { toolRow().props.onClick() })
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)) })
  assert.equal(toolRow().props['aria-expanded'], true, '点击后展开')
  assert.equal(rangeCalls.length, 1, '展开时取了一次原文区间')
  assert.deepEqual(rangeCalls[0], { runID: 'r1', from: 15, to: 18 }, '区间按 call_line 到结果行号')
  assert.equal(region().props.hidden, false, '展开区不再隐藏')
  const open = viewText()
  assert.ok(open.includes('任务'), '任务小节')
  assert.ok(open.includes('import requests'), '完整命令是脚本原文')
  assert.ok(open.includes('GET http://192.0.2.10:8080/api/me'), '请求行：方法与地址')
  assert.ok(open.includes('200'), '完整输出')

  await act(async () => { toolRow().props.onClick() })
  assert.equal(toolRow().props['aria-expanded'], false, '再点一次收起')
  assert.ok(!viewText().includes('import requests'), '收起后全文消失')
  assert.equal(rangeCalls.length, 1, '收起再展开不再重新取——同一区间已缓存')
})

// 想法块展开：原文区间里跑同一套解析，想法全文按模型思考原文渲染。
test('想法块展开显示思考原文', async () => {
  const journal = rawJournal()
  journal[12] = rawLine('message', {
    role: 'assistant', text: '',
    raw: { message: { role: 'assistant', content: [{ reasoning: { text: 'Fetch the profile endpoint and save the body.\nIt needs the static token.' } }] } },
  })
  setRangeRaw(journal)
  await mount()
  const thoughtRow = () => rows()[2]
  await act(async () => { thoughtRow().props.onClick() })
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)) })
  assert.ok(viewText().includes('想法（模型思考原文）'), '想法节名')
  assert.ok(viewText().includes('It needs the static token.'), '思考原文第二行也在')
})

test('事件流折叠块在最底部，默认收起，点击后出现折叠帧行', async () => {
  const frames = mainFrames()
  await mount(frames)
  const stream = () => renderer!.root.findAll((n) => n.type === 'button' && textOf(n).includes('事件流'))[0]
  assert.ok(stream(), '事件流折叠块存在')
  assert.equal(stream().props['aria-expanded'], false, '默认收起')
  const streamId = stream().props['aria-controls']
  const streamRegion = () => renderer!.root.findAll((n) => (n.props as any).id === streamId)[0]
  assert.ok(streamRegion(), 'aria-controls 指向的列表元素存在')
  assert.equal(streamRegion().props.hidden, true, '收起时列表隐藏')
  assert.ok(viewText().includes('10 条 · 工具 4 次'), '头部有帧计数与工具次数')

  await act(async () => { stream().props.onClick() })
  assert.equal(stream().props['aria-expanded'], true, '点击后展开')
  assert.equal(streamRegion().props.hidden, false, '展开后列表显示')
  const open = viewText()
  assert.ok(open.includes('tool_summary'), '工具摘要帧在列表里')
  assert.ok(open.includes('折叠'), '折叠帧带标记')
})

test('没有任何行时显示空态文案', async () => {
  await mount([])
  assert.ok(viewText().includes('该会话还没有执行记录'), '空态文案')
  assert.equal(rows().length, 0, '没有行')
})

test('登记的事实行带证据数；撤回的事实标注「已撤回」；前提行带前提标注', async () => {
  const factRows = [
    fact('f_ok', { evidence: 2, title: '8080 开着' }),
    fact('f_pre', { evidence: 1, role: 'premise', title: '前提：授权范围' }),
    fact('f_gone', { evidence: 1, withdrawn: true, title: '过期的假设' }),
  ]
  await mount(mainFrames(), { facts: factsSummary(factRows) })
  const text = viewText()
  assert.ok(text.includes('8080 开着') && text.includes('2 条证据'), '正常事实行的标题与证据数')
  assert.ok(text.includes('前提：授权范围') && text.includes('前提'), '前提行带前提标注')
  assert.ok(text.includes('过期的假设') && text.includes('已撤回'), '撤回事实标注「已撤回」')
  // 平铺视图没有可归属的步骤：事实行不是按钮（每条事实只在清单出现一次）。
  const factButtons = renderer!.root.findAll(
    (n) => n.type === 'button' && typeof n.props['aria-label'] === 'string' && n.props['aria-label'].includes('8080 开着'),
  )
  assert.equal(factButtons.length, 0, '事实行不可点')
  assert.equal((text.match(/8080 开着/g) ?? []).length, 1, '每条事实只出现一次')
})

test('事实超过 6 条：先显示前 6 行和「展开其余 N 条」，点开后全部出现', async () => {
  const factRows = Array.from({ length: 8 }, (_, i) =>
    fact(`f_p${i + 1}`, { evidence: 1, title: `事实行 ${i + 1}` }),
  )
  await mount(mainFrames(), { facts: factsSummary(factRows) })
  const toggle = () => renderer!.root.findAll((n) => n.type === 'button' && /展开其余 \d+ 条|收起/.test(textOf(n)))[0]
  assert.ok(toggle(), '面板底部有展开开关')
  let text = viewText()
  for (let i = 1; i <= 6; i++) assert.ok(text.includes(`事实行 ${i}`), `前 6 行里的第 ${i} 行`)
  assert.ok(!text.includes('事实行 7'), '第 7 行先不出现')

  await act(async () => { toggle().props.onClick() })
  text = viewText()
  assert.ok(text.includes('事实行 7') && text.includes('事实行 8'), '点开后全部出现')
  assert.ok(textOf(toggle()) === '收起', '开关文字变成「收起」')

  await act(async () => { toggle().props.onClick() })
  assert.ok(!viewText().includes('事实行 7'), '再点收起，回到前 6 行')
})

// 「只看失败」是切换开关：打开后只剩失败的工具行与问题行；结论与事实不受影响。
test('只看失败：打开后只剩失败工具与问题，结论与事实不受影响', async () => {
  await mount(mainFrames(), { facts: factsSummary([fact('f_ok', { evidence: 2, title: '8080 开着' })]) })
  const toggle = () => renderer!.root.findAll((n) => n.type === 'button' && textOf(n) === '只看失败')[0]
  assert.ok(toggle(), '开关存在')
  assert.equal(toggle().props['aria-pressed'], false, '默认关闭')
  assert.equal(rows().length, 9, '默认显示全部行')

  await act(async () => { toggle().props.onClick() })
  assert.equal(toggle().props['aria-pressed'], true, '打开后 aria-pressed 为 true')
  assert.equal(rows().length, 1, '只剩失败的工具行（问题行不是按钮，在文本里核对）')
  assert.ok(rowText(rows()[0]).includes('失败'), '留下的行带失败')
  assert.ok(viewText().includes('请求被拒：401'), '问题行也在')
  assert.ok(viewText().includes('未授权链成立。'), '结论区不受影响')
  assert.ok(viewText().includes('8080 开着'), '事实清单不受影响')

  await act(async () => { toggle().props.onClick() })
  assert.equal(toggle().props['aria-pressed'], false, '再点关闭')
  assert.equal(rows().length, 9, '恢复全部行')
})

// 「只看失败」只在至少有一行可筛时出现。
test('没有失败与问题的会话不出现「只看失败」开关', async () => {
  await mount([
    turn(2, 'reasoning', '看看目录。'),
    toolSummary({ line: 5, call_line: 4, tool: 'bash', call_id: 'c1', arguments: 'ls -la', ok: true, duration_ms: 8 }),
    turn(8, 'assistant', '完成。'),
  ])
  assert.equal(rows().length, 3, '全部行显示')
  assert.equal(
    renderer!.root.findAll((n) => n.type === 'button' && n.props['aria-pressed'] !== undefined).length,
    0,
    '没有可筛的行时不渲染开关',
  )
})

// ---- 结论区 ----

test('结论区：已完成、数字行与结论全文出现，收尾想法开关可开合', async () => {
  await mount([turn(2, 'reasoning', 'Nothing to fetch; wrap up directly.'), turn(3, 'assistant', '## 结论\n未授权链成立。')], {
    facts: factsSummary([]),
  })
  const text = viewText()
  assert.ok(text.includes('已完成'), 'done 运行的状态词')
  assert.ok(text.includes('工具 0'), '数字行：工具次数')
  assert.ok(text.includes('事实 0/0 · 证据 0 条'), '数字行：事实与证据')
  assert.ok(text.includes('执行 0s'), '数字行：执行时间')
  assert.ok(text.includes('未授权链成立。'), '结论全文')
  // 想法行在平铺列表里只露首行预览；结论区里思考原文默认收在「收尾想法」之后。
  const toggle = renderer!.root.findAll((n) => n.type === 'button' && textOf(n).includes('收尾想法'))[0]
  assert.ok(toggle, '带收尾思考时有「收尾想法」开关')
  assert.equal(toggle.props['aria-expanded'], false, '收尾思考默认不展开')
  await act(async () => { toggle.props.onClick() })
  assert.equal(toggle.props['aria-expanded'], true, '点开后展开')
  assert.ok(viewText().includes('Nothing to fetch; wrap up directly.'), '思考原文在结论区里')
  await act(async () => { toggle.props.onClick() })
  assert.equal(toggle.props['aria-expanded'], false, '再点收起')
})

test('结论区：失败运行没有结论文本时显示状态与最后一条问题', async () => {
  const failedRun = (): any => ({ id: 'r2', intent_id: 'i1', node: 'n1', status: 'failed' })
  await mount([
    toolSummary({ line: 5, call_line: 4, tool: 'bash', call_id: 'c1', arguments: 'curl', ok: false, duration_ms: 1000 }),
    { kind: 'error', text: '请求被拒：401', line: 6 },
    { kind: 'warning', text: '证据缺失', line: 7 },
  ], { run: failedRun() })
  const text = viewText()
  assert.ok(text.includes('失败'), 'failed 运行的状态词')
  assert.ok(text.includes('证据缺失'), '最后一条问题（warning 晚于 error）')
  assert.ok(!text.includes('没有结论文本'), '有问题时不写「没有结论文本」')
  const alert = renderer!.root.findAll((n) => n.type === 'svg' && n.props['data-icon'] === 'TriangleAlert')
  assert.ok(alert.length > 0, '问题带图标')
})

test('结论区：没有结论文本也没有问题时显示「没有结论文本」', async () => {
  await mount([toolSummary({ line: 5, call_line: 4, tool: 'bash', call_id: 'c1', arguments: 'ls', ok: true, duration_ms: 8 })])
  assert.ok(viewText().includes('没有结论文本'), '写明没有结论文本')
})

// 状态词与数字不重复：状态词已经是「N 次失败」时数字里不带括号；运行本身
// 失败（状态词是「失败」）时括号保留。
test('状态词是「N 次失败」时数字行去掉失败括号；「失败」时保留', async () => {
  await mount(mainFrames(), { facts: factsSummary([]) })
  let text = viewText()
  assert.ok(text.includes('1 次失败'), 'done 但有失败任务：状态词是失败次数')
  assert.ok(text.includes('工具 4 · 事实'), '数字行不带括号')
  assert.ok(!text.includes('（失败'), '同一行不说两遍')

  const failedRun = (): any => ({ id: 'r2', intent_id: 'i1', node: 'n1', status: 'failed' })
  await act(async () => {
    const process = buildSummaryProcess(mainFrames())
    renderer!.update(React.createElement(ProcessView, { runID: 'r1', process, events: mainFrames(), run: failedRun(), facts: factsSummary([]), running: false }))
  })
  text = viewText()
  assert.ok(text.includes('工具 4（失败 1）'), '运行本身失败时括号保留')
})

// 结算行保持原样：结束时出现，运行中不出现。
test('结算行只在运行结束后出现', async () => {
  // SettleRecord 形状照 kalman.settleLine 的读者给的：计数行原样拼它。
  const settle = {
    facts: 2, notes: 1, verified_evidence: 3, missing_evidence: 0,
    gain: { facts: 2, capabilities: 0, access: 1, coverage: 2 },
    premise_drift: [],
  }
  const runWithSettle = (): any => ({ ...doneRun(), settle })
  await mount([], { run: runWithSettle() })
  let text = viewText()
  assert.ok(text.includes('结算'), '结束的运行出现结算行')
  assert.ok(text.includes('没有记录') === false && text.includes('事实 2'), '结算计数')

  await act(async () => {
    const process = buildSummaryProcess([])
    renderer!.update(React.createElement(ProcessView, { runID: 'r1', process, events: [], run: runningRun(), facts: null, running: true }))
  })
  assert.ok(!viewText().includes('结算'), '在跑的运行不出现结算行')

  await act(async () => {
    const process = buildSummaryProcess([])
    renderer!.update(React.createElement(ProcessView, { runID: 'r1', process, events: [], run: { id: 'r1', intent_id: 'i1', node: 'n1', status: 'done' }, facts: null, running: false }))
  })
  assert.ok(viewText().includes('没有记录'), '没有记录的旧行写「没有记录」，不写全零')
})

// ---- 运行中 ----

const runningRun = (): any => ({ id: 'r9', intent_id: 'i1', node: 'n1', status: 'running' })

/** 吸底的当前状态栏（role=status，读屏可感知）。 */
const statusBar = (): ReactTestInstance | undefined =>
  renderer!.root.findAll((n) => (n.props as any).role === 'status')[0]

test('运行中：等模型时吸底状态栏显示「等模型…」，执行工具时显示「进行中」与任务摘要，结束即消失', async () => {
  const frames = mainFrames()
  const process = buildSummaryProcess(frames)
  await act(async () => {
    renderer = create(React.createElement(ProcessView, { runID: 'r1', process, events: frames, run: runningRun(), facts: null, running: true }))
  })
  assert.ok(statusBar(), '底部有吸底状态栏')
  assert.ok(textOf(statusBar()).includes('等模型…'), '最后一行已结算：在等模型')

  // 流上来了新的一行工具摘要、还没有结果：进行中，状态栏带任务摘要。
  const runningFrames = [...frames, toolSummary({ line: 34, call_line: 33, tool: 'bash', call_id: 'c9', arguments: 'ls -la /work' })]
  await act(async () => {
    const p = buildSummaryProcess(runningFrames)
    renderer!.update(React.createElement(ProcessView, { runID: 'r1', process: p, events: runningFrames, run: runningRun(), facts: null, running: true }))
  })
  assert.ok(textOf(statusBar()).includes('进行中'), '执行中的状态词')
  assert.ok(textOf(statusBar()).includes('ls -la /work'), '状态栏带当前任务摘要')
  assert.ok(rowText(rows().at(-1)!).includes('进行中'), '工具行自己也显示进行中')

  await act(async () => {
    const p = buildSummaryProcess(runningFrames)
    renderer!.update(React.createElement(ProcessView, { runID: 'r1', process: p, events: runningFrames, run: doneRun(), facts: null, running: false }))
  })
  assert.ok(!statusBar(), 'running 为假时状态栏不出现')
})

// ---- 行首箭头与展开区 region ----

test('行首有展开示意箭头：收起向右、展开向下；展开区带 role=region', async () => {
  await mount()
  const chevronOf = (row: ReactTestInstance): ReactTestInstance | undefined =>
    row.findAll((n) => n.type === 'svg' && String(n.props['data-icon'] ?? '').startsWith('Chevron'))[0]
  const first = rows()[0]
  assert.equal(chevronOf(first)?.props['data-icon'], 'ChevronRight', '收起时行首箭头向右')
  assert.equal(chevronOf(first)?.props['aria-hidden'], 'true', '箭头是装饰性的')

  const regions = () => renderer!.root.findAll((n) => (n.props as any).role === 'region')
  assert.equal(regions().length, 9, '想法与工具行各有一个展开区容器（问题行没有）')

  await act(async () => { first.props.onClick() })
  assert.equal(chevronOf(rows()[0])?.props['data-icon'], 'ChevronDown', '展开后箭头向下')
  assert.equal(regions()[0].props.hidden, false, '展开后区域显示')
})

// ---- 行内布局的源码锁（照窄容器测试的先例） ----
//
// 组件测试抓不到真实布局（无 DOM、不量像素）。这批类名组合锁的是三档行
// 形态的骨架：一行（@4xl 全并）、两行（@2xl 参数换行）、三行（窄容器堆叠），
// 以及标记芯片的窄档让位。改动前先在浏览器里逐档宽度核对。
test('行内布局源码锁：三档行形态、标记芯片窄档限宽、吸底状态栏与 motion-safe', async () => {
  const source = await readFile(fileURLToPath(new URL('../src/console/ProcessView.tsx', import.meta.url)), 'utf8')

  // 工具行用三档容器变体：一行形态 @4xl 全并（contents），两行形态 @2xl。
  assert.match(source, /@4xl:contents/, '工具行有 @4xl 一行档')
  assert.match(source, /@2xl:flex-row @2xl:items-center/, '工具有 @2xl 两行档')
  // 参数文字格窄档按内容收缩、最宽四分之三，把行尾让给状态。
  assert.match(source, /@2xl:flex-\[0_1_auto\] @2xl:max-w-\[75%\]/, '参数侧按内容宽度、最宽 75%')
  assert.match(source, /@2xl:flex-\[1_1_0%\]/, '状态侧拿剩余空间')
  // 标记芯片（Mark）：不到 @md（28rem）上限收到 6rem，给文字让位。
  assert.match(source, /max-w-\[min\(6rem,100%\)\] @md:max-w-\[min\(10rem,100%\)\]/, 'Mark 限宽且截断：窄档 6rem，@md 恢复 10rem')
  // 根元素是命名容器：三档容器查询生效的前提。
  assert.match(source, /"@container /, '根元素带 @container')
  // 吸底状态栏与脉冲：运行中的反馈必须带 motion-safe 前缀。
  assert.match(source, /sticky bottom-0/, '吸底行 sticky bottom-0')
  assert.match(source, /motion-safe:animate-pulse/, '脉冲带 motion-safe 前缀')
  assert.doesNotMatch(source, / animate-pulse/, '没有裸 animate-pulse')
  // 展开取原文在副作用里缓存：key 唯一确定区间，不在渲染路径里发请求。
  assert.match(source, /useRawSlice/, '展开取原文的钩子存在')
  assert.match(source, /runEventRange\(/, '展开经原文区间接口取详情')
})
