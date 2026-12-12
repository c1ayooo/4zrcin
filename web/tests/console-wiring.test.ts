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
  // （factsSummary，executor登记了新事实时事实列表长高）。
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

test('没有执行会话的意图：左栏卡片走选中态，右栏有意图视图分支，深链可达，不连事件流也不跟随', async () => {
  const source = await read('console/ConsoleView.tsx')

  // 左栏：没有执行会话的意图（不论分组）渲染成与有会话卡片同结构的卡片，
  // 条目经 selectSession 选中意图视图；整卡点开抽屉的分支与抽屉组件整体
  // 删除。
  assert.match(
    source,
    /selectSession\(\{ kind: 'intent', intentID: intent\.id \}\)/,
    '没有执行会话的卡片条目选中意图视图',
  )
  assert.doesNotMatch(source, /setDrawerIntentID/, '抽屉状态已删除')
  assert.doesNotMatch(source, /\bIntentDrawer\b/, '抽屉组件已删除')
  // Selection 有第三种：意图选中态。
  assert.match(source, /\{ kind: 'intent'; intentID: string \}/, 'Selection 含意图选中态')
  // 右栏：意图选中态有自己的装配分支（页头与正文卡片）；页头状态标签取
  // 所在分组的状态标签，不再写死「已放弃」。
  assert.match(source, /selected\.kind === 'intent'/, '右栏有意图选中态分支')
  assert.match(source, /GROUP_LABEL\[groupOfIntent\(/, '页头状态标签用所在分组的状态标签')
  // 输入框对意图选中态禁用并给出专属占位文字。
  assert.match(source, /意图只读/, '输入框占位文字')
  // 事件流：这种选中态不连任何 run 的流——activeStreamRunID 只在commander
  // 选中态取刚发出的回合（send 返回的 run id，先于 runs 轮询）或最新回合。
  assert.match(
    source,
    /selected\.kind === 'commander'\s*\n?\s*\?\s*\(sentRunID \?\? newestRound\?\.id \?\? null\)/,
    '意图选中态不连事件流，commander 优先接刚发出的回合',
  )
  // 深链：?intent= 意图有执行会话时照旧选中会话；没有执行会话就选中意图
  // 视图，不再判断状态。
  assert.match(
    source,
    /if \(g\.runs\.length\) setSelected\(\{ kind: 'exec', runID: g\.runs\[0\]\.id \}\)\n\s*else setSelected\(\{ kind: 'intent', intentID \}\)/,
    '深链没有执行会话时选中意图视图',
  )
  assert.doesNotMatch(source, /g\.intent\.status === 'dropped'/, '深链不再判断状态')
  // 滚动：与已结束的执行会话相同——选中时滚到顶部，跟随副作用提前返回，
  // 内容陆续到达也留在顶部；「回到最新」不出现（selectedRun 为空已保证）。
  const follow = /useLayoutEffect\(\(\) => \{([\s\S]*?)\}, \[flowLength/.exec(source)
  assert.ok(follow, '跟随是布局副作用')
  assert.match(follow[1], /selected\.kind === 'intent' \|\| finishedExec\) return/, '意图选中态不跟随')
  const onSwitch = /prevScrollRef\.current = null([\s\S]*?)requestAnimationFrame\(scrollToLatest\)/.exec(source)
  assert.ok(onSwitch, '切换会话的副作用可定位')
  assert.match(onSwitch![1], /selected\.kind === 'intent'/, '选中意图视图滚到顶部且取消吸底')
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

test('深链只应用一次：轮询换来新快照也不重选，手动选择接管地址', async () => {
  const source = await read('console/ConsoleView.tsx')

  // 复现（2026-12-10）：?run= 直达某个执行会话 → 点开commander读记录 →
  // runs 5 秒轮询换来新快照（事件数、运行状态变了），旧实现每次都按地址
  // 重放一遍深链，选中态被拽回地址里那个执行会话。深链是进入页面的定位，
  // 不是持续规则：同一个地址只应用一次。
  const effect = /const deepLinkKey = ([^\n]+)\n  const appliedDeepLink = useRef\(''\)\n  useEffect\(\(\) => \{\n    if \(appliedDeepLink\.current === deepLinkKey\) return\n([\s\S]*?)\n  \}, \[([^\]]*)\]\)/.exec(
    source,
  )
  assert.ok(effect, '深链副作用可定位')
  assert.match(effect![1], /params\.toString\(\)/, '深链键取地址查询串')
  assert.match(effect![1], /participantID/, '深链键含参与者参数')
  assert.match(effect![3], /deepLinkKey/, '深链键进副作用依赖')
  assert.doesNotMatch(effect![3], /params\.toString\(\)/, '依赖不再直接用查询串')
  // 每个完成定位的分支都要把该键记为已应用；找不到目标（数据还没到）不记，
  // 留待下一次数据更新重试一次。
  const marks = effect![2].match(/appliedDeepLink\.current = deepLinkKey/g) ?? []
  assert.ok(marks.length >= 5, `每个分支都记录已应用（run/session/intent/participant/无参数），实际 ${marks.length}`)

  // 手动选中会话：清掉地址里的四个深链参数（保留 view 等其余参数），并把
  // 去参后的键记为已应用；否则刷新、前进后退或被下一次数据变化再拽回去。
  const takeover = /const selectSession = \(next: Selection\) => \{([\s\S]*?)\n  \}/.exec(source)
  assert.ok(takeover, '选中会话的入口可定位')
  for (const key of ['run', 'session', 'intent', 'participant']) {
    assert.match(takeover![1], new RegExp(`'${key}'`), `手动选择清掉 ${key} 参数`)
  }
  assert.match(takeover![1], /appliedDeepLink\.current =/, '手动选择把去参后的键记为已应用')
  assert.match(takeover![1], /navigate\([\s\S]*?, true\)/, '写地址用 replace，不新增历史条目')
})

test('意图建议卡只承诺确认做的事：确认即派发，起不来才入队', async () => {
  // 复现（2026-12-11）：按钮曾叫「确认下发」，确认后写「已确认下发 / 等待
  // executor认领」，但确认只把草案放进待派发队列，派不派是commander决策轮的
  // 事。操作员确认三条、看着空位却没一条开跑（实测还等了 2 分钟），以为
  // 派发坏了。现在确认就是派发决定：服务器在同一个请求里起跑，回执如实
  // 说「已派发」或「暂未起跑：原因」。
  const source = await read('console/ConsoleView.tsx')

  assert.doesNotMatch(source, /确认下发|等待executor认领|是否派发由commander决定/, '文案不再把派发推给commander')
  assert.match(source, /const ADOPTED_DISPATCHED = '已确认，已派发'/, '派发回执只有一份')
  assert.match(source, /const ADOPTED_QUEUED = '已确认，暂未起跑：'/, '排队回执只有一份')
  assert.match(source, /out\.dispatched \? ADOPTED_DISPATCHED : `\$\{ADOPTED_QUEUED\}\$\{out\.reason \?\? ''\}`/, '回执按服务器的派发结果分两种')
  assert.match(source, /if \(out\.dispatched && out\.run_id\) selectSession\(\{ kind: 'exec', runID: out\.run_id \}\)/, '派发后跟着看这轮执行')
  assert.match(source, /\n\s+确认并派发\n\s+<\/button>/, '按钮写明确认即派发')
  assert.match(source, /意图建议 · 已确认'/, '卡片的已确认态')
  assert.match(source, /<DraftCard[\s\S]{0,220}note=\{adoptedNote\}/, '卡片与卡片移走后那一行用同一份回执')
})
