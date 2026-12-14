// 页头契约：全站一个高度，且 ≥1024px 永远一行。非法状态无法表达：
//
// 曾经每个页面的页头高度随内容走：带副标题的页 80px、副标题折行的页 99px、
// GraphPanel 用 headerClassName 压到 45px、骨架屏又是第三种 padding —— 切页时
// 横幅每次都跳。现在高度只有一个来源 `pageHeaderMinHeight`
// （control-sm 行 + 上下 14px 内边距 + 1px 余量 = calc(var(--zrcin-control-sm,32px)+29px)），
// `Page` 与 `PageSkeleton` 共用；`Page` 不再接受 `subtitle` / `headerClassName`，
// 「页头带副标题」和「单独压矮某个页头」这两种状态在类型与源码层面都无法表达。
//
// 2026-12 起页头在桌面布局（≥1024px，带左 rail）下永远一行：header 从 lg 起
// flex-nowrap，让位顺序写进结构——meta 整行 xl 以下隐藏、账本计数 xl 以下折进
// 下拉（BoardCounters 自己折）、项目名与宽徽章截断（全文在 title），标题与
// 按钮永不缩。1024px 以下的移动布局（顶栏 + 抽屉）仍允许换行。
//
// 双保险：源码契约（prop 名不许再出现、calc 不许被重抄、让位类不许被删）+
// 真实渲染（页面与骨架屏的页头落在同一个高度类上）。jsdom 不在测试栈里，渲染用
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
let Page: any, PageSkeleton: any, BoardCounters: any
const originalWindow = Object.getOwnPropertyDescriptor(globalThis, 'window')
const originalDocument = Object.getOwnPropertyDescriptor(globalThis, 'document')

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  Page = (await server.ssrLoadModule('/src/components/Page.tsx')).Page
  PageSkeleton = (await server.ssrLoadModule('/src/components/PageSkeleton.tsx')).PageSkeleton
  BoardCounters = (await server.ssrLoadModule('/src/components/BoardCounters.tsx')).BoardCounters
  // useScrollMemory reads window.location and attaches listeners; <Page> mounts
  // it unconditionally, so the render contract needs the same mock fa1 uses.
  // BoardCounters 的下拉壳在挂载时往 document 挂监听，同样给一个哑实现。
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
  Object.defineProperty(globalThis, 'document', {
    configurable: true,
    value: { addEventListener() {}, removeEventListener() {} },
  })
})

afterEach(async () => {
  await act(async () => { renderer?.unmount(); renderer = undefined })
})

after(async () => {
  if (originalWindow) Object.defineProperty(globalThis, 'window', originalWindow)
  else Reflect.deleteProperty(globalThis, 'window')
  if (originalDocument) Object.defineProperty(globalThis, 'document', originalDocument)
  else Reflect.deleteProperty(globalThis, 'document')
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

function findByTestId(root: Node, testID: string): Node | undefined {
  let found: Node | undefined
  walk(root, (node) => {
    if (!found && node.props['data-testid'] === testID) found = node
  })
  return found
}

function textOf(node: Node | string): string {
  if (typeof node === 'string') return node
  return (node.children ?? []).map(textOf).join('')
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

test('the header and the cards share the one edge the shell supplies', async () => {
  // 失败原因：页头曾自己带一套 mx（14/24/32/40），内容卡片带另一套 px，会话页
  // 的工作面又贴在根壳的 p-3 上——三种左边缘，宽屏最外两条差出 40px。现在页边
  // 只有一处：根壳的 p-3 与 gap-3（12px）。页头不写左右外边距，Page body 不写
  // 横向内边距，卡片和会话工作面落在同一条线上。
  const page = await readSource('../src/components/Page.tsx')
  const skeleton = await readSource('../src/components/PageSkeleton.tsx')
  const rail = await readSource('../src/components/ConsoleRail.tsx')
  const graph = await readSource('../src/views/GraphView.tsx')
  const global = await readSource('../src/views/GlobalShell.tsx')

  assert.equal(page.includes('pageGutter'), false, 'Page no longer exports a second page margin')
  for (const [name, source] of [['Page.tsx', page], ['PageSkeleton.tsx', skeleton], ['ConsoleRail.tsx', rail]] as const) {
    for (const edge of ['mx-3.5', 'sm:mx-6', 'lg:mx-8', 'min-[2200px]:mx-10']) {
      assert.equal(source.includes(edge), false, `${name} must not reintroduce a private ${edge} margin`)
    }
  }
  for (const [name, source] of [['Page.tsx', page], ['PageSkeleton.tsx', skeleton]] as const) {
    assert.equal(source.includes('border-b border-hairline py-3.5'), false, `${name} no longer paints a full-bleed divider`)
  }

  assert.ok(rail.includes('pageHeaderMinHeight'), 'the rail reads the header height from Page')
  assert.ok(
    (rail.match(/pageHeaderMinHeight/g) ?? []).length >= 3,
    'the desktop brand block and the mobile bar both use the shared height',
  )
  assert.ok(
    rail.includes('overflow-hidden rounded-xl border border-hairline shadow-soft'),
    'the rail is a floating card rounded on all four corners',
  )
  for (const [name, source] of [['GraphView.tsx', graph], ['GlobalShell.tsx', global]] as const) {
    assert.ok(
      source.includes('gap-3 overflow-hidden p-3 lg:flex-row'),
      `${name} insets the rail and the work column by the same shell padding`,
    )
  }
})

test('no floating card paints a decorative gradient', async () => {
  // 失败原因：页头曾带 primary 6% 的斜向渐变，侧栏品牌区是 radial 渐变，项目卡
  // 与指标卡是 surface-2 渐变——同一套浮置卡片语言里只有这几张带品牌色过渡，
  // 亮色下尤其显脏。现在浮置面一律纯色 card；渐变只允许出现在网格线、进度条
  // 与图例色带这类功能位置。边界：只锁类名对应的规则，不扫全文件。
  const css = await readSource('../src/app.css')
  const consoleView = await readSource('../src/console/ConsoleView.tsx')

  const rules: [string, RegExp][] = [
    ['page header', /\.zrcin-page-header\s*\{([^}]*)\}/],
    ['Panel', /\.zrcin-panel\s*\{([^}]*)\}/],
    ['metric card', /\.zrcin-metric-cards > \*\s*\{([^}]*)\}/],
  ]
  for (const [name, pattern] of rules) {
    const rule = pattern.exec(css)
    assert.ok(rule, `${name} rule exists`)
    assert.match(rule![1], /background:\s*var\(--card\)/, `${name} is plain card`)
    assert.doesNotMatch(rule![1], /gradient/, `${name} has no gradient`)
  }
  const metricCard = /\.zrcin-metric-cards > \*\s*\{([^}]*)\}/.exec(css)?.[1] ?? ''
  assert.match(metricCard, /border-radius:\s*var\(--radius-md\)/, 'metric cards use the shared radius ladder')
  assert.doesNotMatch(css, /\.zrcin-rail-brand\s*\{/, 'the brand strip no longer paints a radial wash')
  assert.doesNotMatch(css, /\.zrcin-project-card\s*\{/, 'the project card no longer paints a gradient')
  assert.doesNotMatch(css, /--zrcin-float-surface/, 'the gradient token is gone')
  assert.match(
    consoleView,
    /rounded-xl border border-hairline bg-card shadow-soft @3xl:flex-row/,
    'the console workspace is a plain floating card',
  )
})

test('from lg up the header is one line, and the title is the slot that never yields', async () => {
  // 失败原因：1024–1439 宽的页头会在三层各自换行（标题组内、meta 行内、右列整列
  // 掉下去），每种页面换与不换取决于自己内容的宽度——页头高度重新随页面漂移。
  // 另外状态徽章（CJK 的 min-content 是单字）被挤成竖排、标题被压进右列。
  // 边界：只锁 Page 的结构类；各页传进来的 meta/actions 内容写法由量尺实测把关。
  const source = await readSource('../src/components/Page.tsx')
  assert.ok(
    source.includes('rounded-xl px-4 py-3.5 shadow-soft ring-1 ring-hairline'),
    'the header is a floating card; ring draws the edge without changing the height',
  )
  assert.ok(
    source.includes('lg:flex-nowrap'),
    'the header row itself is nowrap from lg (1024px) up',
  )
  assert.ok(
    source.includes('flex-1 lg:min-w-[auto]'),
    'the name column floors at min-width:auto — its grid’s unwrappable parts',
  )
  assert.ok(
    source.includes('lg:grid-cols-[minmax(0,auto)_auto_max-content_max-content]'),
    'the title group is a grid at lg: the eyebrow track contributes nothing to the floor, title and stance never shrink, and the shell badge has its own track (an uncovered fourth child would wrap to a second row and grow the header)',
  )
  assert.ok(
    source.includes('lg:whitespace-nowrap'),
    'the h1 never wraps at lg and cannot be squeezed below its text',
  )
  assert.ok(
    source.includes('lg:flex-nowrap lg:shrink-0 lg:gap-2'),
    'the controls/actions group never yields space at lg',
  )
  assert.ok(
    source.includes('lg:shrink-[10]'),
    'the meta row carries the 10× shrink weight from lg: it yields before the name column (shrink 1), per the documented order',
  )
})

test('reference meta yields first: present at every desktop width, first to shrink', async () => {
  // 失败原因：meta 曾在 1024–1279 被整行隐藏——放得下的信息不该藏（资产页、
  // 无 rail 的全局壳页面在这一档基线上都是放得下的）。meta 从 lg 起常驻行上，
  // 是第一个让位的项：有多少余量显示多少，放不下逐项截断出省略号、完整文字进
  // title；没有任何「到某个宽度才出现」的开关。
  await act(async () => {
    renderer = create(
      React.createElement(
        Page,
        {
          title: '态势',
          meta: React.createElement(React.Fragment, null,
            React.createElement('span', null, '快照 12:00:00'),
            React.createElement('span', null, 'Token 合计 1.2M'),
          ),
        },
        '正文',
      ),
    )
  })
  const metaRow = findByTestId(renderer!.toJSON() as unknown as Node, 'page-meta-row')
  assert.ok(metaRow, 'the meta row renders')
  assert.ok(hasClass(metaRow, 'min-w-0'), 'the meta row can shrink below its content')
  assert.ok(
    hasClass(metaRow, 'lg:flex-nowrap'),
    'from lg up the row is one non-wrapping line (below lg it wraps, as the mobile layout always did)',
  )
  assert.ok(
    hasClass(metaRow, 'lg:shrink-[10]'),
    'the meta row carries the 10× shrink weight from lg: it yields before the name column (shrink 1), per the documented order',
  )
  assert.equal(
    hasClass(metaRow, 'lg:hidden') || hasClass(metaRow, 'xl:flex'),
    false,
    'no visibility breakpoint: the row is never hidden on the desktop layout, it shrinks instead',
  )
  const wrappers = (metaRow!.children ?? []).filter((c): c is Node => typeof c !== 'string')
  assert.equal(wrappers.length, 2, 'each meta item is individually wrapped')
  for (const wrapper of wrappers) {
    assert.ok(hasClass(wrapper, 'truncate'), 'the wrapper carries the ellipsis')
    assert.ok(hasClass(wrapper, 'min-w-0'), 'the wrapper can shrink below its content')
  }
  assert.deepEqual(
    wrappers.map((w) => w.props.title),
    ['快照 12:00:00', 'Token 合计 1.2M'],
    'each title keeps the complete text of the item it wraps, taken from the node itself',
  )
})

test('the eyebrow project name truncates and keeps its full text in a title', async () => {
  await act(async () => {
    renderer = create(React.createElement(Page, { title: '概览' }, '正文'))
  })
  let eyebrow: Node | undefined
  walk(renderer!.toJSON() as unknown as Node, (node) => {
    if (!eyebrow && hasClass(node, 'zrcin-eyebrow')) eyebrow = node
  })
  assert.ok(eyebrow, 'the eyebrow renders')
  assert.ok(hasClass(eyebrow, 'truncate'), 'the eyebrow truncates instead of pushing the row wide')
  assert.equal(eyebrow!.props.title, undefined, 'the global shell name needs no title')

  await act(async () => { renderer?.unmount() })
  const { ProjectChromeContext } = await server.ssrLoadModule('/src/components/Page.tsx')
  await act(async () => {
    renderer = create(
      React.createElement(
        ProjectChromeContext.Provider,
        { value: { projectName: '成都御之安众测-accountclaw-2026' } },
        React.createElement(Page, { title: '概览' }, '正文'),
      ),
    )
  })
  eyebrow = undefined
  walk(renderer!.toJSON() as unknown as Node, (node) => {
    if (!eyebrow && hasClass(node, 'zrcin-eyebrow')) eyebrow = node
  })
  assert.equal(
    eyebrow!.props.title,
    '成都御之安众测-accountclaw-2026',
    'the truncated project name keeps its full text in the title',
  )
})

test('board counters fold below xl and only 「在跑」 stays visible', async () => {
  // 失败原因：账本计数平铺一行约 220px，在 xl 以下把右列挤到换行；让位顺序规定
  // 它第二让。两种形态都由 BoardCounters 自己表达，Page 不按页面判断。
  const source = await readSource('../src/components/BoardCounters.tsx')
  assert.ok(
    /data-testid="board-counters-full" className="hidden shrink-0 items-center text-meta leading-4 text-ink-3 xl:flex"/.test(source),
    'the flat row appears only from xl up and declines to shrink (squeeze lands on meta first)',
  )
  assert.ok(
    /className="shrink-0 xl:hidden"/.test(source),
    'the folded form disappears at xl and never shrinks either',
  )
  assert.ok(
    source.includes('panelSide="right"'),
    'the folded panel anchors to the trigger’s right edge: on a narrow viewport the trigger sits near the line end and a left-anchored 240px panel would spill off-screen',
  )
  assert.ok(
    source.includes("panelSide === 'right' ? 'right-0' : 'left-0 lg:left-auto lg:right-0'"),
    'BoardSummary keeps its graph-page anchoring untouched; only the folded counters opt into right alignment',
  )
  assert.equal(
    (source.match(/useEffect\(/g) ?? []).length,
    1,
    'exactly one disclosure shell: the folded counters reuse BoardSummary’s trigger+panel machinery',
  )

  await act(async () => {
    // BoardCounters 返回的是 fragment，包一层宿主元素让 toJSON 有单根可走。
    renderer = create(React.createElement('div', null, React.createElement(BoardCounters, { board: undefined, running: 2 })))
  })
  const root = renderer!.toJSON() as unknown as Node
  const full = findByTestId(root, 'board-counters-full')
  const folded = findByTestId(root, 'board-counters-folded')
  assert.ok(full && folded, 'both forms render; visibility is the breakpoint classes’ job')
  assert.ok(hasClass(full, 'hidden') && hasClass(full, 'xl:flex'), 'the flat row is xl-only')
  assert.ok(hasClass(folded, 'xl:hidden'), 'the folded trigger is below-xl only')
  // 只看触发器按钮上的可见文字：面板在收起时也挂载在 DOM 里，其行标签（意图/事实/…）
  // 不能算进触发器文案。
  let trigger: Node | undefined
  walk(folded!, (node) => {
    if (!trigger && node.type === 'button') trigger = node
  })
  assert.ok(trigger, 'the folded form exposes a real button (keyboard reachable)')
  assert.equal(trigger!.props['aria-label'], '账本计数', 'the trigger has an accessible name beyond the bare number')
  const triggerText = textOf(trigger!)
  assert.ok(triggerText.includes('在跑'), '「在跑」 is the one count that stays out of the dropdown')
  assert.ok(!triggerText.includes('意图'), '意图/事实/证据 live in the panel, not on the trigger')
})

test('the wide pause badge truncates with its full text already in a title', async () => {
  const source = await readSource('../src/views/GraphView.tsx')
  assert.ok(
    source.includes('className="min-w-0 truncate">commander请求停止'),
    'the badge text sits in a truncating span (text-overflow needs a block-ish child)',
  )
  assert.ok(
    source.includes('title={pauseReason} className="min-w-0"'),
    'the badge itself gives up shrink-0 and keeps the full reason in its title',
  )
  assert.equal(
    source.includes('commander请求停止 · 目标仍未达成\n        </Badge>'),
    false,
    'the badge must not go back to fixed text with shrink-0',
  )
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
