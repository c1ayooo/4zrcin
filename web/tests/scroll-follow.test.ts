// 运行页滚动容器的吸底判定（吸底 / 回到最新的状态机），纯函数。
//
// 这里锁判定规则本身；组件只调用它（装配在 console-wiring 的源码锁里），
// 真实滚动容器里的跟随表现由组件测试与浏览器核对。
//
// 失效过程的复现时间线：运行中的会话吸底跟随，事件追加让 scrollHeight 增长，
// 跟随滚动落定前的那次滚动事件里离底已超过 80px——按「离底近不近」直接
// 覆盖吸底状态的旧写法在这里把吸底取消掉，跟随从此不再恢复（实测：运行中
// 16 秒离底从 771px 涨到 1507px）。新规则：
// - 只有向上滚（这次 scrollTop 比上一次小）取消吸底；
// - 贴底（离底不到 80px）恢复吸底；
// - 其余滚动事件不动吸底状态（向下滚、内容增长引起的滚动都算）。
import test from 'node:test'
import assert from 'node:assert/strict'
import { NEAR_BOTTOM_PX, fromBottom, nextPinned } from '../src/console/scroll-follow.ts'

const pos = (scrollTop: number, scrollHeight: number, clientHeight: number) => ({
  scrollTop,
  scrollHeight,
  clientHeight,
})

test('内容增长引起的滚动事件不取消吸底：scrollTop 变大、离底超过 80px，吸底保持', () => {
  // 失效原因：每次滚动事件都拿「离底是否不到 80px」直接覆盖吸底状态。
  // 吸底跟随自己触发的滚动事件会赶上内容刚增长的那一刻：scrollTop 已随
  // 跟随变大，但 scrollHeight 又长了，离底 600px——旧写法在这里取消吸底，
  // 之后跟随不会再启动，离底一路涨到 1507px。
  assert.equal(nextPinned(true, 2000, pos(2600, 4000, 800)), true, '跟随滚动 + 内容又长了：不动吸底状态')
  // 跟随落定：贴底，保持吸底。
  assert.equal(nextPinned(true, 2600, pos(3200, 4000, 800)), true, '跟随落定贴底：保持吸底')
})

test('只有向上滚取消吸底：scrollTop 比上一次小就算贴底带内也取消', () => {
  assert.equal(nextPinned(true, 3200, pos(3150, 4000, 800)), false, '向上滚，离底还远：取消吸底')
  assert.equal(nextPinned(true, 3200, pos(3190, 4000, 800)), false, '向上滚，还在贴底带内：也取消吸底（向上优先）')
})

test('贴底恢复吸底：回到离底 80px 以内的滚动事件重新吸底', () => {
  assert.equal(nextPinned(false, 2000, pos(3200, 4000, 800)), true, '向下滚进贴底带：恢复吸底')
  // scrollHeight = 3200 + 800 + 79：离底正好 79px，贴底带内。
  assert.equal(nextPinned(false, 2000, pos(3200, 3200 + 800 + NEAR_BOTTOM_PX - 1, 800)), true, '离底 79px：恢复吸底')
})

test('其余滚动事件不动吸底状态：向下滚且离底超过 80px，保持原样', () => {
  // 未吸底时向下滚但没到底：「回到最新」继续显示，不提前吸底。
  assert.equal(nextPinned(false, 1000, pos(1400, 4000, 800)), false, '未吸底向下滚、未贴底：保持未吸底')
})

test('切换会话后第一次滚动事件不和上一个会话的位置比较：没有上一次位置就不判向上', () => {
  // 上一会话停在 scrollTop 1507，切到已结束的会话被置到顶部 0：位置骤减
  // 是切换本身，不是用户向上滚——不取消吸底状态（这里保持切换效果设定的
  // 未吸底），也不因位置跳变吸底。
  assert.equal(nextPinned(false, null, pos(0, 4000, 800)), false, '第一次滚动事件：保持当前未吸底')
  assert.equal(nextPinned(true, null, pos(100, 4000, 800)), true, '第一次滚动事件：不因位置跳变取消吸底')
  // 贴底规则照常生效。
  assert.equal(nextPinned(false, null, pos(3200, 4000, 800)), true, '第一次滚动事件且贴底：恢复吸底')
})

test('fromBottom 算离底距离，NEAR_BOTTOM_PX 是贴底带的宽度', () => {
  assert.equal(fromBottom(pos(3200, 4000, 800)), 0)
  assert.equal(fromBottom(pos(3100, 4000, 800)), 100)
  assert.equal(NEAR_BOTTOM_PX, 80)
})
