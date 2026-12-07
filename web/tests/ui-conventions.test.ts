// 静态约定回归测试（UI DESIGN.md §3 禁止项 + §5.3 字号档位 + §11.1 图标）。
// 失败原因：低于 11px 的文字、半像素与档位外字号、裸 animate-*（无 motion-safe
// 前缀）、emoji 充当图标曾批量出现，靠人工检查会回流；这些规则全部可搜索验证，
// 用源码扫描锁住。
// 边界：只扫 web/src 与 web/packages 的 .ts/.tsx 源码；hex 字面量的合法边界
// （palette/终端）不在此测；组件库（packages/ui、packages/theme）另有一条
// 零裸像素契约；应用层存量的 text-[11px]/text-[12px]/text-[13px] 不迁移，
// 只能减不能增（见基线测试）。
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
/** 存量三档（UI DESIGN.md §5.3）：档位名迁移未做，新增字号必须走档位类。 */
const LEGACY_PX = new Set(['11px', '12px', '13px'])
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

test('文字最小 11px：text-[N…] 的 N 一律不得小于 11', () => {
  // 失败原因：黑名单（9/10/10.5px）漏掉了 8.5px 的头像字母——每出现一个新
  // 的小字号黑名单就要补一条。改成白名单式判定：数值 < 11 一律失败。
  // 边界：只看 text-[N px/rem] 字号类；组件库连存量三档也不允许（零裸像素
  // 契约见下一条）。
  const hits = files.flatMap((f) =>
    (readFileSync(f, 'utf8').match(FONT_LITERAL) ?? [])
      .filter((m) => Number.parseFloat(m.slice(6, -1)) < 11)
      .map((m) => `${rel(f)}: ${m}`)
  )
  assert.deepEqual(hits, [])
})

test('arbitrary 字号只允许存量三档 text-[11px]/text-[12px]/text-[13px]', () => {
  // 失败原因：半像素（11.5/12.5/13.5px）与档位外整数（14–20px）曾散落 76+ 处，
  // 2026-12-07 已全部归档到 @theme 的档位（meta/caption/ui/body/h4/h3/h2）。
  // 新代码一律用档位名；arbitrary 写法只允许这三个存量档（迁移由操作员裁决，
  // 另有工单）。
  // 边界：rem 一律视为档位外——档位表里没有 rem 字号。
  const hits = files.flatMap((f) =>
    (readFileSync(f, 'utf8').match(FONT_LITERAL) ?? [])
      .filter((m) => !LEGACY_PX.has(m.slice(6, -1)))
      .map((m) => `${rel(f)}: ${m}`)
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

test('应用层存量 arbitrary 字号只能减不能增', () => {
  // 失败原因：不锁数量时，存量三档会在改动中悄悄增长，档位迁移永远做不完。
  // 基线生成方式（2026-12-07，档位归档完成后）：
  //   grep -rlE 'text-\[[0-9.]+(px|rem)\]' src packages/{ui,theme}/src \
  //     | while read f; do echo "$f $(grep -oE 'text-\[[0-9.]+(px|rem)\]' "$f" | wc -l)"; done
  // 边界：基线外文件出现任意一处即失败；基线内文件超过记录数即失败；迁移或
  // 删除后把对应数字调小（只减不增）。计数口径与 grep -o 一致：按出现次数，
  // 同一行多个也分别计数。
  const BASELINE: Record<string, number> = {
    'src/components/AppendGoalDialog.tsx': 8,
    'src/components/BoardCounters.tsx': 0,
    'src/components/BrowserOccupancy.tsx': 11,
    'src/components/ChatComposer.tsx': 19,
    'src/components/CommanderCard.tsx': 10,
    'src/components/CreateGoalDialog.tsx': 1,
    'src/components/CreateIntentDialog.tsx': 4,
    'src/components/DeleteProjectDialog.tsx': 2,
    'src/components/EvidencePreview.tsx': 3,
    'src/components/FactClaimDetail.tsx': 9,
    'src/components/FleetTimeline.tsx': 5,
    'src/components/FocusPanel.tsx': 10,
    'src/components/FreshnessPill.tsx': 1,
    'src/components/GoalEditorDialog.tsx': 1,
    'src/components/GoalPresets.tsx': 5,
    'src/components/GraphInspector.tsx': 14,
    'src/components/GuardrailCard.tsx': 18,
    'src/components/GuardrailEventRow.tsx': 5,
    'src/components/GuardrailPolicyCard.tsx': 10,
    'src/components/IntentContextEditor.tsx': 26,
    'src/components/IntentPlanEditor.tsx': 12,
    'src/components/LlmRouteSwitcher.tsx': 4,
    'src/components/MediaPreview.tsx': 6,
    'src/components/MiniMarkdown.tsx': 5,
    'src/components/NewProjectDialog.tsx': 10,
    'src/components/NodeTerminal.tsx': 3,
    'src/components/OperatorInboxCard.tsx': 10,
    'src/components/OperatorInstructions.tsx': 21,
    'src/components/Page.tsx': 0,
    'src/components/ProjectedMessage.tsx': 4,
    'src/components/ProjectSettingsCard.tsx': 1,
    'src/components/RetryIntentDialog.tsx': 11,
    'src/components/RouteChainCard.tsx': 1,
    'src/components/RuleSourcePanel.tsx': 15,
    'src/components/SearchField.tsx': 1,
    'src/components/RunEvaluator.tsx': 4,
    'src/components/RunEventStream.tsx': 5,
    'src/components/RunEvidenceView.tsx': 10,
    'src/components/RunNativeSession.tsx': 21,
    'src/components/RunReview.tsx': 12,
    'src/components/SideNav.tsx': 2,
    'src/components/StopIntentButton.tsx': 3,
    'src/components/StopIntentDialog.tsx': 4,
    'src/components/TokenBreakdownCard.tsx': 8,
    'src/components/TokenUsage.tsx': 3,
    'src/components/WorkspaceSidebar.tsx': 1,
    'src/components/graph/CancelReasonCallout.tsx': 2,
    'src/components/graph/GraphFilters.tsx': 21,
    'src/components/graph/GraphLegend.tsx': 6,
    'src/components/graph/GraphListView.tsx': 9,
    'src/components/graph/GraphMinimap.tsx': 1,
    'src/components/graph/GraphNodePanel.tsx': 54,
    'src/components/graph/GraphPanel.tsx': 6,
    'src/components/graph/GraphTimeline.tsx': 2,
    'src/components/graph/GraphToolbar.tsx': 6,
    'src/components/graph/RunSummaryLine.tsx': 1,
    'src/console/ConsoleView.tsx': 38,
    'src/views/Access.tsx': 36,
    'src/views/Assets.tsx': 11,
    'src/views/Decisions.tsx': 15,
    'src/views/Documents.tsx': 11,
    'src/views/Evidence.tsx': 9,
    'src/views/Fleet.tsx': 28,
    'src/views/GlobalShell.tsx': 2,
    'src/views/GraphView.tsx': 2,
    'src/views/JevLibrary.tsx': 8,
    'src/views/Knowledge.tsx': 34,
    'src/views/Memory.tsx': 7,
    'src/views/Nodes.tsx': 10,
    'src/views/Notifications.tsx': 10,
    'src/views/Overview.tsx': 83,
    'src/views/Playbooks.tsx': 35,
    'src/views/ProjectSettings.tsx': 1,
    'src/views/Projects.tsx': 12,
    'src/views/Reports.tsx': 45,
    'src/views/Rules.tsx': 26,
    'src/views/ScanJobs.tsx': 6,
    'src/views/Settings.tsx': 25,
    'src/views/Terminal.tsx': 5,
    'src/views/Toolbox.tsx': 20,
    'src/views/Traffic.tsx': 13,
    'src/views/Vulns.tsx': 33,
  }
  const problems: string[] = []
  for (const f of files) {
    const key = rel(f)
    const count = (readFileSync(f, 'utf8').match(FONT_LITERAL) ?? []).length
    const allowed = BASELINE[key]
    if (allowed === undefined) {
      if (count > 0) problems.push(`${key}: ${count} 处，但基线里没有这个文件`)
    } else if (count > allowed) {
      problems.push(`${key}: ${count} 处，基线记录 ${allowed} 处`)
    }
  }
  assert.deepEqual(problems, [])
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
