// 添加执行器弹窗的宽度约束（2026-12-11 实测回归）。
// 失败原因：一键接入命令是一行超长文本，`pre` 的 min-content 会把 Dialog 的
// auto 网格轨道撑到命令宽度（实测 3966px）。DialogContent 自身是 fixed + w-full，
// 视觉上仍显示 672px，于是轨道里的字段全被拉宽、分段控件的居中文字被推到弹窗
// 可视区之外——截图里只剩空白色块，DOM 里文字仍在（点击也仍然有效），很难从
// 无障碍树发现。
// 边界：这里只锁两处必要的宽度约束（Dialog 轨道 minmax(0,1fr) + 正文 min-w-0），
// 不测命令文本长度，也不要求命令换行——命令必须保持一行可复制。
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const source = readFileSync(new URL('../src/components/AddExecutorDialog.tsx', import.meta.url), 'utf8')

test('添加执行器弹窗的网格轨道不会随部署命令一起变宽', () => {
  assert.match(
    source,
    /<DialogContent[^>]*grid-cols-\[minmax\(0,1fr\)\]/,
    'DialogContent 必须把轨道钉成 minmax(0,1fr)，否则超长命令会撑宽整列',
  )
  assert.match(
    source,
    /<div className="min-w-0 space-y-4">/,
    '正文容器必须 min-w-0，滚动容器的 min-content 不应传递给 Dialog 轨道',
  )
})

test('接入命令预览自己滚动，不撑宽弹窗', () => {
  const pre = source.match(/<pre className="([^"]*)"/)
  assert.ok(pre, '应保留一键接入命令的 pre')
  assert.match(pre[1], /\boverflow-auto\b/)
  assert.match(pre[1], /\bzrcin-scroll\b/)
})
