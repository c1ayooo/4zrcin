// The planner card renders what the board reports and nothing when the board
// has no planner. A round with zero proposals used to be indistinguishable from
// a broken planner because its reason only went to the log; this test pins the
// card to the board field and pins the manual round to api.plan.
import { after, afterEach, before, test } from 'node:test'
import assert from 'node:assert/strict'
import { fileURLToPath } from 'node:url'
import React from 'react'
import { act, create, type ReactTestRenderer } from 'react-test-renderer'
import { createTestServer } from './helpers/vite.ts'

let server: Awaited<ReturnType<typeof createTestServer>>
let PlannerCard: React.ComponentType<any>
let api: any
let renderer: ReactTestRenderer | undefined
const savedPlan = { value: undefined as any }

before(async () => {
  server = await createTestServer({ root: fileURLToPath(new URL('..', import.meta.url)) })
  PlannerCard = (await server.ssrLoadModule('/src/components/PlannerCard.tsx')).PlannerCard
  api = (await server.ssrLoadModule('/src/lib/api.ts')).api
  savedPlan.value = api.plan
  const storage = new Map<string, string>()
  Object.defineProperty(globalThis, 'window', {
    configurable: true,
    value: {
      location: { pathname: '/p/test/', search: '?view=graph' },
      sessionStorage: {
        getItem: (key: string) => storage.get(key) ?? null,
        setItem: (key: string, value: string) => storage.set(key, value),
      },
    },
  })
})

afterEach(async () => {
  await act(async () => {
    renderer?.unmount()
    renderer = undefined
  })
})

after(async () => {
  api.plan = savedPlan.value
  Reflect.deleteProperty(globalThis, 'window')
  await server?.close()
})

const round = {
  at: '2026-12-12T00:19:09+08:00',
  trigger: 'auto',
  reason: '两条事实各自可独立验收，占用两个空槽',
  intents: [{ id: 'in_a', title: '拿下 c-09', status: 'running', run_id: 'r_a' }],
  dropped: [{ title: '重复项', reason: '与已有或在办意图重复' }],
  model: 'deepseek-flash',
  tokens: 1280,
}

const board = (planner?: unknown) => ({ planner }) as any

// The card opens collapsed; the body (reason, intents, manual round) only
// exists once the header is expanded, like every other map card.
async function expand() {
  const header = renderer!.root.findAllByType('button')[0]
  if (header.props['aria-expanded'] === false) {
    await act(async () => {
      header.props.onClick()
    })
  }
}

// react-test-renderer props carry the element tree; JSON.stringify would walk
// back into it. Extract the visible text instead.
function textOf(node: any): string {
  if (typeof node === 'string') return node
  if (typeof node === 'number') return String(node)
  if (Array.isArray(node)) return node.map(textOf).join('')
  if (node && node.props) return textOf(node.props.children)
  return ''
}

test('no planner on the board renders no card', async () => {
  await act(async () => {
    renderer = create(React.createElement(PlannerCard, { board: board(undefined), onRefresh: () => {} }))
  })
  assert.equal(renderer!.toJSON(), null)
})

test('an unplanned round still offers the manual round', async () => {
  await act(async () => {
    renderer = create(React.createElement(PlannerCard, { board: board({ at: '' }), onRefresh: () => {} }))
  })
  await expand()
  const markup = JSON.stringify(renderer!.toJSON())
  assert.ok(markup.includes('未规划'))
  assert.ok(markup.includes('规划并派发'))
})

test('a round shows its reason, intents, drops and spend', async () => {
  await act(async () => {
    renderer = create(React.createElement(PlannerCard, { board: board(round), onRefresh: () => {} }))
  })
  await expand()
  const markup = JSON.stringify(renderer!.toJSON())
  assert.ok(markup.includes('两条事实各自可独立验收'))
  assert.ok(markup.includes('拿下 c-09'))
  assert.ok(markup.includes('已派发'))
  assert.ok(markup.includes('与已有或在办意图重复'))
  assert.ok(markup.includes('deepseek-flash'))
  assert.ok(markup.includes('tok'))
  assert.ok(markup.includes('自动'))
})

// 会话页左栏把 planner 放在 commander 入口下面，选中后在右栏读最近一轮；这里只
// 验证图谱卡本身。

test('the manual round calls api.plan with dispatch and refreshes the board', async () => {
  let planned = 0
  let refreshed = 0
  api.plan = async (dispatch: boolean) => {
    planned++
    assert.equal(dispatch, true)
    return { reason: 'x' }
  }
  await act(async () => {
    renderer = create(React.createElement(PlannerCard, { board: board({ at: '' }), onRefresh: () => { refreshed++ } }))
  })
  await expand()
  const button = renderer!.root
    .findAllByType('button')
    .find((item) => textOf(item.props.children).includes('规划并派发'))
  assert.ok(button, 'the manual round button is rendered')
  await act(async () => {
    button!.props.onClick()
  })
  assert.equal(planned, 1)
  assert.equal(refreshed, 1)
})
