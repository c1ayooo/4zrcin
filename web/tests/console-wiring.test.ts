// 运行页接线的源码锁：执行会话右栏只有一个过程视图，旧的三页签与被取代的
// 视图、折叠块、派生函数不再出现在源码里。真实布局与滚动行为由验收在整页
// 样张上核对；这里锁的是装配本身（照窄容器测试的源码断言做法）。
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

test('滚动装配：结束的执行会话停在顶部，回到最新只在运行中出现', async () => {
  const source = await read('console/ConsoleView.tsx')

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
