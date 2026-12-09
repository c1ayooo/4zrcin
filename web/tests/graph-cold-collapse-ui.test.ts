// 折叠冷节点开关的源码级契约（对照 ui-conventions.test.ts 的源码扫描写法）。
// 失败原因：这个开关在筛选卡里与其它「画什么」开关并排，写法若漂移——
// 丢了 aria-label 或换了持久化键名风格——读屏与偏好持久化会静默失效；
// 这些都能在源码上搜出来，用源码锁住。
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const read = (path: string) => readFileSync(new URL(path, import.meta.url), 'utf8')

test('筛选卡里有折叠冷节点开关，且带 aria-label「折叠冷节点」', () => {
  const source = read('../src/components/graph/GraphFilters.tsx')
  assert.ok(source.includes('aria-label="折叠冷节点"'), '开关缺 aria-label')
  assert.ok(source.includes('折叠冷节点'), '筛选卡没有开关文案')
  // 开关是受控 checkbox：状态与回调都来自 props，不悄悄落本地 state。
  assert.ok(source.includes('checked={collapseCold}'), '开关不是受控的')
  assert.ok(source.includes('onToggleCollapseCold(e.target.checked)'), '开关变化没有上报')
})

test('折叠开关的持久化键与现有图谱偏好同一风格，默认关', () => {
  const source = read('../src/components/graph/GraphPanel.tsx')
  assert.ok(source.includes("localStorage.getItem('graph.coldCollapsedOn')"), '持久化键不在 graph.* 风格上')
  assert.ok(source.includes("=== '1'"), '读取口径不是「只有显式 1 才开」，默认会变成开')
  assert.ok(source.includes('collapseColdNodes(built)'), '开启时没有在视图模型层折叠')
})

test('图例只在折叠数大于 0 时显示「已折叠 N 个」', () => {
  const source = read('../src/components/graph/GraphLegend.tsx')
  assert.ok(source.includes('foldedCount > 0'), '为 0 时没有隐藏折叠计数')
  assert.ok(source.includes('已折叠'), '图例没有折叠计数文案')
})
