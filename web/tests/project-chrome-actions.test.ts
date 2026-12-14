// 项目页头动作的分层（2026-12-12）：
//
// 失败原因一：页头曾把「收口 / 追加目标 / 跑一轮」无条件塞进一个「更多」弹层。
// 常态下只有一个可执行（运行中 = 跑一轮），页头因此多出只有一项的菜单，触发
// 按钮还随状态出现/消失，相邻按钮跟着位移。
// 失败原因二：「跑一轮」没有带来任何新输入——它只发 `Wake("operator")`，在账本
// 没变化时强制多跑一个模型回合；而循环本来就会在账本变化、心跳、重试、指挥官
// 截止时间与重启/继续时唤醒。按钮的可见条件也没有检查是否已有回合在跑。
// 边界：锁的是「哪些动作留在页头、哪些进更多、还有没有强制空跑入口」；暂停/继续
// 与新建意图的行为不变。
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'

const shell = () => readFile(fileURLToPath(new URL('../src/views/GraphView.tsx', import.meta.url)), 'utf8')

test('跑一轮不再出现在页头，也不再调用强制唤醒', async () => {
  const source = await shell()
  assert.doesNotMatch(source, /key: 'run-round'/, '页头不再登记跑一轮')
  assert.doesNotMatch(source, /label: '跑一轮'/, '页头不再出现跑一轮文案')
  assert.doesNotMatch(source, /api\.decide\(/, '页头不再请求强制决策轮')
  assert.doesNotMatch(source, /function decideRound/, '强制决策轮的处理器一并删除')
})

test('更多是唯一稳定的收拢入口，装的是跳转与暂停态动作', async () => {
  const source = await shell()
  assert.match(source, /const moreActions: \{/, '动作汇总成一份清单')
  assert.match(source, /key: 'closeout'/, '收口动作在清单里')
  assert.match(source, /key: 'append-goal'/, '追加目标在清单里')
  assert.match(source, /key: 'situation'/, '运行态势跳转在清单里')
  assert.match(source, /key: 'project-settings'/, '项目设置跳转在清单里')
  // 触发按钮不随动作数量切换形态：清单非空就渲染同一个「更多」。
  assert.match(source, /\{moreActions\.length > 0 && \(\s*<Popover>/, '更多只按清单是否为空决定渲染')
  assert.doesNotMatch(source, /moreActions\.length > 1/, '不再按数量切换成直出按钮')
})

test('常用状态控制在页头直出，不藏进更多', async () => {
  const source = await shell()
  assert.match(source, /aria-label=\{paused \? \(?commanderStoodBy \? '继续当前目标' : '继续项目'/, '暂停/继续直出')
  assert.match(source, /aria-label="新建意图"/, '新建意图直出')
  // 旧的图标式运行态势入口已经并入更多，不再单独占一个页头位置。
  assert.doesNotMatch(source, /aria-label="运行态势"/, '运行态势不再单放一个图标按钮')
})
