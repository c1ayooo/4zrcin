// 页头契约：全站一个高度，两种非法状态无法表达。
//
// 曾经每个页面的页头高度随内容走：带副标题的页 80px、副标题折行的页 99px、
// GraphPanel 用 headerClassName 压到 45px、骨架屏又是第三种 padding —— 切页时
// 横幅每次都跳。现在高度只有一个来源 `pageHeaderMinHeight`
// （control-sm 行 + 上下 14px 内边距 + 1px 边线 = calc(var(--zrcin-control-sm,32px)+29px)），
// `Page` 与 `PageSkeleton` 共用；`Page` 不再接受 `subtitle` / `headerClassName`，
// 「页头带副标题」和「单独压矮某个页头」这两种状态在类型与源码层面都无法表达。
//
// 双保险：源码契约（prop 名不许再出现，calc 不许被重抄）+ 真实渲染（页面与
// 骨架屏的页头落在同一个高度类上）。jsdom 不在测试栈里，渲染用
// react-test-renderer（同 motion-skeleton / fa1-shell-a11y）。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

const FLOOR = 'min-h-[calc(var(--zrcin-control-sm,32px)+29px)]'

interface Node {
  type: string
  props: Record<string, unknown>
  children: (Node | string)[] | null
}

let server: Awaited<ReturnType<typeof createTestServer>>
let renderer: ReactTestRenderer | undefined
let Page: any, PageSkeleton: any
const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  Page = (await server.ssrLoadModule('/src/components/Page.tsx')).Page
  PageSkeleton = (await server.ssrLoadModule('/src/components/PageSkeleton.tsx')).PageSkeleton
  // useScrollMemory reads window.location and attaches listeners; <Page> mounts
  // it unconditionally, so the render contract needs the same mock fa1 uses.
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      location: { pathname: '/g/', search: '', hash: '' },
      addEventListener() {},
      removeEventListener() {},
      setInterval,
      clearInterval,
    },
  })
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
})

after(async () => {
  if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  await server?.close()
})

function hasClass(node: Node, token: string): boolean {
  const className = node.props.className
  return typeof className === 'string' && className.split(/\s+/).includes(token)
}

function walk(node: Node | string, visit: (node: Node) => void) {
  if (typeof node === 'string') return
  visit(node)
  for (const child of node.children ?? []) walk(child, visit)
}

function findHeader(root: Node): Node | undefined {
  let found: Node | undefined
  walk(root, (node) => {
    if (!found && hasClass(node, 'zrcin-page-header')) found = node
  })
  return found
}

async function readSource(relative: string): Promise<string> {
  return readFile(fileURLToPath(new URL(relative, import.meta.url)), 'utf8')
}

test('Page cannot express a subtitle or a squashed header', async () => {
  const source = await readSource('../src/components/Page.tsx')
  // The props themselves are the forbidden state: if either name survives
  // anywhere in this file (type, render, even a comment), the state is
  // expressible again and the header can start drifting per page.
  assert.equal(source.includes('subtitle'), false, '<Page> must not accept a subtitle prop')
  assert.equal(source.includes('headerClassName'), false, '<Page> must not accept a headerClassName prop')
})

test('the header height has one source, consumed by Page, PageSkeleton and Boot', async () => {
  const page = await readSource('../src/components/Page.tsx')
  const skeleton = await readSource('../src/components/PageSkeleton.tsx')
  const app = await readSource('../src/App.tsx')
  assert.ok(
    page.includes(`export const pageHeaderMinHeight = '${FLOOR}'`),
    'the floor is exported from Page.tsx as the single source',
  )
  // Consumers import the constant; none of them restates the calc, so the
  // height can only change in one place.
  for (const [name, source] of [['PageSkeleton.tsx', skeleton], ['App.tsx', app]] as const) {
    assert.ok(source.includes('pageHeaderMinHeight'), `${name} consumes the shared constant`)
    assert.equal(source.includes('min-h-[calc('), false, `${name} must not restate the height calc`)
  }
})

test('a rendered page and its skeleton land on the same header height class', async () => {
  await act(async () => {
    renderer = create(React.createElement(Page, { title: '态势' }, '正文'))
  })
  const pageHeader = findHeader(renderer!.toJSON() as unknown as Node)
  assert.ok(pageHeader, 'the page renders the zrcin-page-header banner')
  assert.ok(hasClass(pageHeader, FLOOR), 'the real header sits on the shared floor')
  assert.ok(hasClass(pageHeader, 'py-3.5'), 'the real header keeps the 14px paddings the floor assumes')

  await act(async () => {
    renderer?.unmount()
    renderer = create(React.createElement(PageSkeleton))
  })
  const skeletonHeader = findHeader(renderer!.toJSON() as unknown as Node)
  assert.ok(skeletonHeader, 'the skeleton renders the zrcin-page-header banner')
  assert.ok(hasClass(skeletonHeader, FLOOR), 'the skeleton header sits on the same floor, so switching never moves the banner')
})
