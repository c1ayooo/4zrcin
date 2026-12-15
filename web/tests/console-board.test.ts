// 卡尔曼工单 08：控制台的待派发意图行前提可靠性标注、共享现场的翻转清单与
// 决策轮序列。
//
// 失败场景（规格 Problem 2/3）：一条旧否定事实被当成确定的前提，规划据此拒绝
// 补意图（ctf-swarm-observations.md:86）；「这一轮有没有新信息」面板与停手线各
// 说各话。这里的底线：单次观察永远不读成已确认/已核验；没有标注（键缺席）就
// 不渲染标注行；翻转清单按观察时间列出两条事实、走界面现成的事实打开方式；
// 未测量的运行数不被读成零产出。
import { after, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import react from '@vitejs/plugin-react-swc'
import { createTestServer } from './helpers/vite.ts'
import {
  ageText,
  flipHead,
  premiseMark,
  roundAt,
} from '../src/lib/kalman.ts'
import type { AttemptRow, PremiseFlip, PremiseNote, RoundCell } from '../src/lib/types.ts'

// ---- 夹具 ----

const note = (over: Partial<PremiseNote>): PremiseNote =>
  ({ fact: 'f_a', ...over }) as PremiseNote

const flip = (over: Partial<PremiseFlip>): PremiseFlip =>
  ({
    key: '10.0.0.1|http|/admin|',
    host: '10.0.0.1',
    selector_kind: 'http',
    selector: '/admin',
    results: [],
    ...over,
  }) as PremiseFlip

const cell = (over: Partial<RoundCell>): RoundCell =>
  ({
    activity: 3,
    knowledge: 2,
    acceptance: 0,
    gain: { facts: 2, capabilities: 0, access: 1, coverage: 2 },
    at: '2026-12-01T14:02:00Z',
    ...over,
  }) as RoundCell

// ---- 前提标注（纯函数） ----

// 边界：单次否定观察是最容易误导规划的标注——界面上必须同时给出「单次」与
// 「否定」，且全行不出现「已确认/已核验」；从未被反驳不等于被确认。
test('单次否定观察标为单次、否定、带时长，不写已确认', () => {
  const mark = premiseMark(note({ observations: 1, negative: true, age_seconds: 3 * 3600 }))
  assert.equal(mark.fact, 'f_a')
  assert.match(mark.text, /单次/)
  assert.match(mark.text, /否定/)
  assert.match(mark.text, /3h/)
  assert.doesNotMatch(mark.text, /已确认|已核验/)
  assert.equal(mark.warning, true, '否定结论应落到警示色调')
})

// 同格第二条一致观察把「单次」改成「多次一致」；一致只表示结果相同，
// 措辞仍不得读成核验判定。
test('多次一致观察标注次数与一致，仍不写已核验', () => {
  const mark = premiseMark(note({ observations: 2, consistent: true, age_seconds: 90 }))
  assert.match(mark.text, /2 次一致/)
  assert.doesNotMatch(mark.text, /已确认|已核验/)
  assert.match(mark.detail, /不是已核验/)
  assert.equal(mark.warning, false)
})

// 同格两条观察结果不同：这不是「一致」，读面要直说结果不同。
test('同格结果不同的观察不冒充一致', () => {
  const mark = premiseMark(note({ observations: 2, consistent: false }))
  assert.match(mark.text, /结果不同/)
  assert.doesNotMatch(mark.text, /一致/)
  assert.equal(mark.warning, true)
})

// 边界：不可归属的前提（缺结果标签、多原件、原件不在账、假设）没有同格
// 观察数——不编观察读数，只剩事实自身的否定/年龄/更正。
test('不可归属的前提不编观察数，否定与更正照常给出', () => {
  const mark = premiseMark(note({ negative: true, corrections: 2 }))
  assert.doesNotMatch(mark.text, /单次|次一致|结果不同/)
  assert.match(mark.text, /否定/)
  assert.match(mark.text, /更正 2/)
})

// 绑定当前断言版本的核验与复测进详情；未对账提示沿用协调面板的说法。
test('标注详情带核验、复测与未对账', () => {
  const mark = premiseMark(
    note({
      observations: 3,
      consistent: true,
      verifications: [{ verdict: 'pass', at: '2026-12-01T00:00:00Z' }],
      retests: [{ status: 'reproduced', started_at: '2026-12-01T00:00:00Z' }],
      unreconciled: true,
    }),
  )
  assert.match(mark.detail, /核验 通过 1/)
  assert.match(mark.detail, /复测 仍可复现 1/)
  assert.match(mark.detail, /已完成的动作、之后没有新事实/)
})

test('年龄按秒折算成紧凑刻度', () => {
  assert.equal(ageText(45), '45s')
  assert.equal(ageText(12 * 60), '12m')
  assert.equal(ageText(5 * 3600), '5h')
  assert.equal(ageText(3 * 86400), '3d')
  assert.equal(ageText(undefined), '')
})

// ---- 翻转与轮序列的纯函数 ----

test('翻转行头带主机、选择器与条件', () => {
  assert.equal(flipHead(flip({ condition: '302' })), '10.0.0.1 · http · /admin · 302')
  assert.equal(flipHead(flip({ condition: undefined })), '10.0.0.1 · http · /admin')
})

// 分隔写法不得把类别与选择器拼成 URL 的形状：http 加 /admin 曾拼出单冒号的
// http:/admin，读起来像一条被打断的地址而不是「测试过的选择器」。
test('翻转行头不拼出 URL 形状', () => {
  const head = flipHead(flip({ condition: '302' }))
  assert.doesNotMatch(head, /http:\//, '单冒号读成残缺 URL')
  assert.equal(flipHead(flip({ selector: '//host/admin' })), '10.0.0.1 · http · //host/admin')
})

test('轮时间只留月日时分，完整时刻给悬停', () => {
  assert.match(roundAt('2026-12-01T14:02:00Z'), /^\d{2}-\d{2} \d{2}:\d{2}$/)
})

// ---- 渲染：共享现场的三处读面 ----

let server: Awaited<ReturnType<typeof createTestServer>>
let SharedScene: React.ComponentType<any>
let renderer: ReactTestRenderer | undefined

before(async () => {
  server = await createTestServer({
    configFile: false,
    root: fileURLToPath(new URL('..', import.meta.url)),
    plugins: [react()],
    esbuild: false,
    resolve: {
      alias: [{ find: '@', replacement: fileURLToPath(new URL('../src', import.meta.url)) }],
      dedupe: ['react', 'react-dom', 'react/jsx-runtime', 'react/jsx-dev-runtime'],
    },
  })
  SharedScene = (await server.ssrLoadModule('/src/console/SharedScene.tsx')).SharedScene
})

after(async () => {
  await act(async () => {
    renderer?.unmount()
    renderer = undefined
  })
  await server?.close()
})

const baseBoard = {
  generated_at: '2026-12-11T00:00:00Z',
  intents: { total: 2, pending: 2, running: 0, done: 0, parked: 0 },
  facts: { total: 4, with_evidence: 2, by_kind: {}, by_origin: {} },
  evidence: 1,
  runs: { total: 2, running: 0, done: 2, failed: 0, canceled: 0 },
  goals: { total: 0, met: 0, open: [] },
  open_intents: [],
  running_intents: [],
  recent_facts: [],
  done_intents: [],
}

async function mount(board: Record<string, unknown>, props: Record<string, unknown> = {}): Promise<void> {
  await act(async () => {
    renderer = create(
      React.createElement(SharedScene, {
        board,
        runs: [],
        onOpenIntent: () => {},
        onOpenRun: () => {},
        onDispatch: () => {},
        ...props,
      }),
    )
  })
}
const html = () => JSON.stringify(renderer!.toJSON())

// 键缺席与空数组都不渲染标注：缺席显示为缺席，不冒充「没有前提问题」的判定。
test('没有前提标注的意图行不渲染标注', async () => {
  await mount({
    ...baseBoard,
    frontier: [{ id: 'in_plain', title: '无标注', ready: true, heat: { score: 0.5 } }],
  })
  const text = html()
  assert.ok(text.includes('无标注'))
  assert.doesNotMatch(text, /单次|次一致|结果不同/)
  assert.equal(renderer!.root.findAll((n) => n.props?.children === '前提').length, 0, '标注行不应渲染')
})

test('待派发意图行显示前提标注，热度标记与排序不受影响', async () => {
  await mount({
    ...baseBoard,
    frontier: [
      {
        id: 'in_cold',
        title: '带标注',
        ready: true,
        heat: { score: 0.2 },
        premise_reliability: [
          note({ fact: 'f_neg', observations: 1, negative: true, age_seconds: 7200 }),
          note({ fact: 'f_ok', observations: 2, consistent: true, corrections: 1 }),
        ],
      },
      { id: 'in_hot', title: '热度更高', ready: true, heat: { score: 0.9 } },
    ],
  })
  const text = html()
  assert.ok(text.includes('f_neg'), '否定前提的标注缺失')
  assert.ok(text.includes('单次'), '单次标注缺失')
  assert.ok(text.includes('2 次一致'), '多次一致标注缺失')
  assert.ok(text.includes('更正 1'), '更正计数缺失')
  // 热度标记仍在：前提标注没有并进热度，也不改排序（0.9 的行在前）。
  assert.ok(text.includes('热度 0.90'))
  assert.ok(text.indexOf('热度更高') < text.indexOf('带标注'), '前提标注不应影响热度排序')
  const lead = renderer!.root.findAll((n) => n.props?.children === '前提')
  assert.equal(lead.length, 1, '标注行只应出现在带标注的那一行')
})

// ---- 历史尝试行的缺席契约 ----

// 没有结算记录的运行行（旧数据、重启对账与守卫回收写出的终态）不带 facts/notes
// 键——前端拿到的是缺席（undefined），读面不得把它说成「事实 0 条」的零产出，
// 沿用「没有记录」的缺席措辞；有记录且全零的运行行键在、值为 0（decider 的
// ContextPercent 同一约定：缺席不是零，出现的零是真实观测）。
test('历史尝试行：无记录键缺席，有记录且全零键在值为 0', async () => {
  const rows: AttemptRow[] = [
    { run: 'r_legacy', started_at: '2026-12-01T10:00:00Z' },
    { run: 'r_zero', outcome_category: 'completed_silent', facts: 0, notes: 0, started_at: '2026-12-01T11:00:00Z' },
  ]
  assert.equal(rows[0].facts, undefined, '无记录的尝试行不得带事实计数')
  assert.equal(rows[0].notes, undefined, '无记录的尝试行不得带线索计数')
  assert.equal(rows[1].facts, 0, '有记录且全零的尝试行键在、值为 0')
  assert.equal(rows[1].notes, 0, '有记录且全零的尝试行键在、值为 0')
  // 带着这段历史挂上待派发行：共享现场的渲染不因缺席编出零产出的话。
  await mount({
    ...baseBoard,
    frontier: [{ id: 'in_hist', title: '带历史', ready: true, attempts: rows }],
  })
  const text = html()
  assert.ok(text.includes('带历史'), '带历史尝试的意图行缺失')
  assert.doesNotMatch(text, /事实 0 条|线索 0 条/)
})

// 翻转清单按观察时间列出两条，事实走界面现成的打开方式（?view=graph&fact=）。
test('翻转清单按观察时间列出两条事实并可打开', async () => {
  const opened: string[] = []
  await mount(
    {
      ...baseBoard,
      frontier: [],
      premise_flips: [
        flip({
          results: [
            { result: 'denied', fact: 'f_first', claim_version: 1, at: '2026-12-01T10:00:00Z' },
            { result: 'success', fact: 'f_second', claim_version: 2, at: '2026-12-01T12:00:00Z' },
          ],
        }),
      ],
    },
    { onOpenFact: (id: string) => opened.push(id) },
  )
  const text = html()
  assert.ok(text.includes('10.0.0.1'), '翻转行的主机缺失')
  assert.ok(text.includes('/admin'), '翻转行的选择器缺失')
  assert.ok(text.includes('denied') && text.includes('success'), '两侧结果缺失')
  // 服务端按观察时间排序；界面保持这个顺序（denied 在前）。
  assert.ok(text.indexOf('denied') < text.indexOf('success'), '结果没有按观察时间排序')
  const link = renderer!.root.findAll((n) => String(n.props?.href ?? '').includes('fact=f_first'))[0]
  assert.ok(link, '事实打开入口缺失')
  assert.match(link.props.href, /view=graph&fact=f_first/)
  await act(async () => link.props.onClick({ preventDefault: () => {} }))
  assert.deepEqual(opened, ['f_first'], '点击事实没有走回调')
})

// 没有翻转时整块不渲染（协调面板的在先做法）：缺席不冒充「现场没变过」的
// 全称判断，也不给空面板。
test('没有翻转清单时整块不渲染', async () => {
  await mount({ ...baseBoard, frontier: [], premise_flips: [] })
  assert.doesNotMatch(html(), /翻转 · 覆盖格/)
  await mount({ ...baseBoard, frontier: [] })
  assert.doesNotMatch(html(), /翻转 · 覆盖格/)
})

test('决策轮序列按旧到新列出各轮计数与未测量数', async () => {
  // 列头用与界面同一个 roundAt 折算（本地时区），断言只锁「在场上、按旧到新」。
  const [t1, t2, t3] = [
    roundAt('2026-12-01T14:02:00Z'),
    roundAt('2026-12-01T14:31:00Z'),
    roundAt('2026-12-01T15:00:00Z'),
  ]
  await mount({
    ...baseBoard,
    frontier: [],
    progress_series: [
      cell({ at: '2026-12-01T14:02:00Z' }),
      cell({ at: '2026-12-01T14:31:00Z', activity: 0, knowledge: 0, gain: { facts: 0, capabilities: 0, access: 0, coverage: 0 } }),
      cell({
        at: '2026-12-01T15:00:00Z',
        activity: 5,
        acceptance: 1,
        gain: { facts: 1, capabilities: 0, access: 0, coverage: 0 },
        unmeasured: 2,
      }),
    ],
  })
  const text = html()
  assert.ok(text.includes('决策轮序列'), '序列区块缺失')
  // 三个计入轮三列，从旧到新。
  const a = text.indexOf(t1)
  const b = text.indexOf(t2)
  const c = text.indexOf(t3)
  assert.ok(a > 0 && b > a && c > b, '序列列没有按旧到新排')
  assert.ok(text.includes('动作') && text.includes('知识') && text.includes('验收'), '三计数行缺失')
  assert.ok(text.includes('事实') && text.includes('能力') && text.includes('访问') && text.includes('覆盖'), '增益分量行缺失')
  // 未测量的运行数独立成行：2 个运行没有记录，不与零产出混写。
  assert.ok(text.includes('未测'), '未测量行缺失')
  assert.ok(text.includes('没有结算记录'), '未测量的悬停说明缺失')
})

// 边界：序列键缺席（旧账本、执行者面）与空序列一样整块不渲染。
test('没有决策轮序列时整块不渲染', async () => {
  await mount({ ...baseBoard, frontier: [], progress_series: [] })
  assert.doesNotMatch(html(), /决策轮序列/)
  await mount({ ...baseBoard, frontier: [] })
  assert.doesNotMatch(html(), /决策轮序列/)
})

// ---- 接线：事实打开方式与完成溯源 ----

// 源码级：ConsoleView 把事实回调传进共享现场、done 分组的卡片读 board 的
// 完成溯源；GraphView 把现成的 openFact 传下来（Reports 的在先做法）。
test('ConsoleView 与 GraphView 的接线', () => {
  const consoleSrc = readFileSync(fileURLToPath(new URL('../src/console/ConsoleView.tsx', import.meta.url)), 'utf8')
  assert.match(consoleSrc, /onOpenFact=/, 'SharedScene 没拿到事实回调')
  assert.match(consoleSrc, /done_provenance/, 'done 分组卡片没有读 board 溯源')
  const graphSrc = readFileSync(fileURLToPath(new URL('../src/views/GraphView.tsx', import.meta.url)), 'utf8')
  assert.match(graphSrc, /<ConsoleView[\s\S]{0,400}onOpenFact=\{openFact\}/, 'GraphView 没传 openFact')
})
