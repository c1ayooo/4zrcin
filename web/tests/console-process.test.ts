// 过程模型：一次运行的事件序列 + 这条意图的事实行 → 一步一行所需的全部
// 字段。纯函数，node 测试运行器直接跑，不依赖 DOM；期望值取自已算好的
// 字面量，不用与实现相同的算法重算。
import test from 'node:test'
import assert from 'node:assert/strict'
import {
  buildProcess,
  formatMs,
  stepIdea,
  stepIdeaOf,
  taskCommand,
  taskDuration,
  taskResultSummary,
  taskSummary,
} from '../src/console/process.ts'
import type { Event } from '../src/lib/types.ts'
import type { IntentFactRow } from '../src/lib/intent-detail.ts'

const t = (clock: string): string => `2026-12-01T${clock}`

const event = (kind: string, over: Partial<Event> = {}): Event =>
  ({ kind, at: t('01:00:00.000Z'), ...over }) as Event

/** 模型消息：text 是可见文本（工具轮为空串），思考在 raw.message.content。 */
const modelMessage = (clock: string, content: unknown[], text = ''): Event =>
  event('message', { at: t(clock), role: 'assistant', text, raw: { message: { role: 'assistant', content } } })

const fact = (id: string, over: Partial<IntentFactRow> = {}): IntentFactRow =>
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

/** 主例子的 28 行事件，逐行照抄（时间与参数不改）。 */
const mainEvents = (): Event[] => [
  event('run_started', { at: t('01:00:00.000Z') }),
  event('injected', { at: t('01:00:00.000Z'), prompt_section: 'brief', bytes: 999 } as Partial<Event>),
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

const mainRows = (): IntentFactRow[] => [
  fact('f_new', { evidence: 3, createdAt: '2026-12-01T01:00:54.000Z', title: '8080 的 /api/me 未授权可读' }),
  fact('f_pre', { evidence: 1, role: 'premise', createdAt: '2026-11-30T08:00:00.000Z', title: '前提：授权范围' }),
  fact('f_late', { createdAt: '2026-12-01T01:01:10.000Z', title: '晚到的记录' }),
]

test('主例子：按模型请求切 3 步，结论提出，事实归属与合计成立', () => {
  const p = buildProcess(mainEvents(), mainRows())
  assert.equal(p.steps.length, 3)
  assert.equal(p.prelude, undefined)
  const [s1, s2, s3] = p.steps
  // 第 1 步
  assert.equal(s1.id, '5')
  assert.equal(s1.at, '2026-12-01T01:00:02.000Z')
  assert.equal(s1.waitMs, 10000)
  assert.equal(s1.idea, 'No raw dir yet. I need to create it before saving evidence.')
  assert.equal(s1.narrative, 'No raw dir yet. I need to create it before saving evidence.')
  assert.equal(s1.fromReasoning, true)
  assert.equal(s1.tasks.length, 1)
  assert.deepEqual(s1.tasks[0].summary, { program: 'mkdir', label: 'mkdir -p raw && ls -la' })
  assert.deepEqual(s1.tasks[0].http, [])
  assert.equal(taskResultSummary(s1.tasks[0].result), 'total 0')
  // 第 2 步
  assert.equal(s2.id, '10')
  assert.equal(s2.waitMs, 40000)
  assert.equal(s2.idea, 'Fetch the profile endpoint and save the body.')
  assert.equal(s2.narrative, 'Fetch the profile endpoint and save the body.\nIt needs the static token.')
  assert.equal(s2.tasks.length, 1)
  // c2 执行期间的 http 事件给出「方法 + 路径」。
  assert.deepEqual(s2.tasks[0].summary, {
    program: 'python3',
    label: 'python3 脚本',
    lines: 5,
    dir: 'raw',
    target: 'GET /api/me',
  })
  assert.equal(s2.tasks[0].http.length, 1)
  assert.equal(taskResultSummary(s2.tasks[0].result), '200')
  assert.deepEqual(s2.artifacts, [{ tool: 'spray', text: 'web', at: '2026-12-01T01:00:54.000Z' }])
  assert.deepEqual(s2.handoffs, [
    { channel: 'peer', text: '共享发现变化：事实 f_1 的记录版本 v1（create）。', at: '2026-12-01T01:00:54.500Z' },
  ])
  assert.deepEqual(s2.facts.map((f) => f.id), ['f_new'])
  // 第 3 步
  assert.equal(s3.id, '18')
  assert.equal(s3.waitMs, 5000)
  assert.equal(s3.idea, 'Token expired. Retry with the fresh one.')
  assert.deepEqual(s3.tasks.map((task) => task.call.call_id), ['c3', 'c4'])
  assert.deepEqual(s3.tasks[0].summary, {
    program: 'curl',
    label: 'curl -s -o /dev/null -w "%{http_code}" http://192.0.2.10:8080/api/me',
    dir: 'raw',
  })
  assert.equal(taskResultSummary(s3.tasks[0].result), '失败')
  assert.deepEqual(s3.tasks[1].summary, { program: 'read', label: 'raw/token.txt' })
  assert.equal(taskResultSummary(s3.tasks[1].result), 'eyJfake.token.value')
  assert.deepEqual(s3.problems, [{ tone: 'error', text: '请求被拒：401', at: '2026-12-01T01:01:02.000Z' }])
  assert.deepEqual(s3.facts.map((f) => f.id), ['f_late'])
  // 结论、摘要事实、合计
  assert.deepEqual(p.conclusion, { text: '## 结论\n未授权链成立。', at: '2026-12-01T01:01:13.000Z', reasoning: 'Wrap up.' })
  assert.deepEqual(p.summaryFacts.map((f) => f.id), ['f_pre'])
  assert.deepEqual(p.totals, { steps: 3, tasks: 4, failedTasks: 1, problems: 1, llmMs: 55000, toolMs: 2211 })
})

test('日志没有模型请求状态时按模型消息切步，每步没有 waitMs，结论照常', () => {
  // 别的宿主版本不记 llm_request 状态：删除主例子的 4 条状态事件后，步骤在
  // 模型消息处打开，id 是删除后的行号；收尾的结论文本仍被提出。
  const events = mainEvents().filter((e) => !(e.kind === 'status' && e.state === 'llm_request'))
  const p = buildProcess(events, [])
  assert.deepEqual(p.steps.map((s) => s.id), ['5', '9', '16'])
  for (const step of p.steps) assert.equal(step.waitMs, undefined)
  assert.equal(p.conclusion?.text, '## 结论\n未授权链成立。')
})

test('模型消息既无思考也无可见文本，想法与叙述为空、fromReasoning false', () => {
  // 不生成任何占位内容：模型没留下话就是空串。
  const p = buildProcess([
    event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
    modelMessage('01:00:02.000Z', [{ tool_call: { id: 'c1', name: 'bash' } }]),
  ], [])
  assert.equal(p.steps.length, 1)
  assert.equal(p.steps[0].idea, '')
  assert.equal(p.steps[0].narrative, '')
  assert.equal(p.steps[0].fromReasoning, false)
})

test('可见文本与思考并存，叙述取可见文本、fromReasoning false', () => {
  // 步骤里放一个任务，避免这一步被整步提升为结论（吸收规则由主例子覆盖）。
  const p = buildProcess([
    event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
    modelMessage('01:00:02.000Z', [
      { reasoning: { text: '内部的思考。' } },
      { text: { text: '给用户的话。' } },
      { tool_call: { id: 'c1', name: 'bash' } },
    ], '给用户的话。'),
    event('tool_call', { at: t('01:00:03.000Z'), tool: 'bash', call_id: 'c1' }),
  ], [])
  assert.equal(p.steps.length, 1)
  assert.equal(p.steps[0].narrative, '给用户的话。')
  assert.equal(p.steps[0].idea, '给用户的话。')
  assert.equal(p.steps[0].fromReasoning, false)
})

test('原始负载缺失或形状不对时不报错，想法为空', () => {
  // 一次性事件接口与旧日志的行没有 raw，或 raw 不是对象：读作没有思考。
  const p = buildProcess([
    event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
    event('message', { at: t('01:00:02.000Z'), role: 'assistant', text: '' }),
    event('message', { at: t('01:00:03.000Z'), role: 'assistant', text: '', raw: '不是对象' }),
    event('message', { at: t('01:00:04.000Z'), role: 'assistant', text: '', raw: { message: { content: '不是数组' } } }),
  ], [])
  assert.equal(p.steps.length, 1)
  assert.equal(p.steps[0].narrative, '')
  assert.equal(p.steps[0].idea, '')
})

test('思考首行超过 80 字，idea 截到 80 字以 … 结尾', () => {
  const p = buildProcess([
    event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
    modelMessage('01:00:02.000Z', [{ reasoning: { text: 'x'.repeat(90) } }]),
  ], [])
  assert.equal(p.steps[0].idea, `${'x'.repeat(80)}…`)
  assert.equal(p.steps[0].narrative, 'x'.repeat(90))
  assert.equal(p.steps[0].fromReasoning, true)
})

test('没有调用 id 的结果配给最近一个还没有结果的任务', () => {
  const p = buildProcess([
    event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
    event('tool_call', { at: t('01:00:02.000Z'), tool: 'bash', call_id: 'c1' }),
    event('tool_call', { at: t('01:00:03.000Z'), tool: 'bash' }),
    event('tool_result', { at: t('01:00:04.000Z'), ok: true, text: '第二行的结果' }),
  ], [])
  const tasks = p.steps[0].tasks
  assert.equal(tasks.length, 2)
  assert.equal(tasks[0].result, undefined)
  assert.equal(tasks[1].result?.text, '第二行的结果')
})

test('没有未完成任务时的 http 事件被忽略', () => {
  // http 仍留在事件流里，只是不进过程：没有可挂的任务就不挂。
  const p = buildProcess([
    event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
    event('tool_call', { at: t('01:00:02.000Z'), tool: 'bash', call_id: 'c1' }),
    event('tool_result', { at: t('01:00:03.000Z'), call_id: 'c1', ok: true, text: 'ok' }),
    event('http', { at: t('01:00:04.000Z'), text: 'GET http://192.0.2.10/x' }),
  ], [])
  assert.deepEqual(p.steps[0].tasks[0].http, [])
})

test('带正文的 injected、collab_message、非信封用户消息都记交接；无正文注入不记', () => {
  // 同伴信封（记同伴、取信封正文）由主例子的第 2 步覆盖。
  const p = buildProcess([
    event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
    event('injected', { at: t('01:00:02.000Z'), text: '注入的提示' }),
    event('injected', { at: t('01:00:03.000Z'), prompt_section: 'ops', bytes: 5 } as Partial<Event>),
    event('collab_message', { at: t('01:00:04.000Z'), text: '同伴的话' }),
    event('message', { at: t('01:00:05.000Z'), role: 'user', text: '操作员插话' }),
  ], [])
  assert.deepEqual(p.steps[0].handoffs, [
    { channel: 'injected', text: '注入的提示', at: t('01:00:02.000Z') },
    { channel: 'peer', text: '同伴的话', at: t('01:00:04.000Z') },
    { channel: 'injected', text: '操作员插话', at: t('01:00:05.000Z') },
  ])
})

test('最后一步带任务且有结论文本，步骤保留、结论照常提取', () => {
  // 提升为结论的只有「只有文本」的最后一步；带任务的最后一步仍是步骤。
  const p = buildProcess([
    event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
    modelMessage('01:00:02.000Z', [{ tool_call: { id: 'c1', name: 'bash' } }]),
    event('tool_call', { at: t('01:00:03.000Z'), tool: 'bash', call_id: 'c1' }),
    event('tool_result', { at: t('01:00:04.000Z'), call_id: 'c1', ok: true, text: 'ok' }),
    modelMessage('01:00:05.000Z', [{ reasoning: { text: '收尾。' } }], '## 结论\n已收口。'),
  ], [])
  assert.equal(p.steps.length, 1)
  assert.equal(p.steps[0].tasks.length, 1)
  assert.deepEqual(p.conclusion, { text: '## 结论\n已收口。', at: t('01:00:05.000Z'), reasoning: '收尾。' })
})

test('整份日志没有可见文本，没有结论，最后一步保留', () => {
  const p = buildProcess([
    event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
    modelMessage('01:00:02.000Z', [{ reasoning: { text: '想了一下。' } }]),
    event('tool_call', { at: t('01:00:03.000Z'), tool: 'bash', call_id: 'c1' }),
    event('tool_result', { at: t('01:00:04.000Z'), call_id: 'c1', ok: true, text: 'ok' }),
  ], [])
  assert.equal(p.conclusion, undefined)
  assert.equal(p.steps.length, 1)
})

test('第一个模型请求之前的工具调用进开场；只有任务简报时没有开场', () => {
  // 只有叙述不产出开场（规则 9）；用户角色的任务简报也不算交接。
  const withTool = buildProcess([
    event('run_started', { at: t('01:00:00.000Z') }),
    event('tool_call', { at: t('01:00:01.000Z'), tool: 'bash', call_id: 'c0' }),
    event('tool_result', { at: t('01:00:02.000Z'), call_id: 'c0', ok: true, text: 'ok' }),
    event('status', { at: t('01:00:03.000Z'), state: 'llm_request' }),
    modelMessage('01:00:04.000Z', [{ reasoning: { text: '开工。' } }]),
  ], [])
  assert.ok(withTool.prelude)
  assert.equal(withTool.prelude.tasks.length, 1)
  assert.equal(withTool.steps.length, 1)

  const briefOnly = buildProcess([
    event('run_started', { at: t('01:00:00.000Z') }),
    event('injected', { at: t('01:00:00.000Z'), prompt_section: 'brief', bytes: 9 } as Partial<Event>),
    event('message', { at: t('01:00:01.000Z'), role: 'user', text: '任务简报。' }),
    event('status', { at: t('01:00:02.000Z'), state: 'llm_request' }),
    modelMessage('01:00:03.000Z', [{ reasoning: { text: '开工。' } }]),
  ], [])
  assert.equal(briefOnly.prelude, undefined)
})

/** 只带一条 command 参数的 bash 调用，供摘要表逐行取用。 */
const bashCall = (command: string): Event =>
  event('tool_call', {
    tool: 'bash', call_id: 'c', text: 'bash function',
    raw: { tool_call: { arguments: JSON.stringify({ command }) } },
  })

// 摘要规则的期望例子，逐行各一条（基准目录都是 /work/cases/in_1）。

test('cd 掉基准目录，label 是余下命令', () => {
  assert.deepEqual(taskSummary(bashCall('cd /work/cases/in_1 && ls -la'), '/work/cases/in_1'), {
    program: 'ls',
    label: 'ls -la',
  })
})

test('heredoc 脚本给出程序名、「脚本」标签、行数与正文 URL 的 target', () => {
  const command = "cd /work/cases/in_1/raw && python3 - <<'PY'\nimport requests\nr = requests.get('http://192.0.2.10:8080/api/me')\nprint(r.status_code)\nPY"
  // 没有 http 事件时，target 取正文第一个 URL 字面量（去协议）。
  assert.deepEqual(taskSummary(bashCall(command), '/work/cases/in_1'), {
    program: 'python3',
    label: 'python3 脚本',
    lines: 5,
    dir: 'raw',
    target: '192.0.2.10:8080/api/me',
  })
})

test('分号连着的多个 cd 段，dir 取最后一个目标的相对形式', () => {
  assert.deepEqual(taskSummary(bashCall('cd /work/cases/in_1; cd raw; curl -s http://192.0.2.10:8080/me'), '/work/cases/in_1'), {
    program: 'curl',
    label: 'curl -s http://192.0.2.10:8080/me',
    dir: 'raw',
  })
})

test('单行解释器调用不是脚本，label 照原文', () => {
  assert.deepEqual(taskSummary(bashCall('cd /work/cases/in_1/raw && python3 -c "print(1)"'), '/work/cases/in_1'), {
    program: 'python3',
    label: 'python3 -c "print(1)"',
    dir: 'raw',
  })
})

test('没有 cd 的命令压平空白后原样', () => {
  const command = 'curl -s -H "Accept: application/json" http://192.0.2.10:8080/api/users?limit=20'
  assert.deepEqual(taskSummary(bashCall(command), '/work/cases/in_1'), { program: 'curl', label: command })
})

test('非 shell 工具取 path 参数，并折成基准目录下的相对路径', () => {
  const call = event('tool_call', { tool: 'read', raw: { tool_call: { arguments: JSON.stringify({ path: '/work/cases/in_1/raw/fetch.py' }) } } })
  assert.deepEqual(taskSummary(call, '/work/cases/in_1'), { program: 'read', label: 'raw/fetch.py' })
})

test('非 shell 工具取 query 参数', () => {
  const call = event('tool_call', { tool: 'web_search', raw: { tool_call: { arguments: JSON.stringify({ query: 'sm4 ecb pkcs7 python' }) } } })
  assert.deepEqual(taskSummary(call, '/work/cases/in_1'), { program: 'web_search', label: 'sm4 ecb pkcs7 python' })
})

test('参数不是 JSON 时取参数文本首行', () => {
  const call = event('tool_call', { tool: 'bash', raw: { tool_call: { arguments: 'ls -la\nexit' } } })
  assert.deepEqual(taskSummary(call, '/work/cases/in_1'), { program: 'bash', label: 'ls -la' })
})

test('没有参数时跳过「<工具> function」占位，label 为空串', () => {
  assert.deepEqual(taskSummary(event('tool_call', { tool: 'bash', text: 'bash function' }), '/work/cases/in_1'), {
    program: 'bash',
    label: '',
  })
})

test('120 字单行命令的 label 是 101 个字符并以 … 结尾', () => {
  const long = taskSummary(bashCall(`ls -la ${'x'.repeat(113)}`), '/work/cases/in_1')
  assert.equal(long.label.length, 101)
  assert.ok(long.label.endsWith('…'))
})

test('相对路径 cd 前面没有别的 cd 也没有基准目录，dir 照记录的原样', () => {
  assert.deepEqual(taskSummary(bashCall('cd raw && ls')), { program: 'ls', label: 'ls', dir: 'raw' })
})

test('cd 目标等于基准目录没有 dir；基准之外是完整路径', () => {
  assert.deepEqual(taskSummary(bashCall('cd /work/x && ls'), '/work/x'), { program: 'ls', label: 'ls' })
  assert.deepEqual(taskSummary(bashCall('cd /other && ls'), '/work/x'), { program: 'ls', label: 'ls', dir: '/other' })
})

test('taskResultSummary——空、失败、首个非空行压平、60 字截断', () => {
  assert.equal(taskResultSummary(undefined), '')
  assert.equal(taskResultSummary(event('tool_result', { ok: false, text: 'boom' })), '失败')
  assert.equal(taskResultSummary(event('tool_result', { ok: true, text: '  \n a  b \n c' })), 'a b')
  assert.equal(taskResultSummary(event('tool_result', { ok: true, text: `${'y'.repeat(70)}\n第二行` })), `${'y'.repeat(60)}…`)
})

test('taskDuration——1 秒以下没有、一位小数、分秒补零', () => {
  assert.equal(taskDuration(undefined), undefined)
  assert.equal(taskDuration(999), undefined)
  assert.equal(taskDuration(1000), '1.0s')
  assert.equal(taskDuration(12340), '12.3s')
  assert.equal(taskDuration(60000), '1m00s')
  assert.equal(taskDuration(125000), '2m05s')
})

test('formatMs——秒、分（向下取整）、时+分', () => {
  assert.equal(formatMs(0), '0s')
  assert.equal(formatMs(59000), '59s')
  assert.equal(formatMs(60000), '1m')
  assert.equal(formatMs(740000), '12m')
  assert.equal(formatMs(3720000), '1h2m')
})

test('除模型请求外的状态变化进 states，连续相同的只记一条', () => {
  const p = buildProcess([
    event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
    event('status', { at: t('01:00:02.000Z'), state: 'tool_exec' }),
    event('status', { at: t('01:00:03.000Z'), state: 'tool_exec' }),
    event('status', { at: t('01:00:04.000Z'), state: 'compaction' }),
  ], [])
  assert.deepEqual(p.steps[0].states, [
    { state: 'tool_exec', at: t('01:00:02.000Z') },
    { state: 'compaction', at: t('01:00:04.000Z') },
  ])
})

test('buildProcess 不修改传入的事件与事实行', () => {
  // 派生只读输入：桶持有引用，行与事件本身不被改写。
  const events = mainEvents()
  const rows = mainRows()
  const eventsBefore = structuredClone(events)
  const rowsBefore = structuredClone(rows)
  buildProcess(events, rows)
  assert.deepEqual(events, eventsBefore)
  assert.deepEqual(rows, rowsBefore)
})

// ---- 事实锚定与基准目录 ----

/** 返工 1 的夹具：正文发布 token 的 heredoc 脚本调用。 */
const tokenScript = (): Event =>
  bashCall("python3 - <<'PY'\nimport requests\nrequests.post('http://192.0.2.10:8080/bio_auth/token')\nPY")

test('返工 1 · target 表行 1：http 事件优先，写成「方法 + 路径」', () => {
  const http = [event('http', { at: t('01:00:20.000Z'), text: 'POST http://192.0.2.10:8080/health' })]
  assert.deepEqual(taskSummary(tokenScript(), '/work/cases/in_1', http), {
    program: 'python3',
    label: 'python3 脚本',
    lines: 4,
    target: 'POST /health',
  })
})

test('返工 1 · target：http 带查询串时保留查询串', () => {
  const http = [event('http', { text: 'GET http://192.0.2.10:8080/api/me?x=1' })]
  const s = taskSummary(tokenScript(), '/work/cases/in_1', http)
  assert.equal(s.target, 'GET /api/me?x=1')
})

test('返工 1 · target 表行 2：没有 http 事件取正文第一个 URL 字面量（去协议）', () => {
  assert.equal(taskSummary(tokenScript(), '/work/cases/in_1').target, '192.0.2.10:8080/bio_auth/token')
})

test('返工 1 · target 表行 3：没有 URL 时取引号内以 / 开头的路径字面量', () => {
  const call = bashCall("python3 - <<'PY'\nBASE + '/bio_platform/'\nPY")
  assert.equal(taskSummary(call, '/work/cases/in_1').target, '/bio_platform/')
})

test('返工 1 · target 表行 4：正文没有 URL 也没有路径字面量就不设 target', () => {
  const call = bashCall("python3 - <<'PY'\nprint(1 + 1)\nPY")
  const s = taskSummary(call, '/work/cases/in_1')
  assert.equal(s.target, undefined)
  assert.equal(s.lines, 3)
})

test('返工 1 · target 表行 5 + 返工 4：单行位移命令不是脚本，不设 target 也没有行数', () => {
  const call = bashCall('python3 -c "print(1<<2)"')
  const http = [event('http', { text: 'GET http://192.0.2.10:8080/api/me' })]
  const s = taskSummary(call, '/work/cases/in_1', http)
  assert.deepEqual(s, { program: 'python3', label: 'python3 -c "print(1<<2)"' })
})

test('返工 1 · target：http 文本解析不出方法与地址时取事件原文', () => {
  const http = [event('http', { text: '不是请求行' })]
  assert.equal(taskSummary(tokenScript(), '/work/cases/in_1', http).target, '不是请求行')
})

test('返工 1 · target：超过 80 字截断加 …', () => {
  const call = bashCall(`python3 - <<'PY'\nrequests.get('http://192.0.2.10:8080/${'x'.repeat(90)}')\nPY`)
  const s = taskSummary(call, '/work/cases/in_1')
  assert.equal(s.target?.length, 81)
  assert.ok(s.target?.endsWith('…'))
})

test('返工 2 · taskResultSummary 跳过没有实义的行，全都没有时取首个非空行', () => {
  // 分隔线、单个符号跳过；字母或数字少于 2 个的行（如「3」）也算没有实义。
  assert.equal(taskResultSummary(event('tool_result', { ok: true, text: '----\n[x01_root] 200' })), '[x01_root] 200')
  assert.equal(taskResultSummary(event('tool_result', { ok: true, text: '{\n  "a": 1\n}' })), '"a": 1')
  assert.equal(taskResultSummary(event('tool_result', { ok: true, text: 'ok' })), 'ok')
  assert.equal(taskResultSummary(event('tool_result', { ok: true, text: '3' })), '3')
  assert.equal(taskResultSummary(event('tool_result', { ok: true, text: '\n\n' })), '')
})

test('返工 2 · 第 2 轮：汉字等任何文字都算字母，中文首行不被后面的 ASCII 行顶掉', () => {
  // 失败原因：有实义判定只数 [A-Za-z0-9]，纯中文行被当成没有实义，
  // 行里显示的是后面的 JSON/usage 行而不是输出真正的首行。
  assert.equal(taskResultSummary(event('tool_result', { ok: true, text: '证据缺失\n{"code":4001}' })), '证据缺失')
  assert.equal(taskResultSummary(event('tool_result', { ok: true, text: '命令不存在\nusage: ioa send <target>' })), '命令不存在')
  assert.equal(taskResultSummary(event('tool_result', { ok: true, text: '未找到该路径' })), '未找到该路径')
})

test('返工 3 · stepIdeaOf 跳过开头的短引导语行，其余交给 stepIdea', () => {
  assert.equal(
    stepIdeaOf('Key facts:\n- SM4 key: "0123456789abcdef" — used to encrypt the xh parameter'),
    'SM4 key: "0123456789abcdef" — used to encrypt the xh parameter',
  )
  assert.equal(stepIdeaOf('Fetch the profile endpoint and save the body.\nIt needs the static token.'), 'Fetch the profile endpoint and save the body.')
  assert.equal(stepIdeaOf('Result:'), 'Result:')
  // 开头连续的引导语都跳过；超长（>24 字）的冒号行不算引导语。
  assert.equal(stepIdeaOf('Scope:\nPlan:\n先探测 9520 端口'), '先探测 9520 端口')
  assert.equal(stepIdeaOf('这一行超过二十四个字符所以不算引导语尽管它以冒号结尾:\n正文'), '这一行超过二十四个字符所以不算引导语尽管它以冒号结尾:')
})

test('返工 3 · buildProcess 的想法取 stepIdeaOf：思考以引导语开头的步骤跳过它', () => {
  const p = buildProcess([
    event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
    modelMessage('01:00:02.000Z', [
      { reasoning: { text: 'Key facts:\n- SM4 key: "0123456789abcdef" — used to encrypt the xh parameter' } },
    ]),
  ], [])
  assert.equal(p.steps[0].narrative, 'Key facts:\n- SM4 key: "0123456789abcdef" — used to encrypt the xh parameter')
  assert.equal(p.steps[0].idea, 'SM4 key: "0123456789abcdef" — used to encrypt the xh parameter')
})

// ---- 完整命令或参数：解析只放模型一处 ----
// 视图展开区要显示「完整命令或参数」，解析原始负载的函数搬进模型模块导出，
// 视图只负责显示。期望值照字面量，不与实现重算。

test('taskCommand · shell 任务取 command 参数原文全文', () => {
  assert.deepEqual(taskCommand(bashCall('cd /work/cases/in_1 && mkdir -p raw && ls -la')), {
    command: 'cd /work/cases/in_1 && mkdir -p raw && ls -la',
  })
})

test('taskCommand · 非 shell 工具取解析后的参数 JSON（缩进 2 格）', () => {
  const call = event('tool_call', {
    tool: 'read',
    raw: { tool_call: { arguments: JSON.stringify({ path: '/work/cases/in_1/raw/fetch.py', limit: 3 }) } },
  })
  assert.deepEqual(taskCommand(call), { args: JSON.stringify({ path: '/work/cases/in_1/raw/fetch.py', limit: 3 }, null, 2) })
})

test('taskCommand · 参数不是合法 JSON 时用参数原文', () => {
  const call = event('tool_call', { tool: 'bash', raw: { tool_call: { arguments: 'ls -la\nexit' } } })
  assert.deepEqual(taskCommand(call), { args: 'ls -la\nexit' })
})

test('taskCommand · raw 缺失、不是对象或没有参数时都是空对象', () => {
  assert.deepEqual(taskCommand(event('tool_call', { tool: 'bash' })), {})
  assert.deepEqual(taskCommand(event('tool_call', { tool: 'bash', raw: '不是对象' })), {})
  assert.deepEqual(taskCommand(event('tool_call', { tool: 'bash', text: 'bash function', raw: { tool_call: { id: 'c' } } })), {})
})

// ---- 基准目录在运行途中不稳定 ----
// 旧规则取「出现最多的 cd 目标」：日志截到前 36 个任务时最多的恰好是子目录
// …/raw/js，案例目录反而挂上长绝对路径芯片；日志完整后基准又漂回去。新规则：
// 第一个绝对 cd 目标就是基准（运行从哪个目录开始，它就是基准），它覆盖的 cd
// 不到全部两成才退回「出现最多的」。期望值照字面量，不与实现重算。

const cdCall = (id: string, command: string): Event =>
  event('tool_call', {
    at: t('01:00:03.000Z'), tool: 'bash', call_id: id, text: 'bash function',
    raw: { tool_call: { id, name: 'bash', kind: 'function', arguments: JSON.stringify({ command }) } },
  })

const cdResult = (id: string): Event =>
  event('tool_result', { at: t('01:00:04.000Z'), tool: 'bash', call_id: id, ok: true, text: 'ok' })

const cdFixture = (commands: string[]): Event[] => [
  event('status', { at: t('01:00:01.000Z'), state: 'llm_request' }),
  modelMessage('01:00:02.000Z', [{ tool_call: { id: 'x0', name: 'bash' } }]),
  ...commands.map((command, i) => cdCall(`x${i + 1}`, command)),
  ...commands.map((_, i) => cdResult(`x${i + 1}`)),
]

test('第一个绝对 cd 目标就是基准，子目录后来出现得更多也不改', () => {
  // raw/js 出现两次、案例目录一次：旧规则基准会漂到 raw/js，案例目录的 cd
  // 反而挂上绝对路径芯片。新规则基准停在案例目录，raw/js 折成相对标签。
  const p = buildProcess(
    cdFixture([
      'cd /work/cases/in_1 && ls -la',
      "cd /work/cases/in_1/raw/js && python3 - <<'PY'\nprint(1)\nPY",
      "cd /work/cases/in_1/raw/js && python3 - <<'PY'\nprint(2)\nPY",
    ]),
    [],
  )
  const [t1, t2, t3] = p.steps[0].tasks
  assert.deepEqual(t1.summary, { program: 'ls', label: 'ls -la' }, '案例目录的 cd 等于基准，没有目录标签')
  assert.equal(t2.summary.dir, 'raw/js', '基准之下的子目录折成相对标签')
  assert.equal(t3.summary.dir, 'raw/js')
})

test('第一个目标覆盖不足两成，退回出现最多的', () => {
  // 10 个绝对目标里 /elsewhere 只出现 1 次且排在最前：只覆盖一成，说明开头
  // 只是路过别处，基准改用出现最多的案例目录。
  const commands = ['cd /elsewhere && ls']
  for (let i = 0; i < 8; i++) commands.push('cd /work/cases/in_1 && ls')
  commands.push('cd /work/cases/in_1/raw && ls')
  const p = buildProcess(cdFixture(commands), [])
  const tasks = p.steps[0].tasks
  assert.deepEqual(tasks[0].summary, { program: 'ls', label: 'ls', dir: '/elsewhere' }, '基准之外的 cd 是完整路径')
  assert.deepEqual(tasks[1].summary, { program: 'ls', label: 'ls' }, '基准目录的 cd 没有目录标签')
  assert.equal(tasks[9].summary.dir, 'raw', '基准之下的子目录折成相对标签')
})

test('一条绝对 cd 目标都没有，没有基准', () => {
  const p = buildProcess(cdFixture(['cd raw && ls -la', 'ls']), [])
  const [t1, t2] = p.steps[0].tasks
  assert.deepEqual(t1.summary, { program: 'ls', label: 'ls -la', dir: 'raw' }, '相对 cd 照记录的原样')
  assert.deepEqual(t2.summary, { program: 'ls', label: 'ls' })
})

// 想法首句取法（自旧控制台模型模块搬入，行为照旧）：叙述首个非空行为一句
// 引言，剥 markdown 标记、超长截断；大段 markdown 直接怼在行首没法读。
test('stepIdea 取叙述首个非空行为一句引言：剥 markdown 标记、超长截断', () => {
  assert.equal(stepIdea('### 探测网段存活\n先确认哪些主机在线'), '探测网段存活')
  assert.equal(stepIdea('  \n > 引用行\n正文'), '引用行')
  assert.equal(stepIdea('x'.repeat(90)), `${'x'.repeat(80)}…`)
  assert.equal(stepIdea(''), '')
  assert.equal(stepIdea('   \n \n'), '')
})

// ---- 摘要折叠流的按键替换（4z，2026-12-16 评审⑧⑨） ------------------------
//
// 失败场景：执行中的 tool_call 现在先出一帧 pending（不带 ok，前端读「进行中」），
// 结果帧、结算的「未返回」帧和断线重连重发的同一帧都带同一 call_id——前端按
// call_id 替换前帧，绝不叠层、工具计数不翻倍。这里锁 buildSummaryProcess 的
// 替换语义；stream.ts 的传输层 append 同样按 call_id 替换（同一条注释）。

import { buildSummaryProcess } from '../src/console/process.ts'

const summaryFrame = (line: number, callID: string, over: Record<string, unknown> = {}): any => ({
  kind: 'tool_summary',
  tool: 'shell',
  call_id: callID,
  arguments: 'cmd',
  call_line: 3,
  line,
  ...over,
})

test('摘要流：结果帧按 call_id 替换执行中的 pending 帧，不叠层', () => {
  const frames = [
    summaryFrame(3, 'c1'), // 执行中：pending，无 ok
    summaryFrame(9, 'c1', { ok: false, duration_ms: 4200, line: 9 }), // 结果到达
  ]
  const p = buildSummaryProcess(frames)
  const tools = p.items.filter((i: any) => i.kind === 'tool')
  assert.equal(tools.length, 1, '同一 call 的 pending 与结果折成一行')
  assert.equal(tools[0].ok, false, '替换后带结果帧的成败')
  assert.equal(tools[0].durationMs, 4200)
  assert.equal(tools[0].to, 9, '行号取结果帧（原文展开的锚点）')
  assert.equal(p.totals.tools, 1, '工具计数不翻倍')
  assert.equal(p.totals.failedTools, 1)
})

test('摘要流：结算「未返回」替换 pending，且重连重发的同帧只留一份', () => {
  const frames = [
    summaryFrame(3, 'c9'),
    summaryFrame(5, 'c9', { result_missing: true, line: 5 }), // 结算补的「未返回」
    summaryFrame(6, 'c9', { result_missing: true, line: 6 }), // 重连重发：新派生 id
  ]
  const p = buildSummaryProcess(frames)
  const tools = p.items.filter((i: any) => i.kind === 'tool')
  assert.equal(tools.length, 1, '重发按 call_id 替换，不叠层')
  assert.equal(tools[0].resultMissing, true, '终帧是「未返回」')
  assert.equal(p.totals.tools, 1)
})

test('摘要流：不同 call 各占一行，无 call_id 的帧照旧追加', () => {
  const frames = [
    summaryFrame(3, 'c1'),
    summaryFrame(4, 'c2'),
    summaryFrame(7, '', { ok: true, call_line: undefined }),
  ]
  const p = buildSummaryProcess(frames)
  assert.equal(p.items.filter((i: any) => i.kind === 'tool').length, 3, '不同 call 不互相替换')
})
