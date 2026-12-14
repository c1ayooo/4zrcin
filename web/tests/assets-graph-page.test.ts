// 资产页改为按根资产分卡后的源码锁。
//
// 失败原因：星点画布把服务、端口、URL 压成小色点，操作员要读的是「这个根
// 资产派生了什么」；画布再漂亮也不能替代分行清单。边界：卡片只展开服务端
// attrs 里真实存在的字段，未知类型不冒名也不丢行，点击仍走 assetDetail。
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const read = (rel: string) => readFile(fileURLToPath(new URL(`../src/${rel}`, import.meta.url)), 'utf8')

test('一卡一根资产：卡内按派生类型分节，标题与每行都能开详情', async () => {
  const source = await read('views/AssetsGraph.tsx')
  assert.match(source, /<Article|AssetCardView/, '卡片是独立组件')
  assert.match(source, /card\.sections\.map\(\(section\)/, '按派生类型分节')
  assert.match(source, /border-t border-hairline pt-3 first:border-t-0 first:pt-0/, '沿用图谱节点详情卡的分节线')
  assert.match(source, /派生服务[\s\S]{0,160}card\.services/, '派生服务计数来自卡片模型')
  assert.match(source, /端口[\s\S]{0,120}card\.ports/, '端口计数来自 attrs')
  assert.match(source, /URL[\s\S]{0,120}card\.urls/, 'URL 计数来自 attrs')
  assert.match(source, /onClick=\{\(\) => onOpen\(card\.root\.id\)\}/, '根资产标题开详情')
  assert.match(source, /onClick=\{\(\) => onOpen\(row\.id\)\}/, '派生行开同一个详情')
  assert.doesNotMatch(source, /<canvas|createRadialGradient|quadraticCurveTo/, '星点画布已移除')
})

test('查询与覆盖筛选在卡片层生效，详情仍走现有接口', async () => {
  const source = await read('views/AssetsGraph.tsx')
  assert.match(source, /aria-label="搜索资产"/, '搜索框可被读屏定位')
  assert.match(source, /api\.assetSearch\(query\)/, '搜索走现有查询接口')
  assert.match(source, /groupVisibleUnderChip\(chip, groups\)/, '覆盖筛选沿用资产库契约')
  assert.match(source, /searchIDs\.has\(c\.id\)/, '查询结果筛到卡内行')
  assert.match(source, /api\.assetDetail\(id\)/, '详情仍走事实来源接口')
  assert.match(source, /ASSET_LIBRARY_CHIPS\.filter\(\(c\) => c\.id !== 'candidates'\)/, '候选不混进根资产卡')
})

test('页面不写死资产字段，也没有假进度', async () => {
  const source = await read('views/AssetsGraph.tsx')
  assert.match(source, /row\.url[\s\S]{0,120}title=\{row\.url\}/, 'URL 原文进 title')
  assert.match(source, /row\.meta && <span/, '端口与服务名只在有值时出现')
  assert.doesNotMatch(source, /Math\.random|setInterval|setTimeout|#[0-9a-fA-F]{3,8}\b/, '不造数据也不写死颜色')
})
