// 静态约定回归测试（UI DESIGN.md §3 禁止项 + §5.3 字号档位 + §11.1 图标）。
// 失败原因：低于可读线的文字、半像素与档位外字号、裸 animate-*（无 motion-safe
// 前缀）、emoji 充当图标曾批量出现，靠人工检查会回流；这些规则全部可搜索验证，
// 用源码扫描锁住。
// 边界：只扫 web/src 与 web/packages 的 .ts/.tsx 源码；hex 字面量的合法边界
// （palette/终端）不在此测；应用层与组件库一样零裸像素字号，只能走 @theme 档位。
import test from 'node:test'
import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'

const ROOTS = [
  new URL('../src/', import.meta.url).pathname,
  new URL('../packages/ui/src/', import.meta.url).pathname,
  new URL('../packages/theme/src/', import.meta.url).pathname,
]

function* walk(dir: string): Generator<string> {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const p = join(dir, entry.name)
    if (entry.isDirectory()) yield* walk(p)
    else if (entry.name.endsWith('.tsx') || entry.name.endsWith('.ts')) yield p
  }
}

const files = [...ROOTS.flatMap((root) => [...walk(root)])]
const libFiles = files.filter((f) => f.includes('/packages/'))
const appFiles = files.filter((f) => !f.includes('/packages/'))
const FONT_LITERAL = /text-\[([0-9.]+(?:px|rem))\]/g
const rel = (f: string) => f.replace(/^.*\/web\//, '')

/** 把 TS/TSX 源码里的行注释与块注释剥掉，且感知字符串字面量：字符串里的 `//`
 *  （URL）不能当成注释起点，字符串字面量与 JSX 文本是界面文案必须保留。
 *  不处理正则字面量与模板插值里的引号——它们最多导致把注释当文案保留
 *  （误报可见），不会静默漏报。 */
function stripComments(source: string): string {
  let out = ''
  let quote: string | null = null
  let inLine = false
  let inBlock = false
  for (let i = 0; i < source.length; i += 1) {
    const ch = source[i]!
    const next = source[i + 1]
    if (inLine) {
      if (ch === '\n') { inLine = false; out += ch }
      continue
    }
    if (inBlock) {
      if (ch === '*' && next === '/') { inBlock = false; i += 1 }
      continue
    }
    if (quote) {
      if (ch === '\\') { out += ch + (next ?? ''); i += 1; continue }
      if (ch === quote) quote = null
      out += ch
      continue
    }
    if (ch === '/' && next === '/') { inLine = true; i += 1; continue }
    if (ch === '/' && next === '*') { inBlock = true; i += 1; continue }
    if (ch === "'" || ch === '"' || ch === '`') quote = ch
    out += ch
  }
  return out
}

test('文字一律走 @theme 档位：源码里不允许任何 text-[…] 裸字号', () => {
  // 失败原因：11/12/13px 三档存量 784 处与档位类并存时，同一视图里相邻文字
  // 的字号与行高对不上（11px 低于 UI DESIGN.md 的 12px 可读线，行高又各继承
  // 各的）。2026-12-09 全量迁到 meta(12)/caption(13)/ui(14)，这里锁住零裸像素，
  // 新代码只能从档位表取值。
  // 边界：只看 text-[N px/rem] 字号类；rem 同样不允许——档位表里没有 rem。
  const hits = files.flatMap((f) =>
    (readFileSync(f, 'utf8').match(FONT_LITERAL) ?? []).map((m) => `${rel(f)}: ${m}`)
  )
  assert.deepEqual(hits, [])
})

test('Tailwind 默认命名档位（text-xs/sm/base/lg…）不存在', () => {
  // 失败原因：text-xs（12/16）的行高与 caption（12/18）不同，是行高不一致的
  // 一个来源；且默认刻度绕过档位表，监工的变异测试证实它不受任意值扫描约束。
  // 2026-12-07 起 `@theme inline` 用 `--text-*: initial` 关掉整个默认刻度
  // （app.css），源码里也不应再出现这些类名——带 hover:/sm: 等变体前缀的
  // 同样算违规，所以扫描带前缀边界。
  // 边界：正则两侧排除 [a-z0-9-]，`footext-sm`、`text-xsfoo` 这类标识符不会
  // 误报；档位类本身（text-meta/text-caption/text-body/…）不在名单里。
  const NAMED = /(?:^|[^a-z0-9-])text-(?:xs|sm|base|lg|xl|2xl|3xl|4xl|5xl|6xl)(?![a-z0-9-])/g
  const hits = files.flatMap((f) =>
    (readFileSync(f, 'utf8').match(NAMED) ?? []).map((m) => `${rel(f)}: ${m.trim()}`)
  )
  assert.deepEqual(hits, [])
})

test('组件库零裸像素字号：packages 里不允许任何 text-[…]px', () => {
  // 失败原因：组件库自己不走档位时，调用方换档会被组件内置字号顶回（cn 冲突
  // 合并只认档位名，见 cn-merge.test.ts）。2026-12-07 起 packages/ui 与
  // packages/theme 全部走 @theme 档位类。
  // 边界：`.ts` 也扫（theme 的工具与登记表）；注释同样不允许出现——源码里
  // 不应有这种写法的示范。
  const hits = libFiles.flatMap((f) =>
    (readFileSync(f, 'utf8').match(FONT_LITERAL) ?? []).map((m) => `${rel(f)}: ${m}`)
  )
  assert.deepEqual(hits, [])
})

test('禁止裸 animate-*：spin/pulse/bounce/ping 必须 motion-safe: 前缀', () => {
  const hits = files.flatMap((f) =>
    (readFileSync(f, 'utf8').match(/(?<!motion-safe:)animate-(?:spin|pulse|bounce|ping)\b/g) ?? []).map(
      (m) => `${rel(f)}: ${m}`,
    ),
  )
  assert.deepEqual(hits, [])
})

test('图标只来自 lucide-react：源码不出现 emoji 图标字形', () => {
  const banned = ['📎', '✅', '❌', '✖', '⚠', '✕']
  const hits = files.flatMap((f) => {
    const text = readFileSync(f, 'utf8')
    return banned.filter((ch) => text.includes(ch)).map((ch) => `${rel(f)}: ${ch}`)
  })
  assert.deepEqual(hits, [])
})

test('已退役的页面名「通信页」不进界面文案', () => {
  // 失败原因：导航并入「会话」后，旧页名仍留在用户可见文案里（下发入口的说明
  // 与按钮、图谱工具的 title、持续指令的空态提示、概览引导），且写法有变体
  // （「通信」页），只扫一种写法会漏掉其余。
  // 边界：只扫 web/src 的非注释文本——字符串字面量与 JSX 文本都算界面文案，
  // 注释里的历史说明不算；packages 无中文界面文案，不扫。
  const BANNED = /通信页|「通信」页/g
  const hits = appFiles.flatMap((f) =>
    (stripComments(readFileSync(f, 'utf8')).match(BANNED) ?? []).map(
      (m) => `${rel(f)}: ${m}`,
    ),
  )
  assert.deepEqual(hits, [])
})

test('已退役的页面名「运行页」不进界面文案', () => {
  // 失败原因：导航改名为「会话」后，跨页引导仍把操作员指向「运行页」，而
  // 「运行中 / 运行记录 / 运行态势」是业务词，不能一起改。这里只锁旧页名和
  // 已迁移的那几条完整提示，不碰业务词。
  // 边界：只扫非注释文本；packages 无中文界面文案，不扫。
  const BANNED = /运行页|「运行」页|查看运行进度|先去「运行」|去「图谱」或「运行」/g
  const hits = appFiles.flatMap((f) =>
    (stripComments(readFileSync(f, 'utf8')).match(BANNED) ?? []).map(
      (m) => `${rel(f)}: ${m}`,
    ),
  )
  assert.deepEqual(hits, [])
})

test('守门策略把裁判异常去向做成可保存的选择', () => {
  // 失败原因：on_error 只在只读摘要里显示，操作员看不到「转人工复核」这一
  // 实际存在的路径，误以为复核开关消失。界面只暴露裁判异常时的去向，不把
  // 独立核验做成意图派发的前置闸门。
  const src = readSrc('src/components/GuardrailPolicyCard.tsx')
  assert.match(src, /name="on_error"/)
  assert.match(src, /转人工复核/)
  assert.match(src, /不改变意图派发的准入规则/)
})

test('TabBar 的滑动胶囊只是装饰层，选中状态仍由 aria-selected 承担', () => {
  // 失败原因：把选中态交给动画元素后，读屏器只能读到一颗没有语义的胶囊。
  // 胶囊必须 aria-hidden，tab 的 aria-selected / aria-controls 仍原样保留。
  const bar = readSrc('src/components/TabBar.tsx')
  assert.match(bar, /zrcin-tab-glide/)
  assert.match(bar, /aria-hidden="true"/)
  assert.match(bar, /aria-selected=\{active\}/)
  assert.match(bar, /aria-controls=\{panelId\}/)
})

// UI/UX Pro Max 的 accessibility 规则（§1 CRITICAL）落地契约：
// 失败原因：读屏器读不出骨架屏内容、提示文案、选中态与页签归属；头像曾用
// 白字压在冰蓝/薄荷/薰衣草身份底上，对比度只有 1.5–2:1。现在头像不再用身份
// 色块：沿用侧栏的安静语言——hairline 方框 + surface-2 底 + ink-3 图标。
const readSrc = (p: string) => readFileSync(new URL(`../${p}`, import.meta.url), 'utf8')

test('头像与侧栏同一种安静语言：hairline 方框 + ink-3 图标，不再用身份色块压字', () => {
  const src = readSrc('src/console/ConsoleView.tsx')
  const avatar = /function Avatar\([^)]*\)[\s\S]*?\n\}/.exec(src)
  assert.ok(avatar, 'Avatar 组件可定位')
  assert.match(avatar![0], /rounded-lg/, '头像用侧栏同款圆角方块')
  assert.match(avatar![0], /border-hairline/, '头像有 hairline 边框')
  assert.match(avatar![0], /bg-surface-2/, '头像底是 surface-2')
  assert.match(avatar![0], /text-ink-3/, '图标取 ink-3')
  assert.doesNotMatch(avatar![0], /text-background|rounded-full/, '不再用身份色圆底与深墨字')
  assert.doesNotMatch(src, /text-white/, '不出现白字')
  // 两个对话方都是图标，不再是「操 / 执」两个汉字。
  assert.match(src, /<UserRound className="h-4 w-4" aria-hidden="true" \/>/, '操作员头像用图标')
  assert.match(src, /<Sparkles className="h-4 w-4" aria-hidden="true" \/>/, 'commander 头像用图标')
})

test('Callout 关闭按钮用中文可访问名', () => {
  const src = readSrc('packages/ui/src/callout.tsx')
  assert.match(src, /aria-label="关闭提示"/)
  assert.doesNotMatch(src, /aria-label="Dismiss"/)
})

test('骨架形状对读屏器隐藏：Skeleton/SkeletonCard/SkeletonList 都带 aria-hidden', () => {
  for (const name of ['Skeleton', 'SkeletonCard', 'SkeletonList']) {
    const src = readSrc('packages/ui/src/skeleton.tsx')
    const start = src.indexOf(`function ${name}`)
    assert.notEqual(start, -1, `缺少 ${name}`)
    const block = src.slice(start, src.indexOf('\n}', start) + 2)
    assert.match(block, /aria-hidden="true"/, `${name} 未隐藏`)
  }
})

test('ToggleGroupItem 暴露选中态 aria-pressed', () => {
  const src = readSrc('packages/ui/src/toggle-group.tsx')
  assert.match(src, /aria-pressed=\{!!active\}/)
})

test('Field 把 hint/error 作为 aria-describedby 注入控件', () => {
  const src = readSrc('packages/ui/src/field.tsx')
  assert.match(src, /'aria-describedby':/)
  assert.match(src, /id=\{descId\}/)
})

test('TabBar 页签声明 aria-controls，六个页级调用方给出面板并走 Page 页头下方路径', () => {
  const bar = readSrc('src/components/TabBar.tsx')
  assert.match(bar, /aria-controls=\{panelId\}/)
  for (const [file, id, provider] of [
    ['src/views/EvidenceHub.tsx', 'evidence-panel', 'PageTabsContext.Provider value={<TabBar'],
    ['src/views/CommanderView.tsx', 'commander-panel', 'PageTabsContext.Provider value={<TabBar'],
    ['src/views/ExecutionEnv.tsx', 'runtime-panel', 'PageTabsContext.Provider value={<TabBar'],
    ['src/views/GitHub.tsx', 'github-panel', 'tabs={<TabBar'],
    ['src/views/Applications.tsx', 'apps-panel', 'PageTabsContext.Provider value={<TabBar'],
    ['src/views/GraphView.tsx', 'overview-panel', 'PageTabsContext.Provider value={<TabBar'],
  ] as const) {
    const src = readSrc(file)
    assert.match(src, new RegExp(`panelId="${id}"`))
    assert.match(src, new RegExp(`id="${id}"[\\s\\S]{0,120}role="tabpanel"`))
    assert.match(src, new RegExp(`aria-labelledby=\{\`${id}-tab-`))
    assert.ok(src.includes(provider), `${file} must supply tabs through Page`)
  }
})

test('页级 tab 位于页头下方、滚动体之外', () => {
  // 失败原因：规则页曾经把 TabBar 放在 Page 的 children 里，滚动内容会把 tab
  // 一起带走；执行环境/指挥/证据则把 TabBar 放在子页头之上。统一由 Page 在
  // header 与滚动 body 之间渲染，长列表滚动时页签仍可见。边界：只管页级 tab；
  // 表单/面板内的 Radix Tabs 仍在内容区。
  const page = readSrc('src/components/Page.tsx')
  assert.ok(page.includes('export const PageTabsContext'))
  assert.ok(page.includes('tabs?: ReactNode'))
  const headerEnd = page.indexOf('</header>')
  const tabsSlot = page.indexOf('data-testid="page-tabs"')
  const bodyStart = page.indexOf("data-testid={scroll ? 'page-scroll' : undefined}")
  assert.ok(headerEnd > 0 && tabsSlot > headerEnd && bodyStart > tabsSlot)
  assert.ok(page.includes("scroll ? 'zrcin-scroll overflow-y-auto pt-3' : 'overflow-hidden'"))
  const settings = readSrc('src/views/Settings.tsx')
  assert.ok(settings.includes('tabs={\n   <div className="zrcin-settings mx-auto w-full max-w-[104rem]">'))
  assert.ok(!settings.includes('\n   <SettingsTabs tab={tab} onTab={setTab} />'))
})

test('横向表格容器不叠加 zrcin-scroll，避免吞掉页面纵向滚轮', () => {
  // 失败原因：规则表格外层同时写了 `zrcin-scroll` 与 `overflow-x-auto`。
  // overflow-x:auto 会让 overflow-y 的计算值也成为 auto，而 .zrcin-scroll 的
  // overscroll-behavior:contain 把滚轮锁在这个没有纵向溢出的内层容器里，页面
  // 就不再响应鼠标滚轮。边界：只禁止横向-only 容器叠加该滚动区类；真正的纵向
  // 增长滚动区仍应使用 .zrcin-scroll。
  const offenders = files.filter((file) => readFileSync(file, 'utf8').includes('zrcin-scroll overflow-x-auto'))
  assert.deepEqual(offenders.map(rel), [])
})

test('窄屏操作员提醒上移：断点与态势页窄屏判定一致', () => {
  // 失败原因：提醒原本固定在右下角，390/375 与 768 竖屏下压住态势页底部统计；
  // 只按 640px 收口会漏掉 768×1024（宽高比 0.75，仍是窄屏）。
  // 边界：与 ForgeSituation 的 w<760 || w/h<1.05 对齐，宽屏保持右下角不动。
  const css = readSrc('src/app.css')
  assert.match(css, /\.zrcin-operator-alert \{[\s\S]*?bottom: max\(1rem/)
  assert.match(
    css,
    /@media \(max-width: 759px\), \(max-aspect-ratio: 21\/20\) \{[\s\S]*?\.zrcin-operator-alert \{[\s\S]*?top: max\(4\.25rem[\s\S]*?bottom: auto/,
  )
})

test('big-screen signal colours stay on live and running roles', () => {
  // Hot and live are not a second CTA palette. Online uses mint; live work uses
  // amber; the ice blue keeps CTA / navigation / selection to one accent.
  const status = readSrc('packages/ui/src/status-indicator.tsx')
  const counters = readSrc('src/components/BoardCounters.tsx')
  assert.match(status, /online: 'bg-signal-live'/)
  assert.match(status, /online: 'bg-signal-live\/12 text-signal-live border-signal-live\/25'/)
  assert.match(counters, /text-signal-attention/)
  assert.equal(counters.includes('text-primary'), false, 'running work is hot, not the CTA accent')
})
