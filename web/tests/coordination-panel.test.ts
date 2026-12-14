// 同实体协调、会话健康建议与跨目标前提的接线锁。三块都是只读提示：不拦派发、
// 不改意图状态、不自动停止。这里只锁装配与措辞边界（照运行页接线的源码断言
// 做法）；真实布局与滚动表现由浏览器逐档宽度核对。
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const read = (rel: string) => readFile(fileURLToPath(new URL(`../src/${rel}`, import.meta.url)), 'utf8')

test('协调面板只在有内容时渲染，并给出有界摘要的总数', async () => {
  const source = await read('components/CoordinationPanel.tsx')

  // 没有投影或三张列表都空时整块不渲染：缺失显示为缺失，不是一个零填充对象。
  assert.match(source, /if \(!coordination \|\| \(entities\.length === 0 && unreconciled\.length === 0 && unknown\.length === 0\)\) \{\s*return null/, '空投影不渲染')
  // 有界列表必须带总数，否则读者会把「这几行」当成账本全量。
  assert.match(source, /entityTotal = coordination\.entity_total \?\? entities\.length/, '实体总数取账本值')
  assert.match(source, /\{entities\.length\}\/\{entityTotal\}/, '显示已显示/总数')
  assert.match(source, /\{unreconciled\.length\}\/\{unreconciledTotal\}/, '未对账动作同样给出总数')
  // 只读边界写在面板上，不靠读者猜。
  assert.match(source, /只读提示，不拦派发/, '面板声明只读')
  // 没有登记实体的在跑意图按未知列出，不从标题推断。
  assert.match(source, /没有登记实体，按未知列出，不从标题推断/, '未知实体不推断')
})

test('概览页接上协调面板与会话健康建议', async () => {
  const source = await read('views/Overview.tsx')

  assert.match(source, /<CoordinationPanel board=\{board\} onOpenIntent=\{onOpenNode\}/, '协调面板接线')
  assert.match(source, /<RunAttentionPanel board=\{board\}/, '会话健康建议接线')
  assert.match(source, /function RunAttentionPanel\(/, '健康建议组件在本页定义')
  // 建议只是提示：组件不存在时整块不渲染，且措辞不承诺自动动作。
  assert.match(source, /只提示，不自动停止/, '健康建议声明只提示')
  assert.match(source, /if \(rows\.length === 0\) return null/, '没有建议时不渲染')
})

test('frontier 行标注跨目标前提，且标明不拦派发', async () => {
  const source = await read('views/Overview.tsx')

  assert.match(source, /f\.premise_out_of_scope\?\.length/, '读取跨目标前提')
  assert.match(source, /跨目标前提：/, '标注措辞')
  assert.match(source, /只作类比参考，不构成本目标证据；不拦派发/, '边界写进标注')
})

test('前端类型带上协调、健康建议与跨目标前提字段', async () => {
  const types = await read('lib/types.ts')

  assert.match(types, /export interface Coordination \{/, '协调类型')
  assert.match(types, /export interface RunAttention \{/, '健康建议类型')
  assert.match(types, /premise_out_of_scope\?: string\[\]/, 'frontier 字段')
  assert.match(types, /coordination\?: Coordination/, 'board 字段')
  assert.match(types, /run_attention\?: RunAttention\[\]/, 'board 字段')
  // 覆盖接口的响应形状也随类型走，页面不自己拼。
  assert.match(types, /export interface CoverageResponse \{/, '覆盖响应类型')
  assert.match(types, /export interface GoalCoverageScope \{/, '覆盖范围类型')
})

test('覆盖接口走控制面，不在前端另算', async () => {
  const api = await read('lib/api.ts')

  assert.match(api, /\/api\/coverage\$\{queryString\(params\)\}/, '覆盖投影接口')
  assert.match(api, /\/api\/goals\/\$\{goalID\}\/coverage/, '目标覆盖范围接口')
  // 投影只呈现：前端不按事实重算覆盖。
  assert.doesNotMatch(api, /computeCoverage|buildCoverage/, '前端不自己算覆盖')
})
