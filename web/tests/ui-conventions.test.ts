// 静态约定回归测试（UI DESIGN.md §3 禁止项 + §5.3 字号下限 + §11.1 图标）。
// 失败原因：低于 11px 的文字、裸 animate-*（无 motion-safe 前缀）、emoji 充当
// 图标曾批量出现，靠人工检查会回流；这三条规则全部可搜索验证，用源码扫描锁住。
// 边界：只扫 web/src 与 web/packages 的 .tsx 源码；hex 字面量的合法边界
// （palette/终端）不在此测；注释里的规则文本不豁免——源码中不应出现这些写法。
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
    else if (entry.name.endsWith('.tsx')) yield p
  }
}

const files = [...ROOTS.flatMap((root) => [...walk(root)])]

test('文字最小 11px：不存在 text-[9px]/text-[10px]/text-[10.5px]', () => {
  const hits = files.flatMap((f) =>
    (readFileSync(f, 'utf8').match(/text-\[(?:9|10|10\.5)px\]/g) ?? []).map((m) => `${f}: ${m}`),
  )
  assert.deepEqual(hits, [])
})

test('禁止裸 animate-*：spin/pulse/bounce/ping 必须 motion-safe: 前缀', () => {
  const hits = files.flatMap((f) =>
    (readFileSync(f, 'utf8').match(/(?<!motion-safe:)animate-(?:spin|pulse|bounce|ping)\b/g) ?? []).map(
      (m) => `${f}: ${m}`,
    ),
  )
  assert.deepEqual(hits, [])
})

test('图标只来自 lucide-react：源码不出现 emoji 图标字形', () => {
  const banned = ['📎', '✅', '❌', '✖', '⚠', '✕']
  const hits = files.flatMap((f) => {
    const text = readFileSync(f, 'utf8')
    return banned.filter((ch) => text.includes(ch)).map((ch) => `${f}: ${ch}`)
  })
  assert.deepEqual(hits, [])
})
