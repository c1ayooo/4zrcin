// 旁路提问的前端契约（docs/04「旁路提问」）。
// 组件测试：SideQuestionSheet 的问答列表、剩余次数、预算为 0 禁用输入、
// 提交的请求体；源码级：头部条按钮只挂在执行会话分支、页头显示剩余次数。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'

// Sheet 走 Radix portal，react-test-renderer 渲染不出子树：@cyber/ui 换成
// 无 portal 的平面 stub（fa1-dialog-a11y.test.ts 同一做法）。
const uiStub = {
  name: 'stub-cyber-ui-side-question',
  enforce: 'pre' as const,
  resolveId(id: string) { return id === '@cyber/ui' ? '\0stub-cyber-ui-side-question' : null },
  load(id: string) {
    if (id !== '\0stub-cyber-ui-side-question') return null
    return [
      "import React from 'react'",
      "export const Sheet = ({ open, children }) => open ? React.createElement('div', { role: 'dialog' }, children) : null",
      "export const SheetContent = ({ children, ...props }) => React.createElement('div', props, children)",
      "export const SheetHeader = ({ children, ...props }) => React.createElement('div', props, children)",
      "export const Button = ({ children, disabled, loading, ...props }) => React.createElement('button', { disabled: disabled || loading, ...props }, children)",
      "export const Input = React.forwardRef((props, ref) => React.createElement('input', { ...props, ref }))",
    ].join('\n')
  },
}

let server: Awaited<ReturnType<typeof createTestServer>>
let SideQuestionSheet: React.ComponentType<any>
let renderer: ReactTestRenderer | undefined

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
  SideQuestionSheet = (await server.ssrLoadModule('/src/console/SideQuestionSheet.tsx')).SideQuestionSheet
})

after(async () => {
  await server?.close()
})

afterEach(async () => {
  await act(async () => {
    renderer?.unmount()
    renderer = undefined
  })
  delete (globalThis as { fetch?: unknown }).fetch
  delete (globalThis as { window?: unknown }).window
})

interface RecordedFetch {
  url: string
  method: string
  body: string
}

interface FetchRoute {
  match: string
  method?: string
  status?: number
  body: unknown
}

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  })
}

/** Routes the api layer's fetch calls; returns the recorded requests. */
function stubFetch(routes: FetchRoute[]): RecordedFetch[] {
  // api.ts reads window.location.pathname for the project base; the SSR run
  // has no window, so a minimal one stands in (no project → relative URLs).
  ;(globalThis as { window?: unknown }).window = { location: { pathname: '/', search: '' } }
  const calls: RecordedFetch[] = []
  ;(globalThis as { fetch: unknown }).fetch = (async (url: string | URL, init?: RequestInit) => {
    const urlText = String(url)
    const method = (init?.method ?? 'GET').toUpperCase()
    calls.push({ url: urlText, method, body: typeof init?.body === 'string' ? init.body : '' })
    for (const route of routes) {
      if (urlText.includes(route.match) && (route.method ?? 'GET').toUpperCase() === method) {
        return jsonResponse(route.status ?? 200, route.body)
      }
    }
    return jsonResponse(200, {})
  }) as typeof fetch
  return calls
}

async function openSheet(props: Record<string, unknown>): Promise<void> {
  await act(async () => {
    renderer = create(React.createElement(SideQuestionSheet, { open: true, onOpenChange: () => {}, ...props }))
  })
  // Flush the records fetch the open effect starts.
  await act(async () => {})
}

function byLabel(label: string): any {
  return renderer!.root.findAll((node) => node.props?.['aria-label'] === label)[0]
}

test('问答列表渲染，剩余次数进头部', async () => {
  stubFetch([
    {
      match: '/side-questions',
      body: { items: [{ version: 1, at: '', question: '入口在哪', answer: '先试登录页', omitted_tool_results: 0, input_tokens: 1, output_tokens: 1, total_tokens: 2 }], remaining: 7, quota: 10 },
    },
  ])
  await openSheet({ sessionID: 'sess-1', remaining: 7 })
  const html = JSON.stringify(renderer!.toJSON())
  assert.ok(html.includes('入口在哪'), 'question row missing')
  assert.ok(html.includes('先试登录页'), 'answer row missing')
  assert.ok(html.includes('剩余'), 'remaining label missing')
  assert.ok(html.includes('7'), 'remaining number missing')
})

test('预算为 0 时输入与发送都禁用', async () => {
  stubFetch([{ match: '/side-questions', body: { items: [], remaining: 0, quota: 10 } }])
  await openSheet({ sessionID: 'sess-1', remaining: 0 })
  const input = byLabel('旁路提问输入')
  assert.equal(input.props.disabled, true, 'input not disabled at 0 remaining')
  const send = byLabel('发送旁路提问')
  assert.equal(send.props.disabled, true, 'send button not disabled at 0 remaining')
})

test('提交调用带问题的请求体，回答进列表，剩余次数回调', async () => {
  const calls = stubFetch([
    { match: '/side-questions', method: 'GET', body: { items: [], remaining: 2, quota: 10 } },
    {
      match: '/side-question',
      method: 'POST',
      body: {
        record: { version: 3, at: '2026-12-09T00:00:00Z', question: '现在进展如何', answer: '先试登录页', omitted_tool_results: 0, input_tokens: 5, output_tokens: 2, total_tokens: 7 },
        text: '先试登录页', omitted_tool_results: 0, input_tokens: 5, output_tokens: 2, total_tokens: 7, remaining: 1,
      },
    },
  ])
  const seenRemaining: number[] = []
  await openSheet({ sessionID: 'sess-1', remaining: 2, onAnswered: (remaining: number) => seenRemaining.push(remaining) })
  await act(async () => {
    byLabel('旁路提问输入').props.onChange({ target: { value: '现在进展如何' } })
  })
  await act(async () => {
    byLabel('发送旁路提问').props.onClick()
  })
  // Flush the submit promise chain.
  await act(async () => {})
  const posted = calls.find((call) => call.method === 'POST' && call.url.includes('/side-question'))
  assert.ok(posted, 'no POST side-question call')
  assert.deepEqual(JSON.parse(posted.body), { question: '现在进展如何' })
  const html = JSON.stringify(renderer!.toJSON())
  assert.ok(html.includes('先试登录页'), 'answer did not join the list')
  assert.deepEqual(seenRemaining, [1], 'remaining callback not fired')
  // U6：追加进列表的是服务端落盘的那条记录——旧记录的 question 是预灌的
  // '入口在哪'，新记录的问题 '现在进展如何' 由服务端返回的 record 提供；
  // version 不在渲染树里，但 record 的 at（服务器时间戳）会随记录原样进
  // key——这里锁「两问都在列表」与「POST 只发了一次」。
  // U6：追加进列表的是服务端落盘的那条记录——初始列表为空，所以列表里出现
  // 的问题文本就是服务端 record 的 question（含服务器 version/at），不再由
  // 前端用「最后一条 + 1」推算 version。
  const afterAppend = JSON.stringify(renderer!.toJSON())
  assert.ok(afterAppend.includes('现在进展如何'), '服务端记录追加进列表')
  assert.equal(calls.filter((c) => c.method === 'POST').length, 1, 'no duplicate submits')
})

// 413（引擎上下文超预算）不是次数耗尽：显示错误、输入保留、输入框不禁用、
// 剩余次数不动——前端据状态码区分 429 与 413。
test('413 显示错误并保留输入，不禁用、不动剩余次数', async () => {
  const calls = stubFetch([
    { match: '/side-questions', method: 'GET', body: { items: [], remaining: 2, quota: 10 } },
    { match: '/side-question', method: 'POST', status: 413, body: { error: '旁路上下文压缩后仍超过模型预算，请缩小问题范围' } },
  ])
  await openSheet({ sessionID: 'sess-1', remaining: 2 })
  await act(async () => {
    byLabel('旁路提问输入').props.onChange({ target: { value: '很宽的问题' } })
  })
  await act(async () => {
    byLabel('发送旁路提问').props.onClick()
  })
  await act(async () => {})
  const html = JSON.stringify(renderer!.toJSON())
  assert.ok(html.includes('旁路上下文压缩后仍超过模型预算'), 'the engine reason is not shown')
  const input = byLabel('旁路提问输入')
  assert.equal(input.props.disabled, false, 'input disabled on 413')
  assert.equal(input.props.value, '很宽的问题', 'input text was cleared on 413')
  assert.ok(html.includes('剩余'), 'remaining still rendered')
  assert.ok(html.includes('2'), 'remaining value changed on 413')
  assert.ok(calls.some((call) => call.method === 'POST'), 'no POST issued')
})

test('头部条按钮只在执行会话分支，剩余次数在页头显示', () => {
  const source = readFileSync(fileURLToPath(new URL('../src/console/ConsoleView.tsx', import.meta.url)), 'utf8')
  const at = source.indexOf('aria-label="旁路提问"')
  assert.ok(at > 0, 'header button missing')
  // The button block sits inside the execution-session conditional: its guard
  // names `selected.kind === 'exec'` in the same JSX expression.
  const block = source.slice(Math.max(0, at - 400), at)
  assert.ok(block.includes("selected.kind === 'exec'"), 'button is not gated on the execution session')
  assert.ok(source.includes('旁路剩余'), 'page-header remaining count missing')
  assert.ok(source.includes('MessageCircleQuestion'), 'header button has no icon')
})
