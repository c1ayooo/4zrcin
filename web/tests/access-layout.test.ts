// 访问与交接页的页边与节奏必须和项目壳其它页一致。
//
// 旧实现把内容包在 `mx-auto max-w-[1200px] space-y-5 pb-6` 里：宽屏时内容
// 居中出现，左边缘比页头标题多缩进几百像素；底部又多出 24px。横向页边只有
// 外壳的 p-3 + gap-3 一处，Page 滚动容器只给上下留白，页面只负责块间距。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const accessSource = () => readFile(
  fileURLToPath(new URL('../src/views/Access.tsx', import.meta.url)),
  'utf8',
)

/** 注释里可以提页边（解释为什么不再自己补），这里只看代码。 */
const withoutComments = (source: string) => source.replace(/\/\*[\s\S]*?\*\//g, '')

test('the access page starts on the same left edge as its header', async () => {
  const source = withoutComments(await accessSource())
  assert.doesNotMatch(source, /mx-auto max-w-\[1200px\]/, 'a centered max-width leaves the header behind on wide screens')
  assert.doesNotMatch(source, /\bpageGutter\b/, 'the shell supplies the horizontal edge; a page must not add one')
  assert.doesNotMatch(source, /\bpb-6\b/, 'Page body already pads the bottom')
})

test('the access page uses the shared 16px block rhythm', async () => {
  const source = await accessSource()
  assert.match(source, /<div className="space-y-4">/)
  assert.doesNotMatch(source, /space-y-5/, '20px breaks the shared scale used by 项目文档/规则库')
})
