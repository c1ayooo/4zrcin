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

  // 吸底判定是纯函数（scroll-follow）：贴底带内吸底不论方向；贴底带外
  // 位置变了且离底比上一次远才取消；其余滚动事件不动吸底状态。组件不自己
  // 拿「离底是否不到 80px」覆盖吸底——那会把跟随滚动赶上内容增长的那一
  // 瞬间当成用户操作，吸底中途取消后不再恢复（实测运行中 16 秒离底从
  // 771px 涨到 1507px）。
  assert.match(source, /nextPinned\(/, '吸底判定调用 scroll-follow 的纯函数')
  // 切换会话后第一次滚动事件不和上一个会话的滚动采样比较。
  assert.match(source, /prevScrollRef\.current = null/, '切换会话时清掉上一次滚动采样')
  // 吸底时跟随的内容增长有两处来源：事件流（flowLength）与事实摘要
  // （factsSummary，执行者登记了新事实时事实列表长高）。
  assert.match(source, /\[flowLength, factsSummary,/, '跟随效果把事实摘要列为来源之一')
  // 跟随放在布局副作用里：让「内容变长」和「贴底」在同一个任务里完成，
  // 滚动事件看不到「内容长了但还没跟随」的中间态（普通副作用下实测第三条
  // 滚动事件就是这个中间态）。
  const follow = /useLayoutEffect\(\(\) => \{([\s\S]*?)\}, \[flowLength/.exec(source)
  assert.ok(follow, '跟随是布局副作用')
  // 跟随前先取当前位置过一遍判定：滚动事件要到下一帧才派发，操作员刚上滚、
  // 事件还没派发时来了新内容，不看当前位置就会把视图拽回去（实测上滚
  // 600px 后 300 毫秒内回到底部）。
  assert.match(follow[1], /nextPinned\(/, '跟随前先判定')
  assert.match(follow[1], /nextPinned\([\s\S]*?scrollToLatest\(\)/, '仍然吸底才滚到底')
  // 已结束的执行会话不跟随：切过去那一刻内容只有一屏高（离底 0），贴底
  // 规则会把它判成吸底，回放到达就被拽到底部（实测 scrollTop
  // 0 → 437 → 761 → 1128）。运行状态后来变成 running 时由按状态触发的
  // 副作用恢复吸底。
  assert.match(
    source,
    /const finishedExec = selected\.kind === 'exec' && selectedRun !== undefined && selectedRun\.status !== 'running'/,
    '已结束的执行会话：执行会话且运行状态不是 running',
  )
  assert.match(follow[1], /finishedExec\) return/, '已结束的执行会话提前返回，回放到达也留在顶部')
  // 选中已结束的执行会话：滚到顶部并取消吸底（经 setPinned，锚定同时
  // 交还浏览器），内容陆续到达也留在顶部。
  assert.match(source, /setPinned\(false\)/, '取消吸底')
  assert.match(source, /el\.scrollTop = 0/, '滚到顶部')
  // 「回到最新」只在运行中的会话里出现：结束的会话停在顶部读结论，没有
  // 「最新」可回。
  assert.match(
    source,
    /\{showJump && \(selected\.kind === 'commander' \|\| selectedRun\?\.status === 'running'\) && \(/,
    '回到最新只在运行中出现',
  )
})

test('吸底写入收敛在 setPinned：写状态的同时切滚动容器的 overflow-anchor', async () => {
  const source = await read('console/ConsoleView.tsx')

  // 写吸底状态的唯一入口：setPinned 写 pinnedRef 的同时把滚动容器的
  // overflow-anchor 设成 none（吸底）/ auto（取消吸底）。浏览器的滚动锚定
  // 默认会在内容变化时自己挪位置补偿，吸底判定（nextPinned）分不出它和
  // 人滚的——长回放启动时实测，刚贴到底 scrollTop 402，17 毫秒后位置自己
  // 变成 406，而那次提交内容长了 625px，「位置变了且离底变远」成立，跟随
  // 被当成上滚取消。吸底期间贴底由页面负责，锚定必须关掉；这个开关若不在
  // 同一处，任何只写 pinnedRef 的路径都会让锚定状态和吸底状态脱节。
  const setPinned = /const setPinned = \(value: boolean\) => \{([\s\S]*?)\n  \}/.exec(source)
  assert.ok(setPinned, '吸底状态经 setPinned 写入')
  assert.match(setPinned[1], /pinnedRef\.current = value/, 'setPinned 写吸底状态')
  assert.match(setPinned[1], /overflowAnchor = value \? 'none' : 'auto'/, 'setPinned 同时设 overflow-anchor')
  // 其余地方只读不写（判定、跟随、「回到最新」都是读）：赋值只允许
  // setPinned 内部这一处。
  const writes = source.match(/pinnedRef\.current\s*=[^=]/g) ?? []
  assert.equal(writes.length, 1, 'pinnedRef.current 的赋值只有 setPinned 内部这一处')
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
