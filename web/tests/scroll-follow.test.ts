// 运行页滚动容器的吸底判定（吸底 / 回到最新的状态机），纯函数。
//
// 这里锁判定规则本身；组件只调用它（装配在 console-wiring 的源码锁里），
// 真实滚动容器里的跟随表现由组件测试与浏览器核对。
//
// 两个实测的失效过程，规则的顺序就是为它们设计的：
// - 跟随滚动赶上内容刚增长：scrollTop 变大、离底超过 80px，按「离底近不近」
//   直接覆盖吸底状态的写法把吸底当成用户操作取消掉，之后不再恢复（实测
//   运行中 16 秒离底从 771px 涨到 1507px）——所以除两条规则外不动吸底状态。
// - 内容变短时浏览器夹位置：运行中结论文本、吸底条、子会话卡都会变长短，
//   视图贴在底部时内容缩短，浏览器把 scrollTop 往回夹（实测 scrollTop
//   254 → 218、scrollHeight 924 → 888，两次离底都是 0）——先判「向上滚」
//   再判贴底的写法把它当成向上滚，6 秒内跟随就停了；离底又是 0，「回到
//   最新」也不出现，操作员看不出跟随已经停了——所以贴底优先，且只有
//   「位置上移且内容没有变短」才算向上滚。
import test from 'node:test'
import assert from 'node:assert/strict'
import { NEAR_BOTTOM_PX, fromBottom, nextPinned } from '../src/console/scroll-follow.ts'

const pos = (scrollTop: number, scrollHeight: number, clientHeight: number) => ({
  scrollTop,
  scrollHeight,
  clientHeight,
})

test('复现：内容变短把 scrollTop 夹回底部不取消吸底（254/924 → 218/888，两次离底 0）', () => {
  // 整页样张模拟运行中的实测序列：① 跟随滚动到底；② 20 毫秒后内容变短
  // 36px，浏览器把 scrollTop 夹到新底部，视图仍在底部。
  const prev = { scrollTop: 254, scrollHeight: 924 }
  const afterShrink = nextPinned(nextPinned(true, prev, pos(254, 924, 670)), prev, pos(218, 888, 670))
  assert.equal(afterShrink, true, '② 内容变短 36px、夹回底部、离底 0：保持吸底（不是向上滚）')
  // 被否掉的「先判向上滚、再判贴底」写法在同一条序列上会取消吸底——
  // 这正是它被换掉的原因。对着旧写法锁差别，防止走回去。
  const upwardFirst = (pinned: boolean, prevTop: number | null, p: { scrollTop: number; scrollHeight: number; clientHeight: number }): boolean => {
    if (prevTop !== null && p.scrollTop < prevTop) return false
    return fromBottom(p) < NEAR_BOTTOM_PX ? true : pinned
  }
  assert.equal(upwardFirst(true, 254, pos(218, 888, 670)), false, '旧写法在这里把夹位置当成向上滚（失效原因）')
})

test('内容增长引起的滚动事件不取消吸底：scrollTop 变大、离底超过 80px，吸底保持', () => {
  // 吸底跟随自己触发的滚动事件会赶上内容刚增长的那一刻：scrollTop 已随
  // 跟随变大，但 scrollHeight 又长了，离底 600px——覆盖吸底状态的旧写法
  // 在这里取消吸底，之后跟随不会再启动。
  assert.equal(nextPinned(true, { scrollTop: 2000, scrollHeight: 3400 }, pos(2600, 4000, 800)), true, '跟随滚动 + 内容又长了：不动吸底状态')
  // 跟随落定：贴底，保持吸底。
  assert.equal(nextPinned(true, { scrollTop: 2600, scrollHeight: 4000 }, pos(3200, 4000, 800)), true, '跟随落定贴底：保持吸底')
})

test('贴底优先：离底不到 80px 就是吸底，不论方向——贴底带内向上滚保持吸底', () => {
  // 贴底带里向上挪一点不离开吸底：先判向上会把带内挪动当成离开底部。
  assert.equal(nextPinned(true, { scrollTop: 3200, scrollHeight: 4000 }, pos(3190, 4000, 800)), true, '贴底带内向上滚：保持吸底')
  assert.equal(nextPinned(true, { scrollTop: 3200, scrollHeight: 4000 }, pos(3150, 4000, 800)), true, '贴底带内挪动：保持吸底')
  // 第 1 轮用例保留：未吸底时滚回贴底带内，恢复吸底。
  assert.equal(nextPinned(false, { scrollTop: 2000, scrollHeight: 4000 }, pos(3200, 4000, 800)), true, '向下滚进贴底带：恢复吸底')
  // scrollHeight = 3200 + 800 + 79：离底正好 79px，贴底带内。
  assert.equal(nextPinned(false, { scrollTop: 2000, scrollHeight: 4000 }, pos(3200, 3200 + 800 + NEAR_BOTTOM_PX - 1, 800)), true, '离底 79px：恢复吸底')
})

test('离底超过 80px、内容不变、位置上移：取消吸底', () => {
  assert.equal(nextPinned(true, { scrollTop: 3200, scrollHeight: 4000 }, pos(3100, 4000, 800)), false, '向上滚、内容没变短：取消吸底')
  assert.equal(nextPinned(true, { scrollTop: 3200, scrollHeight: 4000 }, pos(2000, 4000, 800)), false, '向上滚更远：取消吸底')
})

test('内容变短不动吸底状态：位置上移但内容变短是浏览器夹位置，不是人在滚', () => {
  // 离底超过 80px、scrollTop 变小、scrollHeight 也变小：向上滚的判定要求
  // 内容没有变短，夹位置不取消吸底。
  assert.equal(nextPinned(true, { scrollTop: 2000, scrollHeight: 4000 }, pos(1900, 3700, 800)), true, '吸底中、内容变短、位置上移：保持吸底')
  assert.equal(nextPinned(false, { scrollTop: 2000, scrollHeight: 4000 }, pos(1900, 3700, 800)), false, '未吸底、内容变短、位置上移：保持未吸底')
})

test('内容变短、位置下移、离底超过 80px：保持原状态', () => {
  // scrollTop 变大不算向上滚，内容变短也不改变状态：两个方向都不动。
  assert.equal(nextPinned(false, { scrollTop: 1000, scrollHeight: 4000 }, pos(1400, 3600, 800)), false, '未吸底向下滚、内容变短：保持未吸底')
  assert.equal(nextPinned(true, { scrollTop: 1000, scrollHeight: 4000 }, pos(1400, 3600, 800)), true, '吸底中、内容变短、位置下移：保持吸底')
})

test('其余滚动事件不动吸底状态：向下滚且离底超过 80px，保持原样', () => {
  // 未吸底时向下滚但没到底：「回到最新」继续显示，不提前吸底。
  assert.equal(nextPinned(false, { scrollTop: 1000, scrollHeight: 4000 }, pos(1400, 4000, 800)), false, '未吸底向下滚、未贴底：保持未吸底')
})

test('切换会话后第一次滚动事件不和上一个会话比较：没有上一次采样就不判向上', () => {
  // 上一会话停在 scrollTop 1507，切到已结束的会话被置到顶部 0：位置骤减
  // 是切换本身，不是用户向上滚——不取消也不吸底，贴底规则照常生效。
  assert.equal(nextPinned(false, null, pos(0, 4000, 800)), false, '第一次滚动事件：保持当前未吸底')
  assert.equal(nextPinned(true, null, pos(100, 4000, 800)), true, '第一次滚动事件：不因位置跳变取消吸底')
  assert.equal(nextPinned(false, null, pos(3200, 4000, 800)), true, '第一次滚动事件且贴底：恢复吸底')
})

test('fromBottom 算离底距离，NEAR_BOTTOM_PX 是贴底带的宽度', () => {
  assert.equal(fromBottom(pos(3200, 4000, 800)), 0)
  assert.equal(fromBottom(pos(3100, 4000, 800)), 100)
  assert.equal(NEAR_BOTTOM_PX, 80)
})
