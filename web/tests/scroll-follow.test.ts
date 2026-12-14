// 运行页滚动容器的吸底判定（吸底 / 回到最新的状态机），纯函数。
//
// 这里锁判定规则本身；组件只调用它（装配在 console-wiring 的源码锁里），
// 真实滚动容器里的跟随表现由组件测试与浏览器核对。
//
// 判定按顺序，每条都对着一个实测的失效过程：
// - 贴底优先：离底不到 80px 就是吸底，不论方向。运行中结论文本、吸底条、
//   子会话卡都会变长短，视图贴底时内容缩短，浏览器把 scrollTop 往回夹
//   （实测 254/924 → 218/888，两次离底都是 0）——先判「向上滚」的写法把它
//   当成上滚，6 秒内跟随就停了；离底又是 0，「回到最新」也不出现，操作员
//   看不出跟随已经停了。
// - 贴底带外取消吸底要同时满足「位置变了」和「离底比上一次远」，缺一条都
//   有实测反例：
//   · 只看「位置变小」认不出事实行跳转：那一步先展开（内容多 690px）再滚
//     到目标行，scrollTop 624 → 845 数值变大，离底却 0 → 469px；跳转没被
//     认出，吸底没取消，随后被下一个事件拽回底部。
//   · 只看「离底变远」会把自己的回声当成人滚：启动回放是突发式的，跟随
//     滚动的事件晚到时内容又长了（scrollTop 170 没动、scrollHeight
//     840 → 924，离底 84px），按离底判会把吸底取消掉。
//   · 只拿「离底近不近」直接覆盖吸底状态（最早的写法）：跟随滚动赶上内容
//     刚增长的那一刻位置变了、离底超过 80px 但没有更远，也被当成上滚，
//     实测运行中 16 秒离底从 771px 涨到 1507px 不再跟随。
// - 其余滚动事件不动吸底状态。
// - 没有上一次采样（切换会话后的第一条）时只有贴底规则起作用：切换自身
//   造成的位置跳变不算滚动。
import test from 'node:test'
import assert from 'node:assert/strict'
import { NEAR_BOTTOM_PX, fromBottom, nextPinned } from '../src/console/scroll-follow.ts'

const pos = (scrollTop: number, scrollHeight: number, clientHeight: number) => ({
  scrollTop,
  scrollHeight,
  clientHeight,
})
type Sample = ReturnType<typeof pos>

test('复现：内容变短把 scrollTop 夹回底部不取消吸底（254/924 → 218/888，两次离底 0）', () => {
  // 整页样张模拟运行中的实测序列：① 跟随滚动到底；② 20 毫秒后内容变短
  // 36px，浏览器把 scrollTop 夹到新底部，视图仍在底部。
  const prev = pos(254, 924, 670)
  const afterShrink = nextPinned(nextPinned(true, prev, pos(254, 924, 670)), prev, pos(218, 888, 670))
  assert.equal(afterShrink, true, '② 内容变短 36px、夹回底部、离底 0：保持吸底（不是向上滚）')
  // 被否掉的「先判向上滚、再判贴底」写法在同一条序列上会取消吸底——
  // 这正是它被换掉的原因。对着旧写法锁差别，防止走回去。
  const upwardFirst = (pinned: boolean, prevTop: number | null, p: Sample): boolean => {
    if (prevTop !== null && p.scrollTop < prevTop) return false
    return fromBottom(p) < NEAR_BOTTOM_PX ? true : pinned
  }
  assert.equal(upwardFirst(true, 254, pos(218, 888, 670)), false, '旧写法在这里把夹位置当成向上滚（失效原因）')
})

test('复现：事实行跳转取消吸底（624/1294 → 845/1984，scrollTop 变大、离底 0 → 469px）', () => {
  // 运行中点事实行：那一步先展开（内容多 690px）再滚到目标行。scrollTop
  // 数值变大，离底却变远——跳转也是离开底部，要取消吸底，不然下一个事件
  // 把视图拽回底部。
  assert.equal(nextPinned(true, pos(624, 1294, 670), pos(845, 1984, 670)), false, '跳转：位置变了且离底更远，取消吸底')
  // 对着第 2 轮写法锁差别：它在这里保持吸底（scrollTop 变大不算上滚），
  // 跳转没被认出——这正是它被换掉的原因。
  const scrollUpOnly = (pinned: boolean, prev: Sample | null, p: Sample): boolean => {
    if (prev && p.scrollTop < prev.scrollTop && p.scrollHeight >= prev.scrollHeight) return false
    return fromBottom(p) < NEAR_BOTTOM_PX ? true : pinned
  }
  assert.equal(scrollUpOnly(true, pos(624, 1294, 670), pos(845, 1984, 670)), true, '第 2 轮写法认不出跳转（失效原因）')
})

test('复现：回放回声不取消吸底（170/840 → 170/924，scrollTop 没动、离底 0 → 84px）', () => {
  // 启动回放是突发式的：跟随滚动的事件晚到，派发时内容又长了。位置没动，
  // 是自己的回声不是人滚，不取消吸底。
  assert.equal(nextPinned(true, pos(170, 840, 670), pos(170, 924, 670)), true, '回声：位置没变，保持吸底')
  // 对着「只看离底变远」的写法锁差别：它在同一条序列上取消吸底，把回声
  // 当成人滚——这正是它被否掉的原因。
  const distanceOnly = (pinned: boolean, prev: Sample | null, p: Sample): boolean => {
    if (prev && fromBottom(p) > fromBottom(prev)) return false
    return fromBottom(p) < NEAR_BOTTOM_PX ? true : pinned
  }
  assert.equal(distanceOnly(true, pos(170, 840, 670), pos(170, 924, 670)), false, '只看离底变远的写法把自己的回声当成人滚（失效原因）')
})

test('内容增长引起的滚动事件不取消吸底：scrollTop 变大、离底超过 80px，吸底保持', () => {
  // 吸底跟随自己触发的滚动事件会赶上内容刚增长的那一刻：scrollTop 已随
  // 跟随变大，但 scrollHeight 又长了，离底 600px——覆盖吸底状态的旧写法
  // 在这里取消吸底，之后跟随不会再启动。离底与上一次持平（600px），
  // 「更远」不成立，吸底不动。
  assert.equal(nextPinned(true, pos(2000, 3400, 800), pos(2600, 4000, 800)), true, '跟随滚动 + 内容又长了：位置变了但离底没有更远，不动吸底状态')
  // 跟随落定：贴底，保持吸底。
  assert.equal(nextPinned(true, pos(2600, 4000, 800), pos(3200, 4000, 800)), true, '跟随落定贴底：保持吸底')
})

test('贴底优先：离底不到 80px 就是吸底，不论方向——贴底带内向上滚保持吸底', () => {
  // 贴底带里向上挪一点不离开吸底：先判向上会把带内挪动当成离开底部。
  assert.equal(nextPinned(true, pos(3200, 4000, 800), pos(3190, 4000, 800)), true, '贴底带内向上滚：保持吸底')
  assert.equal(nextPinned(true, pos(3200, 4000, 800), pos(3150, 4000, 800)), true, '贴底带内挪动：保持吸底')
  // 第 1 轮用例保留：未吸底时滚回贴底带内，恢复吸底。
  assert.equal(nextPinned(false, pos(2000, 4000, 800), pos(3200, 4000, 800)), true, '向下滚进贴底带：恢复吸底')
  // scrollHeight = 3200 + 800 + 79：离底正好 79px，贴底带内。
  assert.equal(nextPinned(false, pos(2000, 4000, 800), pos(3200, 3200 + 800 + NEAR_BOTTOM_PX - 1, 800)), true, '离底 79px：恢复吸底')
})

test('离底超过 80px、内容不变、位置上移且离底比上一次远：取消吸底', () => {
  assert.equal(nextPinned(true, pos(3200, 4000, 800), pos(3100, 4000, 800)), false, '向上滚、内容没变短：取消吸底')
  assert.equal(nextPinned(true, pos(3200, 4000, 800), pos(2000, 4000, 800)), false, '向上滚更远：取消吸底')
  // 第 3 轮实测序列：操作员在贴底时上滚 600px 后停住，「回到最新」出现。
  assert.equal(nextPinned(true, pos(624, 1294, 670), pos(24, 1294, 670)), false, '上滚 600px 停住：取消吸底')
})

test('内容变短不动吸底状态：位置上移但内容变短是浏览器夹位置，不是人在滚', () => {
  // 离底超过 80px、scrollTop 变小、scrollHeight 也变小：离底没有比上一次
  // 更远，夹位置不取消吸底。
  assert.equal(nextPinned(true, pos(2000, 4000, 800), pos(1900, 3700, 800)), true, '吸底中、内容变短、位置上移：保持吸底')
  assert.equal(nextPinned(false, pos(2000, 4000, 800), pos(1900, 3700, 800)), false, '未吸底、内容变短、位置上移：保持未吸底')
})

test('内容变短、位置下移、离底超过 80px：保持原状态', () => {
  // scrollTop 变大不算离底更远：两个方向都不动。
  assert.equal(nextPinned(false, pos(1000, 4000, 800), pos(1400, 3600, 800)), false, '未吸底向下滚、内容变短：保持未吸底')
  assert.equal(nextPinned(true, pos(1000, 4000, 800), pos(1400, 3600, 800)), true, '吸底中、内容变短、位置下移：保持吸底')
})

test('其余滚动事件不动吸底状态：向下滚且离底超过 80px，保持原样', () => {
  // 未吸底时向下滚但没到底：「回到最新」继续显示，不提前吸底。
  assert.equal(nextPinned(false, pos(1000, 4000, 800), pos(1400, 4000, 800)), false, '未吸底向下滚、未贴底：保持未吸底')
  // 第 3 轮实测序列：上滚停住后继续下滚（离底 600px → 124px，还没进贴底带）。
  assert.equal(nextPinned(false, pos(24, 1294, 670), pos(500, 1294, 670)), false, '下滚但未贴底：保持未吸底')
})

test('切换会话后第一次滚动事件不和上一个会话比较：没有上一次采样就只有贴底规则起作用', () => {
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
