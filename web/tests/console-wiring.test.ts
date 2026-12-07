// 运行页接线的源码锁：执行会话右栏只有一个过程视图，旧的三页签与被取代的
// 视图、折叠块、派生函数不再出现在源码里。这里只锁装配本身（照窄容器测试
// 的源码断言做法）：真实布局与滚动表现不在源码断言里量，由组件测试与
// 浏览器逐档宽度核对。
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const read = (rel: string) => readFile(fileURLToPath(new URL(`../src/${rel}`, import.meta.url)), 'utf8')

test('运行页只接新过程视图：页签状态、旧视图与旧派生全部消失', async () => {
  const source = await read('console/ConsoleView.tsx')

  // 执行会话右栏的视图选择状态整体删除：没有页签可切。
  assert.doesNotMatch(source, /execView/, '不再读写 console.execView')
  // 新过程视图的接线：props 按视图契约逐个传入。
  assert.match(
    source,
    /<ProcessView process=\{process\} run=\{selectedRun\} facts=\{factsSummary\} events=\{execEvents\} running=\{selectedRun\?\.status === 'running'\} \/>/,
    '新过程视图按契约接线',
  )
  // 被新实现取代的旧视图、折叠块与派生不再出现。
  for (const gone of ['ObservationView', 'EvtBar', 'StepCard', 'PreludeCard', 'ProcessSummaryCard', 'buildObservation', 'ObsTurnCard', 'ObsFacts']) {
    assert.doesNotMatch(source, new RegExp(`\\b${gone}\\b`), `${gone} 已删除`)
  }
  // 子会话卡只在运行中的执行会话里渲染：运行结束后注册表里没有在跑的
  // 实例，这张卡只会占着结论区上方七十像素。
  assert.match(
    source,
    /\{selectedRun\?\.status === 'running' && <SubagentsCard run=\{selectedRun\} \/>\}/,
    '子会话卡只在运行中渲染',
  )
})

test('滚动装配：吸底判定交给纯函数，结束的执行会话停在顶部，回到最新只在运行中出现', async () => {
  const source = await read('console/ConsoleView.tsx')

  // 吸底判定是纯函数（scroll-follow）：只有向上滚取消吸底、贴底恢复、其余
  // 滚动事件不动吸底状态。组件不再自己拿「离底是否不到 80px」覆盖吸底——
  // 那会把跟随滚动赶上内容增长的那一瞬间当成用户操作，吸底中途取消后不再
  // 恢复（实测运行中 16 秒离底从 771px 涨到 1507px）。
  assert.match(source, /nextPinned\(/, '吸底判定调用 scroll-follow 的纯函数')
  // 切换会话后第一次滚动事件不和上一个会话的滚动采样比较。
  assert.match(source, /prevScrollRef\.current = null/, '切换会话时清掉上一次滚动采样')
  // 吸底时跟随的内容增长有两处来源：事件流（flowLength）与事实摘要
  // （factsSummary，执行者登记了新事实时事实列表长高）。
  assert.match(source, /\[flowLength, factsSummary,/, '跟随效果把事实摘要列为来源之一')
  // 选中已结束的执行会话：滚到顶部并取消吸底，内容陆续到达也留在顶部。
  assert.match(source, /pinnedRef\.current = false/, '取消吸底')
  assert.match(source, /el\.scrollTop = 0/, '滚到顶部')
  // 「回到最新」只在运行中的会话里出现：结束的会话停在顶部读结论，没有
  // 「最新」可回。
  assert.match(
    source,
    /\{showJump && \(selected\.kind === 'commander' \|\| selectedRun\?\.status === 'running'\) && \(/,
    '回到最新只在运行中出现',
  )
})

test('事实摘要跟随选中的意图：键随结果返回、键进轮询依赖、只采用一致的数据', async () => {
  const source = await read('console/ConsoleView.tsx')

  // 轮询的第三个参数是依赖：意图 ID 在里面，切换会话立即触发加载。此前
  // 不传依赖时钩子只在挂载时加载一次，切换会话后最长 8 秒显示的还是上一个
  // 会话的事实，「事实 a/total」迟迟不变（照 Traffic / Evidence 的现成做法）。
  assert.match(source, /8000,\s*\n\s*\[selectedIntentID\],/, '意图详情轮询把意图 ID 写进依赖')
  // 加载函数把意图 ID 随结果一起返回，视图只采用键与当前选中意图一致的
  // 数据：旧会话晚到的返回不给新会话当事实。
  assert.match(source, /intentID !== selectedIntentID/, '键不一致的轮询返回不采用')
})
