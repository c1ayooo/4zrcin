// 运行页窄容器（390）折叠的行为锁与源码锁。
//
// 390 宽的失败场景（截图确认过）：根布局没有容器查询时两栏硬挤——对话区只剩
// 约 150px，标题被裁、「commander」头被截断、输入框占位符挤成三行、附件芯片
// （max-w-[280px]）横向溢出。修复 = ≥@3xl 保持两栏、<@3xl 收成单栏 + 列表
// disclosure（WorkspaceSidebar，默认收起、选中即收）+ 芯片限宽
// max-w-[min(280px,100%)]。
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import { readFile } from 'node:fs/promises'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'

const uiStub = {
  name: 'stub-cyber-ui-console-narrow',
  enforce: 'pre' as const,
  resolveId(id: string) { return id === '@cyber/ui' ? '\0stub-cyber-ui-console-narrow' : null },
  load(id: string) {
    if (id !== '\0stub-cyber-ui-console-narrow') return null
    return [
      "import React from 'react'",
      "export const Button = ({ children, ...props }) => React.createElement('button', props, children)",
      "export const Badge = ({ children }) => React.createElement('span', null, children)",
    ].join('\n')
  },
}

const themeStub = {
  name: 'stub-cyber-theme-console-narrow',
  enforce: 'pre' as const,
  resolveId(id: string) { return id === '@cyber/theme' ? '\0stub-cyber-theme-console-narrow' : null },
  load(id: string) {
    if (id !== '\0stub-cyber-theme-console-narrow') return null
    return "export const cn = (...args) => args.filter(Boolean).join(' ')"
  },
}

let server: Awaited<ReturnType<typeof createTestServer>>
let WorkspaceSidebar: React.ComponentType<any>
let renderer: ReactTestRenderer | undefined

before(async () => {
  server = await createTestServer({
    configFile: false,
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [react(), uiStub, themeStub],
    esbuild: false,
    resolve: {
      alias: [{ find: '@', replacement: fileURLToPath(new URL('../src', import.meta.url)) }],
      dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
    },
  })
  WorkspaceSidebar = (await server.ssrLoadModule('/src/components/WorkspaceSidebar.tsx')).WorkspaceSidebar
})

afterEach(async () => { await act(async () => { renderer?.unmount(); renderer = undefined }) })
after(async () => { await server?.close() })

const read = (rel: string) => readFile(fileURLToPath(new URL(`../src/${rel}`, import.meta.url)), 'utf8')

function mount(expanded: boolean, onToggle: () => void, className?: string) {
  return React.createElement(
    WorkspaceSidebar,
    { label: '会话', summary: '7 条', expanded, onToggle, className },
    React.createElement('div', { 'data-list': 'true' }, '列表内容'),
  )
}

// 折叠开关的三个行为：点击上报 onToggle（父层翻转 expanded）；aria-expanded
// 跟随展开态；展开与否只切换列表内容的显隐（hidden ↔ flex），按钮常在。
test('disclosure 点击切换展开，展开只影响列表内容', async () => {
  let toggles = 0
  await act(async () => { renderer = create(mount(false, () => { toggles++ })) })

  const button = renderer!.root.findByType('button')
  assert.equal(button.props['aria-expanded'], false, '默认收起')
  const contentID = button.props['aria-controls']
  assert.ok(contentID, '按钮的 aria-controls 指向列表内容')
  const content = () => renderer!.root.findAll((n) => (n.props as any).id === contentID)[0]
  // cn 末段是展开开关：hidden 收起 / flex 展开（flex-1、flex-col 是常驻类，
  // 不能拿它们判显隐）。
  assert.match(content().props.className, / hidden$/, '收起时列表内容隐藏')
  assert.doesNotMatch(content().props.className, / flex$/, '收起时列表内容不显示')
  // 按钮只在 <@3xl 显示；内容容器在 ≥@3xl 常显——disclosure 是单栏行为。
  assert.match(button.props.className, /@3xl:hidden/)
  assert.match(content().props.className, /@3xl:flex/)

  await act(async () => { button.props.onClick() })
  assert.equal(toggles, 1, '点击上报一次切换')

  await act(async () => { renderer!.update(mount(true, () => { toggles++ })) })
  assert.equal(renderer!.root.findByType('button').props['aria-expanded'], true)
  const shown = content().props.className
  assert.match(shown, / flex$/, '展开时列表内容显示')
  assert.doesNotMatch(shown, / hidden$/, '展开时不再隐藏')

  await act(async () => { renderer!.update(mount(false, () => { toggles++ })) })
  assert.match(content().props.className, /hidden/, '翻回收起后列表内容再次隐藏')
})

// 390 失败场景的源码锁：布局与接线以源码断言（ui-conventions 同一路数）。
test('运行页装配：容器查询、默认收起、选中收起、芯片限宽', async () => {
  const source = await read('console/ConsoleView.tsx')

  // 命名容器是 @3xl: 生效的前提：没有 @container，所有容器变体都是死类。
  assert.match(source, /<Page title="会话" scroll=\{false\} className="@container">/)
  // 根布局：<@3xl 单栏（列表折叠、对话区占满），≥@3xl 两栏；分栏本身是一张
  // 与页头同边的浮置卡片（console-layout.test.ts 锁页边），这里只关心断点。
  assert.match(source, /flex min-h-0 flex-1 flex-col overflow-hidden rounded-xl border border-hairline bg-card shadow-soft @3xl:flex-row/)
  // 列表经 WorkspaceSidebar 折叠，默认收起（390 首屏是对话而不是列表）。
  assert.match(source, /<WorkspaceSidebar label="会话" summary=\{.*?\} expanded=\{listOpen\} onToggle=/)
  assert.match(source, /const \[listOpen, setListOpen\] = useState\(false\)/)
  // 展开态是有限高度、自己滚动的列表；桌面恢复原宽度与右分隔线。
  assert.match(source, /h-\[min\(45vh,20rem\)\]/, '窄容器展开时有限高度')
  assert.match(source, /@3xl:h-full/, '桌面恢复撑满')
  // 宽度落在行容器的直接子项（WorkspaceSidebar 根 div）上，26% 才以行宽为
  // 基准；内层列表只留 w-full，不再带 @3xl:w-（见上方实测数字注释）。
  assert.match(source, /<WorkspaceSidebar label="会话"[\s\S]*?expanded=\{listOpen\}[\s\S]*?className="@3xl:w-\[clamp\(240px,26%,300px\)\]">/)
  const inner = source.match(/const sessionList = \([\s\S]{0,400}?<div className="([^"]+)"/)
  assert.ok(inner, 'sessionList 内层 div 可定位')
  assert.doesNotMatch(inner[1], /@3xl:w-/, '内层列表不再带宽度类（宽度在根 div 上）')
  assert.match(inner[1], /w-full/)
  assert.match(source, /@3xl:w-\[clamp\(240px,26%,300px\)\]/)
  // 选中会话后收起：两处列表点击（commander入口 + 执行会话行）都走 selectSession。
  assert.match(source, /const selectSession = \(next: Selection\) => \{[\s\S]{0,120}?setSelected\(next\)[\s\S]{0,60}?setListOpen\(false\)/)
  assert.equal((source.match(/selectSession\(\{ kind: 'commander' \}\)/g) || []).length, 1)
  assert.ok((source.match(/selectSession\(\{ kind: 'exec', runID: r\.id \}\)/g) || []).length >= 1)
  // 对话区在 WorkspaceSidebar 之外：展开/收起动不到对话区。
  assert.match(source, /<\/WorkspaceSidebar>[\s\S]{0,300}<div className="relative flex min-h-0 min-w-0 flex-1 flex-col">/)

  // 芯片限宽：既不超过 280px 也不超过所在容器。390 下图片缩略图让芯片变宽
  // 后 max-w-[280px] 横向溢出；文件名在芯片内截断，缩略图/大小/移除不被挤掉。
  assert.match(source, /max-w-\[min\(280px,100%\)\]/)
  assert.doesNotMatch(source, /max-w-\[280px\]/)
})

// 390/1280 实测的失败场景（并排实例量 getBoundingClientRect）：宽度类落在
// WorkspaceSidebar 内层列表 div 上时，根 div（shrink-0、宽度 auto）由内容决定
// 宽度，内层的 26% 没有确定基准按 auto 算，clamp 取到下限——1280 左栏 274→240、
// 1920 300→240；且包裹层实际 200px，内层 240px 的列表溢出 40px 被右栏盖住
// （搜索框占位符被裁，右栏左边缘 428 在左栏右边缘 468 之前）。宽度必须落在
// 行向 flex 容器的直接子项（根 div）上，26% 才有基准。
test('className 落在根 div 上：宽度类以行容器宽度为基准', async () => {
  await act(async () => { renderer = create(mount(false, () => {}, '@3xl:w-[clamp(240px,26%,300px)] test-root-class')) })
  // 根 div 是树的顶层 host 节点：带 test-root-class 的最外层节点就是它。
  const root = renderer!.root.findAll((n) => n.type === 'div' && typeof (n.props as any).className === 'string' && (n.props as any).className.includes('test-root-class'))[0]
  assert.ok(root, 'className 必须渲染在根 div 上')
  assert.match(root.props.className, /@3xl:w-\[clamp\(240px,26%,300px\)\]/, '宽度类与内置类合并且都在根上')
  assert.match(root.props.className, /shrink-0/, '内置的行向子项类保留')
  // 窄容器行为不变：收起仍是 hidden 末段。
  const contentID = renderer!.root.findByType('button').props['aria-controls']
  const content = () => renderer!.root.findAll((n) => (n.props as any).id === contentID)[0]
  assert.match(content().props.className, / hidden$/, '收起时列表内容仍隐藏')
})
