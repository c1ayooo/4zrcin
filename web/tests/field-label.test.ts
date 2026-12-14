// Field 的 label 必须靠 id 关联控件，不能靠包裹。
//
// 回归：`Field` 只把「唯一子节点」当控件，而 NewProjectDialog 的每个字段
// 还带一个手写的错误行（第二个子节点），于是 isValidElement(children) 为假：
// label 没有 for、输入框没有 id，点击文字不聚焦，读屏器也拿不到名字。
// 这条测试直接渲染真实 Field（不走弹窗里的 stub），断言三种子节点形态都
// 建立了关联：单一控件、控件 + 错误行、控件自带 id 与 aria-describedby。
import { before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'

let Field: typeof import('../packages/ui/src/field.tsx').Field

before(async () => {
  const server = await createTestServer({
    configFile: false,
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [react()],
    esbuild: false,
    resolve: {
      alias: [
        { find: '@cyber/theme', replacement: fileURLToPath(new URL('../packages/theme/src/index.ts', import.meta.url)) },
      ],
      dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
    },
  })
  try {
    Field = (await server.ssrLoadModule('/packages/ui/src/field.tsx')).Field
  } finally {
    await server.close()
  }
})

/** 取第一个 `<name ...>` 开标签，再取其中的属性值。 */
const tag = (html: string, name: string) => html.match(new RegExp(`<${name}\\b[^>]*>`))?.[0] ?? ''
const attr = (element: string, name: string) => element.match(new RegExp(`${name}="([^"]*)"`))?.[1]

test('a single control gets the label id', () => {
  const html = renderToStaticMarkup(
    React.createElement(Field, { label: '项目名称（必填）' }, React.createElement('input', { defaultValue: '' })),
  )
  const forId = attr(tag(html, 'label'), 'for')
  assert.ok(forId, 'the label must point at the control')
  assert.equal(attr(tag(html, 'input'), 'id'), forId)
})

test('a control followed by a hand-written error line is still the labelled control', () => {
  // NewProjectDialog 的真实形态：控件 + 条件错误行是 Field 的两个子节点。
  const html = renderToStaticMarkup(
    React.createElement(
      Field,
      { label: '起点（必填）', hint: '会原样交给commander与executor' },
      React.createElement('textarea', { defaultValue: '评估 example.com 的外网门户' }),
      React.createElement('span', { id: 'new-project-start-error' }, '起点不能为空'),
    ),
  )
  const label = tag(html, 'label')
  const textarea = tag(html, 'textarea')
  const forId = attr(label, 'for')
  assert.ok(forId, 'a second child must not hide the control')
  assert.equal(attr(textarea, 'id'), forId)
  // 名字只来自 label：控件的值不进入 label 文本。
  assert.doesNotMatch(label, /评估 example\.com/)
  // 提示作为描述被读出，而不是拼进名字。
  const describedBy = attr(textarea, 'aria-describedby') ?? ''
  assert.ok(describedBy, 'hint must be announced as a description')
  assert.match(html, new RegExp(`<span id="${describedBy}"[^>]*>会原样交给commander与executor`))
})

test('an explicit id and aria-describedby are kept and merged', () => {
  const html = renderToStaticMarkup(
    React.createElement(
      Field,
      { label: '输出上限', hint: '留空跟随网关' },
      React.createElement('input', { id: 'max-tokens', 'aria-describedby': 'token-unit' }),
    ),
  )
  assert.equal(attr(tag(html, 'label'), 'for'), 'max-tokens')
  const describedBy = attr(tag(html, 'input'), 'aria-describedby') ?? ''
  assert.match(describedBy, /^token-unit /, 'the control keeps its own description first')
  assert.match(html, new RegExp(`<span id="${describedBy.split(' ')[1]}"[^>]*>留空跟随网关`))
})
