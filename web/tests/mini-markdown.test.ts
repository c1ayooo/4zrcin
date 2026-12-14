// MiniMarkdown 的行内解析：粗体与行内代码。
//
// 测试缝（已确认）：组件与导出的行内纯函数的公共接口——传入 markdown 文本，
// 断言渲染树里的元素种类、类名与文本顺序（react-test-renderer，无 DOM）。
// 成对且非空的 **与反引号才成元素；不成对、空标记、代码片段内容一律字面。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestInstance, type ReactTestRenderer } from 'react-test-renderer'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let MiniMarkdown: React.ComponentType<{ text: string; onLink?: (href: string) => void }>
let renderer: ReactTestRenderer | undefined

before(async () => {
  server = await createTestServer({
    configFile: false,
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [react()],
    esbuild: false,
    resolve: {
      alias: [{ find: '@', replacement: fileURLToPath(new URL('../src', import.meta.url)) }],
      dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
    },
  })
  ;({ MiniMarkdown } = await server.ssrLoadModule('/src/components/MiniMarkdown.tsx'))
})

afterEach(async () => {
  await act(async () => {
    renderer?.unmount()
    renderer = undefined
  })
})
after(async () => {
  await server?.close()
})

const render = async (text: string, onLink?: (href: string) => void): Promise<ReactTestInstance | null> => {
  await act(async () => {
    renderer = create(React.createElement(MiniMarkdown, onLink ? { text, onLink } : { text }))
  })
  return renderer!.toJSON()
}

// 深度优先收集整棵渲染树里的所有文字（元素内外都算），用于断言字面输出。
const flattenText = (node: ReactTestInstance | null): string => {
  if (!node) return ''
  if (Array.isArray(node)) return node.map(flattenText).join('')
  if (typeof node === 'string' || typeof node === 'number') return String(node)
  const children = (node as ReactTestInstance).children
  return Array.isArray(children) ? children.map((c) => flattenText(c as ReactTestInstance)).join('') : ''
}

// 收集树里某种标签的全部元素（含嵌套），按出现顺序。
const collect = (node: ReactTestInstance | null, type: string, acc: ReactTestInstance[] = []): ReactTestInstance[] => {
  if (!node) return acc
  if (Array.isArray(node)) {
    node.forEach((n) => collect(n as ReactTestInstance, type, acc))
    return acc
  }
  if (typeof node === 'object' && (node as ReactTestInstance).type === type) acc.push(node as ReactTestInstance)
  const children = (node as ReactTestInstance).children
  if (Array.isArray(children)) children.forEach((c) => collect(c as ReactTestInstance, type, acc))
  return acc
}

test('粗体与代码各自成元素，前后文字完整', async () => {
  const bold = await render('结论 **成立**，与账本一致。')
  const strongs = collect(bold, 'strong')
  assert.equal(strongs.length, 1)
  assert.equal(strongs[0].props.className, 'font-semibold')
  assert.equal(flattenText(strongs[0]), '成立')
  const p = collect(bold, 'p')[0]
  assert.deepEqual(
    p.children.map((c) => (typeof c === 'string' ? c : `?${(c as ReactTestInstance).type}?`)),
    ['结论 ', '?strong?', '，与账本一致。'],
  )

  const code = await render('密钥取自 `getToken` 返回值。')
  const codes = collect(code, 'code')
  assert.equal(codes.length, 1)
  assert.equal(codes[0].props.className, 'rounded bg-surface-2 px-1 font-mono text-caption')
  assert.equal(flattenText(codes[0]), 'getToken')
  const cp = collect(code, 'p')[0]
  assert.deepEqual(
    cp.children.map((c) => (typeof c === 'string' ? c : `?${(c as ReactTestInstance).type}?`)),
    ['密钥取自 ', '?code?', ' 返回值。'],
  )
})

test('一段里粗体与代码混排，顺序不乱', async () => {
  const tree = await render('结论 **成立**，依据 `getToken` 与 `sign(v)` 判定。')
  const p = collect(tree, 'p')[0]
  assert.deepEqual(
    p.children.map((c) => (typeof c === 'string' ? c : `?${(c as ReactTestInstance).type}?`)),
    ['结论 ', '?strong?', '，依据 ', '?code?', ' 与 ', '?code?', ' 判定。'],
  )
  const strongs = collect(p, 'strong')
  const codes = collect(p, 'code')
  assert.equal(flattenText(strongs[0]), '成立')
  assert.deepEqual(codes.map((c) => flattenText(c)), ['getToken', 'sign(v)'])
})

test('代码片段里的内容是字面量', async () => {
  const tree = await render('模式 `**x**` 保持原样。')
  const p = collect(tree, 'p')[0]
  assert.deepEqual(
    p.children.map((c) => (typeof c === 'string' ? c : `?${(c as ReactTestInstance).type}?`)),
    ['模式 ', '?code?', ' 保持原样。'],
  )
  assert.equal(collect(tree, 'strong').length, 0)
  assert.equal(flattenText(collect(tree, 'code')[0]), '**x**')
})

test('不成对的标记、空标记原样显示', async () => {
  // 空标记用句内形式：整行只有 **** 时块级按分隔线解析，到不了行内这一层。
  for (const literal of ['单独的 ** 星号', '单个 ` 反引号', '**只有开头没有结尾', '后缀 **', '句中 **** 空粗体', '句中 `` 空代码']) {
    const tree = await render(literal)
    assert.equal(collect(tree, 'strong').length, 0, literal)
    assert.equal(collect(tree, 'code').length, 0, literal)
    assert.equal(flattenText(tree), literal, literal)
  }
})

test('围栏代码块里的标记原样', async () => {
  const tree = await render('```\n**粗体** 与 `code` 都不解析\n```')
  assert.equal(collect(tree, 'strong').length, 0)
  assert.equal(collect(tree, 'code').length, 0)
  const pre = collect(tree, 'pre')[0]
  assert.equal(flattenText(pre), '**粗体** 与 `code` 都不解析')
})

test('标题、列表项、引用行里同样生效', async () => {
  const tree = await render(
    '# 结论 **要点**\n\n- 列表项 **粗** 与 `arg`\n\n1. 有序项 **序** 与 `key`\n\n> 引用 **注** 与 `x`',
  )

  const heading = collect(tree, 'div').find((n) => n.props.role === 'heading')
  assert.equal(collect(heading, 'strong').length, 1)
  assert.equal(flattenText(collect(heading, 'strong')[0]), '要点')

  // ol 与 ul 是两个独立的调用点，都要解析（ol 分支回退时这条会失败）。
  const ol = collect(tree, 'ol')[0]
  assert.equal(collect(ol, 'strong').length, 1)
  assert.equal(collect(ol, 'code').length, 1)
  assert.equal(flattenText(collect(ol, 'strong')[0]), '序')
  assert.equal(flattenText(collect(ol, 'code')[0]), 'key')

  const li = collect(tree, 'li')[0]
  assert.equal(collect(li, 'strong').length, 1)
  assert.equal(collect(li, 'code').length, 1)
  assert.equal(flattenText(collect(li, 'strong')[0]), '粗')
  assert.equal(flattenText(collect(li, 'code')[0]), 'arg')

  const quoteP = collect(tree, 'blockquote')[0]
  assert.equal(collect(quoteP, 'strong').length, 1)
  assert.equal(collect(quoteP, 'code').length, 1)
})

test('分隔线与无序列表的识别不变', async () => {
  const hr = await render('***')
  assert.equal(collect(hr, 'hr').length, 1)
  assert.equal(collect(hr, 'p').length, 0)
  assert.equal(collect(hr, 'li').length, 0)

  const list = await render('* 项目 **粗**')
  assert.equal(collect(list, 'ul').length, 1)
  assert.equal(collect(list, 'li').length, 1)
  assert.equal(flattenText(collect(list, 'li')[0]), '项目 粗')
  assert.equal(collect(list, 'strong')[0].props.className, 'font-semibold')
})

// ---- 报告预览需要的两个能力：围栏代码块的语言标注、行内链接 ----

test('围栏代码块的语言成为标注，不出现在代码正文里', async () => {
  const tree = await render('```http\nGET /x HTTP/1.1\nHost: a.b\n```')
  const pre = collect(tree, 'pre')
  assert.equal(pre.length, 1)
  assert.equal(flattenText(pre[0]), 'GET /x HTTP/1.1\nHost: a.b', '语言行不进代码正文')
  // 标注是代码块容器里的一个小字节点。
  const labels = collect(tree, 'span').filter((n) => flattenText(n) === 'http')
  assert.equal(labels.length, 1, `语言 http 作为标注出现一次，得到 ${labels.length}`)

  const bare = await render('```\nplain block\n```')
  assert.equal(collect(bare, 'pre').length, 1)
  assert.equal(collect(bare, 'span').length, 0, '无语言的块没有标注')
})

test('安全的 http 链接渲染为锚点，报告相对路径交给 onLink，危险协议保持字面', async () => {
  // 没有 onLink：http(s) 成锚；相对路径不是渲染目标，保持原样字面（现状行为）。
  const plain = await render('见 [文档](https://example.test/a) 与 [抓包](evidence/e_1.txt)。')
  const anchors = collect(plain, 'a')
  assert.equal(anchors.length, 1, '只有 http 链接成锚')
  assert.equal(anchors[0].props.href, 'https://example.test/a')
  assert.equal(anchors[0].props.target, '_blank')
  assert.ok(flattenText(plain).includes('[抓包](evidence/e_1.txt)'), '相对路径在无解析者时保持字面')

  // 有 onLink（报告预览）：相对路径渲染为入口按钮，回调拿到原路径。
  const seen: string[] = []
  const wired = await render('依据 [抓包](evidence/e_1.txt) 与 [文档](https://example.test/a)。', (href) => seen.push(href))
  const buttons = collect(wired, 'button')
  assert.equal(buttons.length, 1, '相对路径是入口按钮')
  assert.equal(flattenText(buttons[0]), '抓包')
  await act(async () => { buttons[0].props.onClick() })
  assert.deepEqual(seen, ['evidence/e_1.txt'], '回调拿到原始相对路径')
  assert.equal(collect(wired, 'a').length, 1, 'http 链接仍是锚点')

  // 危险协议两种模式都不成元素。
  for (const withLink of [undefined, (h: string) => seen.push(h)] as (((h: string) => void) | undefined)[]) {
    const evil = await render('[点我](javascript:alert(1))', withLink)
    assert.equal(collect(evil, 'a').length, 0, 'javascript: 不成锚')
    assert.equal(collect(evil, 'button').length, 0, 'javascript: 不交给 onLink')
    assert.ok(flattenText(evil).includes('[点我](javascript:alert(1))'), '危险协议保持字面')
  }
})

test('管道表格渲染为 table，单元格里的行内标记照常生效', async () => {
  // 失败模式：助手用 `| 端口 | Host | 结果 |` 汇报时，整张表被当段落逐行
  // 显示，操作员看到的是原始管道符。表头、分隔行与数据行必须一起消费，
  // 不能把表体再当段落渲染。
  const tree = await render(
    '| **端口** | Host | 结果 |\n| --- | --- | --- |\n| `80` | kf.example | 301 |\n| 443 | kf.example | 403 |',
  )
  assert.equal(collect(tree, 'table').length, 1)
  assert.equal(collect(tree, 'thead').length, 1)
  assert.equal(collect(tree, 'tbody').length, 1)
  assert.equal(collect(tree, 'tr').length, 3, '表头一行 + 两行数据')
  assert.deepEqual(collect(tree, 'th').map(flattenText), ['端口', 'Host', '结果'])
  assert.deepEqual(
    collect(tree, 'td').map(flattenText),
    ['80', 'kf.example', '301', '443', 'kf.example', '403'],
  )
  assert.equal(collect(tree, 'strong').length, 1)
  assert.equal(collect(tree, 'code').length, 1)
  assert.ok(!flattenText(tree).includes('|'), '表格的管道符不残留为字面文本')
  assert.equal(collect(tree, 'p').length, 0, '表格行不再落进段落')
})

test('只有表头、分隔行列数不一致时不误判为表格', async () => {
  const headerOnly = await render('| 端口 | Host | 结果 |')
  assert.equal(collect(headerOnly, 'table').length, 0)
  assert.deepEqual(collect(headerOnly, 'p').map(flattenText), ['| 端口 | Host | 结果 |'])

  const mismatch = await render('| 端口 | Host |\n| --- | --- | --- |')
  assert.equal(collect(mismatch, 'table').length, 0)
  assert.equal(collect(mismatch, 'hr').length, 0)

  const separatorOnly = await render('|----|----|----|')
  assert.equal(collect(separatorOnly, 'table').length, 0)
  assert.equal(collect(separatorOnly, 'hr').length, 0)
  assert.deepEqual(collect(separatorOnly, 'p').map(flattenText), ['|----|----|----|'])
})

test('围栏代码里的表格语法保持代码原文', async () => {
  const tree = await render('```\n| a | b |\n| --- | --- |\n```')
  assert.equal(collect(tree, 'table').length, 0)
  assert.equal(flattenText(collect(tree, 'pre')[0]), '| a | b |\n| --- | --- |')
})
