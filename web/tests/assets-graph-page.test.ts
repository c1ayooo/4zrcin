// 资产页改为「关系画布 + 侧栏清单」后的源码锁。
//
// 失败原因（两段历史都登记在案）：第一版星点画布把服务、端口、URL 压成小色
// 点，操作员读不了数据行，被换成大卡；大卡又把 IP 与它的域名拆在两张卡里，
// 对应关系看不见。现在的形态是画布只承载结构（从属边 + 解析边），数据行全
// 部留在侧栏清单——画布不许吞数据，清单行必须仍渲染端口与 URL 全文。
// 边界：派生摘要只读服务端 attrs，缺项不补空话；点节点与点行走同一个详情。
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const read = (rel: string) => readFile(fileURLToPath(new URL(`../src/${rel}`, import.meta.url)), 'utf8')

test('左画布右清单两栏：画布承载结构，清单逐行可读', async () => {
  const source = await read('views/AssetsGraph.tsx')
  assert.match(source, /<AssetCanvas/, '画布组件挂载')
  assert.match(source, /data-testid="asset-list"/, '侧栏清单是独立容器')
  assert.match(source, /assetRowMeta\(c\)/, '清单行的派生摘要来自卡片模型函数')
  assert.match(source, /rowButtonClass \+ ' pl-7'/, '下级行缩进在根行之下')
  assert.match(source, /title=\{m\.url\}/, 'URL 原文进 title，行内仍渲染全文')
  assert.match(source, /m\.meta && <span/, '端口与服务名只在有值时出现')
  assert.match(source, /assetCorrespondence\(shownGroups\)/, '解析对应从过滤后的分组推导')
})

test('查询与覆盖筛选在画布与清单同时生效，详情仍走现有接口', async () => {
  const source = await read('views/AssetsGraph.tsx')
  assert.match(source, /aria-label="搜索资产"/, '搜索框可被读屏定位')
  assert.match(source, /api\.assetSearch\(query\)/, '搜索走现有查询接口')
  assert.match(source, /groupVisibleUnderChip\(chip, groups\)/, '覆盖筛选沿用资产库契约')
  assert.match(source, /searchIDs\.has\(c\.id\)/, '查询结果同时筛画布与清单')
  assert.match(source, /api\.assetDetail\(id\)/, '点节点与点行走同一个详情接口')
  assert.match(source, /ASSET_LIBRARY_CHIPS\.filter\(\(c\) => c\.id !== 'candidates'\)/, '候选不混进资产页')
})

test('页面不写死资产字段，也没有假进度', async () => {
  const source = await read('views/AssetsGraph.tsx')
  assert.doesNotMatch(source, /Math\.random|setInterval|setTimeout|#[0-9a-fA-F]{3,8}\b/, '不造数据也不写死颜色')
})

test('画布组件：token 取色、无 rAF 粒子、命中测试开详情', async () => {
  const source = await read('components/AssetCanvas.tsx')
  assert.match(source, /useGraphPalette\(\)/, '画布颜色走 token 调色板（§10 唯一合法姿势）')
  assert.doesNotMatch(source, /requestAnimationFrame|#[0-9a-fA-F]{3,8}\b/, '无装饰粒子层、无色值字面量')
  assert.match(source, /layoutAssetGraph\(groups/, '布局是确定性纯函数')
  assert.match(source, /resolutionEdges/, '解析边单独返回、虚线渲染')
  assert.match(source, /setLineDash\(dashed \? \[5, 4\] : \[\]\)/, '解析边是虚线')
  assert.match(source, /hitNode/, '命中测试存在')
  assert.match(source, /onOpen\(hit\.id\)/, '点节点开详情')
  assert.match(source, /if \(Math\.abs\(e\.clientX - d\.px\) \+ Math\.abs\(e\.clientY - d\.py\) > 4\) return/, '拖拽位移超过阈值不算点击')
  assert.match(source, /data-testid="asset-canvas-reset"/, '复位视角按钮存在')
})
