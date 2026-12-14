// 会话页与项目壳其它页共用同一条内容边。
//
// 会话页是全高工作面（Page scroll={false}），Page 只负责滚动容器，不给横向
// 页边；旧实现把两栏直接铺满根壳的 p-3，而页头当时还带着自己的一套 mx
// （窄屏 14px、lg 32px），于是工作区左边缘比页头少缩进一截。
// 现在页边只有根壳的 p-3 + gap-3：页头不写外边距、Page body 不写横向内边距、
// 会话工作面也不写，三者落在同一条线上；工作面本身是一张圆角卡片，滚动与
// 左右分栏都留在卡片内部。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const read = (path: string) => readFile(fileURLToPath(new URL(path, import.meta.url)), 'utf8')

test('the session workspace starts on the page header edges', async () => {
  const source = await read('../src/console/ConsoleView.tsx')
  const page = await read('../src/components/Page.tsx')
  // 页边只有一处：根壳。Page 和工作面都不再各写一套。
  assert.equal(page.includes('pageGutter'), false, 'the shell supplies the one page edge')
  assert.doesNotMatch(source, /\bpageGutter\b/, 'the console adds no private horizontal inset')
  assert.match(source, /className="flex h-full min-h-0 flex-col pt-3"/)
  assert.match(
    source,
    /rounded-xl border border-hairline bg-card shadow-soft @3xl:flex-row/,
    'the two columns share one plain floating card, like the header',
  )
})

test('the workspace card owns the scroll area instead of the page body', async () => {
  const source = await read('../src/console/ConsoleView.tsx')
  // 卡片裁掉圆角外的内容，内部两栏各自滚动；外层不能再把分栏留在没有卡片的
  // 容器上（那正是旧实现的形态）。
  assert.doesNotMatch(source, /flex h-full min-h-0 flex-col @3xl:flex-row/, 'the split must be the card, not a bare row')
  assert.match(source, /overflow-hidden rounded-xl border border-hairline bg-card shadow-soft/)
})
